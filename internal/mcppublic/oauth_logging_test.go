package mcppublic

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistrationLogsOnlyBoundedCallbackHostAndPath(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	path := "/callback/" + strings.Repeat("a", 1024)
	body, err := json.Marshal(map[string][]string{
		"redirect_uris": {"https://private-user:private-password@agent.example" + path + "?code=private-code#private-fragment"},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("registration returned %d", res.Code)
	}
	var event struct{ Host, Path string }
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if event.Host != "agent.example" || !strings.HasPrefix(event.Path, "/callback/") || !strings.HasPrefix(path, event.Path) || len(event.Path) >= len(path) {
		t.Fatal("refusal log did not contain the callback host and a bounded path")
	}
	if strings.Contains(logs.String(), "private-") {
		t.Fatal("refusal log contained private callback components")
	}
}
