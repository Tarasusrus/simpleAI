package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"simpleAI/internal/plan"
)

type windowAdjustmentWriter interface {
	PutWindowAdjustment(context.Context, plan.Date, int64) (string, error)
}

func (s *Server) handleWindowAdjustment(w http.ResponseWriter, r *http.Request) {
	writer, ok := s.planner.(windowAdjustmentWriter)
	if !ok {
		s.writeCommandError(w, plan.ErrReadOnly)
		return
	}
	var body struct {
		WindowStart string      `json:"windowStart"`
		AmountRUB   json.Number `json:"amountRub"`
	}
	if !decode(w, r, &body) {
		return
	}
	start, err := plan.ParseDate(body.WindowStart)
	if err != nil {
		s.writeCommandError(w, plan.ErrBadDate)
		return
	}
	raw := strings.TrimSpace(body.AmountRUB.String())
	unsigned, negative := strings.CutPrefix(raw, "-")
	amount, err := parseMinor(json.Number(unsigned))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Укажи поправку в рублях со знаком и не более чем двумя знаками после запятой.")
		return
	}
	if negative {
		amount = -amount
	}
	id, err := writer.PutWindowAdjustment(r.Context(), start, amount)
	if errors.Is(err, plan.ErrWindowAdjustmentAmbiguous) {
		writeError(w, http.StatusConflict, "На эту дату в плане есть несколько окон.")
		return
	}
	if err != nil {
		s.writeCommandError(w, err)
		return
	}
	writeJSON(w, struct {
		WindowID    string `json:"windowId"`
		WindowStart string `json:"windowStart"`
		RUBMinor    int64  `json:"rubMinor"`
	}{id, dateStr(start), amount})
}
