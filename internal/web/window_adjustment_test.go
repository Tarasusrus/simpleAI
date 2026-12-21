package web

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"simpleAI/internal/plan"
)

type adjustmentPlanner struct {
	fakePlanner
	start  plan.Date
	writes int
	minor  int64
}

func (f *adjustmentPlanner) PutWindowAdjustment(_ context.Context, start plan.Date, amount int64) (string, error) {
	if start != f.start {
		return "", plan.ErrNotFound
	}
	f.writes++
	f.minor = amount
	f.res.View.FixedBalanceRUBMinor = amount
	f.res.View.FixedBalanceAdjustment = amount / 100
	return "fixed-test-id", nil
}

func TestFixedAdjustmentPUTAuthorizesAndReplacesExactAmount(t *testing.T) {
	f := &adjustmentPlanner{start: *dp(2027, 1, 1)}
	s, _ := newServer(t, f)
	const path = "/api/plan/window/balance-adjustment"
	const date = "2027-01-01"
	body := func(amount string) string { return `{"windowStart":"` + date + `","amountRub":` + amount + `}` }
	if rec := send(s, "PUT", path, body("-123.45"), ""); rec.Code != http.StatusUnauthorized || f.writes != 0 {
		t.Fatalf("auth: status %d, writes %d", rec.Code, f.writes)
	}
	for _, invalid := range []string{body("0.001"), `{"windowStart":"2027-01-01"}`, `{"windowStart":"invalid","amountRub":1}`} {
		if rec := send(s, "PUT", path, invalid, goodToken); rec.Code != http.StatusBadRequest || f.writes != 0 {
			t.Fatalf("invalid: status %d, writes %d", rec.Code, f.writes)
		}
	}
	if rec := send(s, "PUT", path, `{"windowStart":"2027-01-02","amountRub":1}`, goodToken); rec.Code != http.StatusNotFound || f.writes != 0 {
		t.Fatalf("unknown exact date: %d writes=%d", rec.Code, f.writes)
	}
	for _, tc := range []struct {
		amount string
		cents  int64
	}{{"-123.45", -12345}, {"52.04", 5204}, {"52.04", 5204}, {"0", 0}} {
		rec := send(s, "PUT", path, body(tc.amount), goodToken)
		var receipt struct {
			ID    string `json:"windowId"`
			Start string `json:"windowStart"`
			Minor int64  `json:"rubMinor"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil || rec.Code != http.StatusOK || receipt.ID != "fixed-test-id" || receipt.Start != date || receipt.Minor != tc.cents || f.minor != tc.cents {
			t.Fatalf("write %s: rec=%d err=%v receipt=%+v stored=%d", tc.amount, rec.Code, err, receipt, f.minor)
		}
		read := send(s, "GET", "/api/plan/window?cur=RUB", "", goodToken)
		var view WindowView
		if err := json.Unmarshal(read.Body.Bytes(), &view); err != nil || read.Code != http.StatusOK {
			t.Fatalf("read: %d %v", read.Code, err)
		}
		adj := view.KPI.FixedBalanceAdjustment
		if tc.cents == 0 && adj != nil || tc.cents != 0 && (adj == nil || adj.RUBMinor != tc.cents) {
			t.Fatalf("exact DTO for %d cents: %+v", tc.cents, adj)
		}
	}
}
