package main

import "testing"

func TestToRow(t *testing.T) {
	seen := map[string]int{}
	raw := []byte(`{"transaction_amount":{"amount":"12.50","currency":"EUR"},"credit_debit_indicator":"DBIT",
		"booking_date":"2026-12-01","status":"BOOK","creditor":{"name":"Bakery"},"remittance_information":["CB"]}`)
	first, err := toRow(raw, seen)
	if err != nil {
		t.Fatal(err)
	}
	if first.amount != -12.5 || first.label != "Bakery CB" || first.date != "2026-12-01" {
		t.Fatalf("unexpected row: %+v", first)
	}
	second, _ := toRow(raw, seen)
	if first.key == second.key {
		t.Fatal("two identical transactions must stay distinct")
	}
	again, _ := toRow(raw, map[string]int{})
	if again.key != first.key {
		t.Fatal("the key must be stable from one sync to the next")
	}
}

func TestSharedReference(t *testing.T) {
	seen := map[string]int{}
	op := func(indicator string) row {
		r, err := toRow([]byte(`{"entry_reference":"x","transaction_amount":{"amount":"5","currency":"EUR"},"credit_debit_indicator":"`+indicator+`"}`), seen)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b, c := op("DBIT"), op("CRDT"), op("DBIT")
	if a.key == b.key || a.key == c.key {
		t.Fatal("colliding keys", a.key, b.key, c.key)
	}
}
