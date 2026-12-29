package events

import (
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	orderID := uuid.New()
	env, err := NewEnvelope(OrderCreated, orderID, OrderCreatedData{
		OrderID: orderID, UserID: uuid.New(), TotalCents: 299800,
		Items: []OrderItem{{ProductID: uuid.New(), Quantity: 2, PriceCents: 149900}},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := env.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseEnvelope(body)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != env.ID || parsed.Type != OrderCreated || parsed.AggregateID != orderID {
		t.Fatalf("envelope mismatch: %+v vs %+v", parsed, env)
	}
	var data OrderCreatedData
	if err := parsed.Decode(&data); err != nil {
		t.Fatal(err)
	}
	if data.TotalCents != 299800 || len(data.Items) != 1 || data.Items[0].Quantity != 2 {
		t.Fatalf("payload mismatch: %+v", data)
	}
}

func TestParseEnvelopeRejectsPoison(t *testing.T) {
	for _, body := range [][]byte{
		[]byte("not json"),
		[]byte(`{"type":"order.created"}`),             // missing id
		[]byte(`{"id":"` + uuid.New().String() + `"}`), // missing type
	} {
		if _, err := ParseEnvelope(body); err == nil {
			t.Fatalf("expected error for %s", body)
		}
	}
}

func TestBackoffExponentialWithCap(t *testing.T) {
	cases := map[int]time.Duration{
		1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second,
		4: 8 * time.Second, 5: 16 * time.Second,
		6: 30 * time.Second, 100: 30 * time.Second, 0: time.Second,
	}
	for attempt, want := range cases {
		if got := Backoff(attempt); got != want {
			t.Errorf("Backoff(%d) = %v, want %v", attempt, got, want)
		}
	}
}

func TestShouldRetry(t *testing.T) {
	if !ShouldRetry(0, 5) || !ShouldRetry(4, 5) {
		t.Error("should retry below max")
	}
	if ShouldRetry(5, 5) || ShouldRetry(6, 5) {
		t.Error("should not retry at/above max (goes to DLQ)")
	}
}

func TestRetryCountHeaderTypes(t *testing.T) {
	if RetryCount(nil) != 0 {
		t.Error("nil headers = 0")
	}
	if RetryCount(amqp.Table{}) != 0 {
		t.Error("missing header = 0")
	}
	if RetryCount(amqp.Table{retryHeader: int32(3)}) != 3 {
		t.Error("int32 header")
	}
	if RetryCount(amqp.Table{retryHeader: int64(4)}) != 4 {
		t.Error("int64 header")
	}
	if RetryCount(amqp.Table{retryHeader: "2"}) != 2 {
		t.Error("string header")
	}
}

func TestConsumerQueueNames(t *testing.T) {
	cfg := ConsumerConfig{Name: "inventory-service"}
	if cfg.Queue() != "inventory-service.queue" ||
		cfg.RetryQueue() != "inventory-service.retry" ||
		cfg.DLQ() != "inventory-service.dlq" ||
		cfg.retryKey() != "retry.inventory-service" {
		t.Fatalf("unexpected topology names: %+v", cfg)
	}
}
