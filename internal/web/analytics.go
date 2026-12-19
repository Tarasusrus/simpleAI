package web

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"simpleAI/internal/analytics"
)

// A private, operator-selected file only. Never accept a path in a request.
func (s *Server) handleAnalytics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.txEditor == nil {
		http.NotFound(w, r)
		return
	}
	journal, err := analytics.Build(r.Context(), s.txEditor, analytics.Today(), true)
	if err != nil {
		writeError(w, 500, "Не удалось сверить журнал")
		return
	}
	var snapshot json.RawMessage
	if path := analytics.File(); path != "" {
		f, err := os.Open(path)
		if err != nil {
			writeError(w, 500, "Снимок недоступен")
			return
		}

		data, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
		if closeErr := f.Close(); closeErr != nil {
			writeError(w, 500, "Ошибка чтения сводки")
			return
		}
		var meta struct {
			AsOf   string
			Ledger []json.RawMessage
		}
		if err != nil || len(data) > 8<<20 || json.Unmarshal(data, &meta) != nil || meta.AsOf == "" || meta.Ledger == nil {
			writeError(w, 500, "Проверьте формат снимка")
			return
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) != nil {
			writeError(w, 500, "Ошибка структуры")
			return
		}
		summary := map[string]json.RawMessage{}
		for _, key := range []string{"asOf", "cash", "baht", "assets", "payments", "target", "fx", "subscriptions", "starting", "annual", "parents", "scenarios", "months", "tactics", "creditCheck", "limits", "events"} {
			if v, ok := fields[key]; ok {
				summary[key] = v
			}
		}
		snapshot, err = json.Marshal(summary)
		if err != nil {
			writeError(w, 500, "Ошибка сводки")
			return
		}
	}
	writeJSON(w, map[string]any{"journal": journal, "snapshot": snapshot, "monitor": analytics.Latest()})
}
