package domain

import "testing"

func TestTotalCents(t *testing.T) {
	total, err := TotalCents([]LineItem{
		{ProductID: "a", Quantity: 2, PriceCents: 149900},
		{ProductID: "b", Quantity: 1, PriceCents: 49900},
		{ProductID: "c", Quantity: 3, PriceCents: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(2*149900 + 49900 + 300); total != want {
		t.Fatalf("total = %d, want %d", total, want)
	}
}

func TestTotalCentsRejectsBadItems(t *testing.T) {
	cases := [][]LineItem{
		{},
		{{ProductID: "a", Quantity: 0, PriceCents: 100}},
		{{ProductID: "a", Quantity: -1, PriceCents: 100}},
		{{ProductID: "a", Quantity: 1, PriceCents: -5}},
	}
	for i, items := range cases {
		if _, err := TotalCents(items); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestValidTransition(t *testing.T) {
	valid := [][2]string{
		{StatusPending, StatusConfirmed},
		{StatusPending, StatusCancelled},
		{StatusConfirmed, StatusShipped},
		{StatusConfirmed, StatusCancelled},
		{StatusShipped, StatusDelivered},
	}
	for _, c := range valid {
		if !ValidTransition(c[0], c[1]) {
			t.Errorf("%s -> %s should be valid", c[0], c[1])
		}
	}
	invalid := [][2]string{
		{StatusPending, StatusShipped},   // skip confirmation
		{StatusPending, StatusDelivered}, // skip everything
		{StatusShipped, StatusCancelled}, // too late to cancel
		{StatusDelivered, StatusPending}, // terminal
		{StatusCancelled, StatusConfirmed},
		{StatusPending, StatusPending}, // no-op
		{"bogus", StatusConfirmed},
		{StatusPending, "bogus"},
	}
	for _, c := range invalid {
		if ValidTransition(c[0], c[1]) {
			t.Errorf("%s -> %s should be invalid", c[0], c[1])
		}
	}
}

func TestValidateIdempotencyKey(t *testing.T) {
	valid := []string{
		"550e8400-e29b-41d4-a716-446655440000", // UUID (recommended)
		"checkout-attempt-42",
	}
	for _, k := range valid {
		if err := ValidateIdempotencyKey(k); err != nil {
			t.Errorf("key %q should be valid: %v", k, err)
		}
	}
	invalid := []string{"", "short", "has spaces in it........"}
	for _, k := range invalid {
		if err := ValidateIdempotencyKey(k); err == nil {
			t.Errorf("key %q should be invalid", k)
		}
	}
}
