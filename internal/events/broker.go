package events

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Retry policy: a failing message is republished to the consumer's
// retry queue with a per-message TTL (exponential backoff). When the
// TTL expires RabbitMQ dead-letters it back onto the events exchange
// with routing key "retry.<consumer>", which is bound to the consumer
// queue. After MaxRetries the message is nacked without requeue and
// lands in the consumer's DLQ for manual inspection/replay.
const (
	DefaultMaxRetries = 5
	retryHeader       = "x-retry-count"
)

// Backoff returns the delay before retry attempt n (1-based):
// 1s, 2s, 4s, 8s, 16s, capped at 30s.
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt >= 6 {
		return 30 * time.Second
	}
	d := time.Second << (attempt - 1)
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// ShouldRetry reports whether a message that has already been retried
// retryCount times may be retried again.
func ShouldRetry(retryCount, maxRetries int) bool {
	return retryCount < maxRetries
}

// RetryCount extracts the retry counter from message headers.
// RabbitMQ may deliver header ints as int32/int64/int.
func RetryCount(headers amqp.Table) int {
	if headers == nil {
		return 0
	}
	switch v := headers[retryHeader].(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	default:
		return 0
	}
}

// Broker wraps a RabbitMQ connection. Publish uses publisher confirms;
// each Consume call opens its own channel.
type Broker struct {
	conn   *amqp.Connection
	logger *slog.Logger
	mu     sync.Mutex // serialises publishes on the shared channel
	pubCh  *amqp.Channel
}

// Connect dials RabbitMQ, retrying until ctx is cancelled. Services
// start before RabbitMQ is ready in Compose despite healthchecks
// (restarts, slow disks), so connecting must be patient.
func Connect(ctx context.Context, url string, logger *slog.Logger) (*Broker, error) {
	var lastErr error
	for {
		conn, err := amqp.Dial(url)
		if err == nil {
			b := &Broker{conn: conn, logger: logger}
			if err := b.declareExchanges(); err != nil {
				_ = conn.Close()
				return nil, err
			}
			logger.Info("connected to rabbitmq")
			return b, nil
		}
		lastErr = err
		logger.Warn("rabbitmq connect failed, retrying", "error", err)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("connect rabbitmq: %w", lastErr)
		case <-time.After(2 * time.Second):
		}
	}
}

func (b *Broker) declareExchanges() error {
	ch, err := b.conn.Channel()
	if err != nil {
		return err
	}
	defer ch.Close()
	for _, ex := range []string{Exchange, DLX} {
		if err := ch.ExchangeDeclare(ex, "topic", true, false, false, false, nil); err != nil {
			return fmt.Errorf("declare exchange %s: %w", ex, err)
		}
	}
	return nil
}

// Publish sends one envelope to the events exchange with the given
// routing key (= event type) and waits for the broker confirm.
func (b *Broker) Publish(ctx context.Context, routingKey string, env Envelope) error {
	body, err := env.Marshal()
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pubCh == nil || b.pubCh.IsClosed() {
		ch, err := b.conn.Channel()
		if err != nil {
			return fmt.Errorf("open publish channel: %w", err)
		}
		if err := ch.Confirm(false); err != nil {
			return fmt.Errorf("publisher confirms: %w", err)
		}
		b.pubCh = ch
	}
	confirm, err := b.pubCh.PublishWithDeferredConfirmWithContext(ctx,
		Exchange, routingKey, true, false, amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			MessageId:    env.ID.String(),
			Type:         env.Type,
			Timestamp:    env.OccurredAt,
			Body:         body,
		})
	if err != nil {
		return fmt.Errorf("publish %s: %w", routingKey, err)
	}
	if confirm != nil {
		if acked := confirm.Wait(); !acked {
			return fmt.Errorf("publish %s nacked by broker", routingKey)
		}
	}
	return nil
}

// Handler processes one event. Returning an error triggers the
// retry/DLQ policy; returning nil acks. Handlers must be idempotent
// (see ProcessOnce) because delivery is at-least-once.
type Handler func(ctx context.Context, env Envelope) error

// ConsumerConfig describes one consumer's queue topology.
type ConsumerConfig struct {
	Name       string   // e.g. "inventory-service"
	Bindings   []string // routing keys, e.g. ["order.created", "payment.failed"]
	MaxRetries int      // 0 = DefaultMaxRetries
}

// Queue names derived from the consumer name.
func (c ConsumerConfig) Queue() string      { return c.Name + ".queue" }
func (c ConsumerConfig) RetryQueue() string { return c.Name + ".retry" }
func (c ConsumerConfig) DLQ() string        { return c.Name + ".dlq" }
func (c ConsumerConfig) retryKey() string   { return "retry." + c.Name }

