package budget

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

var ErrPlanWindowAmbiguous = errors.New("budget: несколько окон с этой датой начала")

// PutPlanWindowAdjustment replaces the signed adjustment for one existing window.
// The selection and write share a statement, so a concurrent window edit cannot
// redirect the write to a window in another scope or with another start date.
func (s *Store) PutPlanWindowAdjustment(ctx context.Context, chatIDs []int64, start time.Time, rubMinor int64) (uuid.UUID, error) {
	var count int
	var id *uuid.UUID
	err := s.pool.QueryRow(ctx, `
		WITH candidates AS (
			SELECT id FROM plan_window
			WHERE chat_id = ANY($1) AND start_date = $2 AND NOT deleted
			FOR UPDATE
		), saved AS (
			INSERT INTO plan_window_balance_adjustment (window_id, rub_minor)
			SELECT id, $3 FROM candidates
			WHERE (SELECT count(*) FROM candidates) = 1
			ON CONFLICT (window_id) DO UPDATE SET rub_minor = EXCLUDED.rub_minor
			RETURNING window_id
		)
		SELECT (SELECT count(*) FROM candidates), (SELECT window_id FROM saved)
	`, chatIDs, start, rubMinor).Scan(&count, &id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("save plan window adjustment: %w", err)
	}
	if count > 1 {
		return uuid.Nil, ErrPlanWindowAmbiguous
	}
	if id == nil {
		return uuid.Nil, ErrPlanWindowNotFound
	}
	return *id, nil
}
