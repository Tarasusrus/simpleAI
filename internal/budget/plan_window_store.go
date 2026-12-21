package budget

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Окна плана (ADR-021): бизнес-сущность со своей таблицей.

// ErrPlanWindowNotFound — окна нет в области (или оно удалено).
var ErrPlanWindowNotFound = errors.New("budget: окно плана не найдено")

// PlanWindow — окно плана; даты — UTC-полночь.
type PlanWindow struct {
	FixedBalanceRUBMinor int64
	ID                   uuid.UUID
	Start, End           time.Time
	Deleted              bool
	// EndFixed — конец поставил владелец: окно само не растёт до следующего (ADR-022).
	EndFixed bool
}

// CreatePlanWindow сохраняет окно в чат и возвращает id. Действующее окно с тем же началом в чате уже есть —
// возвращает его id: повтор безопасен.
func (s *Store) CreatePlanWindow(ctx context.Context, chatID int64, start, end time.Time, endFixed bool) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `
		INSERT INTO plan_window (chat_id, start_date, end_date, end_fixed) VALUES ($1, $2::date, $3::date, $4)
		ON CONFLICT (chat_id, start_date) WHERE NOT deleted DO NOTHING
		RETURNING id`, chatID, start, end, endFixed).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = s.pool.QueryRow(ctx, `
			SELECT id FROM plan_window WHERE chat_id = $1 AND start_date = $2::date AND NOT deleted`, chatID, start).Scan(&id)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("create plan window: %w", err)
	}
	return id, nil
}

// UpdatePlanWindow меняет даты действующего окна области. Нет окна — ErrPlanWindowNotFound.
func (s *Store) UpdatePlanWindow(ctx context.Context, chatIDs []int64, id uuid.UUID, start, end time.Time, endFixed bool) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE plan_window SET start_date = $3::date, end_date = $4::date, end_fixed = $5, updated_at = now()
		WHERE id = $2 AND chat_id = ANY($1) AND NOT deleted`, chatIDs, id, start, end, endFixed)
	if err != nil {
		return fmt.Errorf("update plan window: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPlanWindowNotFound
	}
	return nil
}

// DeletePlanWindow помечает действующее окно области удалённым. Нет окна — ErrPlanWindowNotFound.
func (s *Store) DeletePlanWindow(ctx context.Context, chatIDs []int64, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE plan_window SET deleted = true, updated_at = now()
		WHERE id = $2 AND chat_id = ANY($1) AND NOT deleted`, chatIDs, id)
	if err != nil {
		return fmt.Errorf("delete plan window: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPlanWindowNotFound
	}
	return nil
}

// PlanWindows возвращает окна области, включая удалённые, по дате начала.
func (s *Store) PlanWindows(ctx context.Context, chatIDs []int64) ([]PlanWindow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT w.id, w.start_date, w.end_date, w.deleted, w.end_fixed, COALESCE(a.rub_minor, 0)
		FROM plan_window w
		LEFT JOIN plan_window_balance_adjustment a ON a.window_id = w.id
		WHERE w.chat_id = ANY($1) ORDER BY w.start_date, w.created_at, w.id`, chatIDs)
	if err != nil {
		return nil, fmt.Errorf("plan windows: %w", err)
	}
	defer rows.Close()
	var out []PlanWindow
	for rows.Next() {
		var x PlanWindow
		if err := rows.Scan(&x.ID, &x.Start, &x.End, &x.Deleted, &x.EndFixed, &x.FixedBalanceRUBMinor); err != nil {
			return nil, fmt.Errorf("plan windows scan: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
