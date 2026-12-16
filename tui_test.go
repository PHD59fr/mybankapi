package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTUI(t *testing.T) {
	var m tea.Model = model{
		balances: []balance{{account: "N26 EUR 1", currency: "EUR"}, {account: "Revolut EUR 2", currency: "EUR"}},
		operations: []operation{
			{account: "N26 EUR 1", date: "2026-12-02", label: "Rent", status: "BOOK", currency: "EUR", amount: -500},
			{account: "Revolut EUR 2", date: "2026-12-01", label: "Salary", status: "BOOK", currency: "EUR", amount: 900},
		},
	}
	press := func(keys ...tea.KeyMsg) string {
		for _, k := range keys {
			m, _ = m.Update(k)
		}
		return m.View()
	}
	runes := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	if v := press(); !strings.Contains(v, "Rent") || !strings.Contains(v, "Salary") {
		t.Fatal(v)
	}
	if v := press(tea.KeyMsg{Type: tea.KeyRight}); strings.Contains(v, "Salary") {
		t.Fatal("account filter does not work", v)
	}
	if v := press(tea.KeyMsg{Type: tea.KeyLeft}, runes("/"), runes("sala")); strings.Contains(v, "Rent") {
		t.Fatal("search does not work", v)
	}
	if v := press(tea.KeyMsg{Type: tea.KeyEsc}, runes("m")); !strings.Contains(v, "+400.00") {
		t.Fatal("wrong monthly total", v)
	}
}