// Consume declares the consumer topology (queue + retry queue + DLQ)
// and processes deliveries until ctx is cancelled. It blocks; run it
// in a goroutine.
func (b *Broker) Consume(ctx context.Context, cfg ConsumerConfig, handler Handler) error {
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = DefaultMaxRetries
	}
	ch, err := b.conn.Channel()
	if err != nil {
		return fmt.Errorf("open consume channel: %w", err)
	}
	defer ch.Close()
	if err := ch.Qos(10, 0, false); err != nil {
		return fmt.Errorf("qos: %w", err)
	}
	if err := b.declareConsumer(ch, cfg); err != nil {
		return err
	}
	deliveries, err := ch.Consume(cfg.Queue(), cfg.Name, false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume %s: %w", cfg.Queue(), err)
	}
	b.logger.Info("consumer started", "consumer", cfg.Name, "queue", cfg.Queue(),
		"bindings", cfg.Bindings)
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				return fmt.Errorf("delivery channel closed for %s", cfg.Name)
			}
			b.handle(ctx, ch, cfg, handler, d)
		}
	}
}

func (b *Broker) declareConsumer(ch *amqp.Channel, cfg ConsumerConfig) error {
	// Dead-letter queue: poison/exhausted messages land here.
	if _, err := ch.QueueDeclare(cfg.DLQ(), true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare dlq: %w", err)
	}
	if err := ch.QueueBind(cfg.DLQ(), cfg.Queue(), DLX, false, nil); err != nil {
		return fmt.Errorf("bind dlq: %w", err)
	}
	// Main queue: nacked (no requeue) messages dead-letter to the DLX
	// with routing key = queue name, landing in the DLQ above.
	if _, err := ch.QueueDeclare(cfg.Queue(), true, false, false, false, amqp.Table{
		"x-dead-letter-exchange":    DLX,
		"x-dead-letter-routing-key": cfg.Queue(),
	}); err != nil {
		return fmt.Errorf("declare queue: %w", err)
	}
	for _, key := range append(cfg.Bindings, cfg.retryKey()) {
		if err := ch.QueueBind(cfg.Queue(), key, Exchange, false, nil); err != nil {
			return fmt.Errorf("bind %s: %w", key, err)
		}
	}
	// Retry queue: messages sit here for their TTL (backoff), then
	// dead-letter back onto the events exchange as retry.<consumer>.
	if _, err := ch.QueueDeclare(cfg.RetryQueue(), true, false, false, false, amqp.Table{
		"x-dead-letter-exchange":    Exchange,
		"x-dead-letter-routing-key": cfg.retryKey(),
	}); err != nil {
		return fmt.Errorf("declare retry queue: %w", err)
	}
	return nil
}

func (b *Broker) handle(ctx context.Context, ch *amqp.Channel, cfg ConsumerConfig, handler Handler, d amqp.Delivery) {
	env, err := ParseEnvelope(d.Body)
	if err != nil {
		// Poison message: retrying will never fix malformed JSON.
		b.logger.Error("poison message, dead-lettering", "consumer", cfg.Name, "error", err)
		_ = d.Nack(false, false)
		return
	}
	log := b.logger.With("consumer", cfg.Name, "event_id", env.ID, "event_type", env.Type)
	if err := handler(ctx, env); err != nil {
		retries := RetryCount(d.Headers)
		if !ShouldRetry(retries, cfg.MaxRetries) {
			log.Error("retries exhausted, dead-lettering", "retries", retries, "error", err)
			_ = d.Nack(false, false) // -> DLQ
			return
		}
		delay := Backoff(retries + 1)
		log.Warn("handler failed, scheduling retry",
			"attempt", retries+1, "delay", delay.String(), "error", err)
		pubErr := ch.PublishWithContext(ctx, "", cfg.RetryQueue(), false, false,
			amqp.Publishing{
				ContentType:  "application/json",
				DeliveryMode: amqp.Persistent,
				MessageId:    d.MessageId,
				Type:         d.Type,
				Expiration:   strconv.FormatInt(delay.Milliseconds(), 10),
				Headers:      amqp.Table{retryHeader: int32(retries + 1)},
				Body:         d.Body,
			})
		if pubErr != nil {
			// Could not schedule the retry: requeue so we don't lose it.
			log.Error("retry publish failed, requeueing", "error", pubErr)
			_ = d.Nack(false, true)
			return
		}
		_ = d.Ack(false)
		return
	}
	_ = d.Ack(false)
}

// Close shuts the connection down.
func (b *Broker) Close() error { return b.conn.Close() }
