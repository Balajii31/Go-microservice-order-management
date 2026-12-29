package consumers

import (
	"testing"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
	"github.com/google/uuid"
)

func TestSimulateCharge(t *testing.T) {
	if ok, _ := SimulateCharge(149900, 10_000_000); !ok {
		t.Error("normal amount should be approved")
	}
	if ok, reason := SimulateCharge(20_000_000, 10_000_000); ok || reason == "" {
		t.Error("over-limit amount should decline with reason")
	}
	if ok, _ := SimulateCharge(0, 10_000_000); ok {
		t.Error("zero amount should decline")
	}
	if ok, _ := SimulateCharge(999_999_999, 0); !ok {
		t.Error("limit 0 means no limit")
	}
}

func TestSortedItemsDeterministicLockOrder(t *testing.T) {
	a := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	b := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	c := uuid.MustParse("ffffffff-ffff-ffff-ffff-ffffffffffff")
	items := []events.OrderItem{
		{ProductID: c, Quantity: 1},
		{ProductID: a, Quantity: 1},
		{ProductID: b, Quantity: 1},
	}
	sorted := sortedItems(items)
	if sorted[0].ProductID != a || sorted[1].ProductID != b || sorted[2].ProductID != c {
		t.Fatalf("not sorted: %+v", sorted)
	}
	if items[0].ProductID != c {
		t.Fatal("sortedItems must not mutate its input")
	}
}

func TestFormatCents(t *testing.T) {
	if FormatCents(149900) != "₹1499.00" || FormatCents(50) != "₹0.50" {
		t.Fatalf("bad formatting: %s %s", FormatCents(149900), FormatCents(50))
	}
}
