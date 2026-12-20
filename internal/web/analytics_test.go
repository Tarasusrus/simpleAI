package web

import (
	"os"
	"strings"
	"testing"
)

func TestAnalyticsAccess(t *testing.T) {
	s := txServer(t, &fakeTxEditor{})
	url := "/api/plan/analytics"
	t.Setenv("PLAN_ANALYTICS_FILE", "")
	if do(s, "GET", url, "").Code != 401 {
		t.Fatal("missing auth")
	}
	for _, path := range []string{"/analytics", "/analytics.html"} {
		if res := do(s, "GET", path, ""); res.Code != 302 || res.Header().Get("Location") != "/" {
			t.Fatal("expected redirect to plan", path)
		}
	}
	if do(s, "GET", url, goodToken).Code != 200 {
		t.Fatal("live journal unavailable")
	}
	if res := do(s, "GET", "/analytics?section=forecast", ""); res.Code != 200 || !strings.Contains(res.Body.String(), "analytics.js") {
		t.Fatal("missing secondary page")
	}
	f := t.TempDir() + "/data.json"
	t.Setenv("PLAN_ANALYTICS_FILE", f)
	if do(s, "GET", url, goodToken).Code != 500 {
		t.Fatal("missing file not detected")
	}
	if err := os.WriteFile(f, []byte(`{"asOf":"2026-01-01","ledger":["private-entry"],"recent":["private-entry"],"unknown":"private-entry"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := do(s, "GET", url, goodToken)
	if strings.Contains(r.Body.String(), "private-entry") || r.Code != 200 || !strings.Contains(r.Body.String(), "2026-01-01") || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
		t.Fatal(r.Code, r.Body)
	}
}
