package plan

import (
	"context"
	"errors"
)

var ErrWindowAdjustmentAmbiguous = errors.New("plan: несколько окон с этой датой начала")

type WindowAdjustmentStore interface {
	PutWindowAdjustment(context.Context, Scope, Date, int64) (string, error)
}

func (s *Service) WithWindowAdjustmentStore(store WindowAdjustmentStore) *Service {
	s.adjustments = store
	return s
}

// PutWindowAdjustment replaces a fixed signed amount in ruble kopecks for an
// existing window. The amount is independent of its income and spending.
func (s *Service) PutWindowAdjustment(ctx context.Context, start Date, rubMinor int64) (string, error) {
	if s.adjustments == nil {
		return "", ErrReadOnly
	}
	if !start.Valid() {
		return "", ErrBadDate
	}
	if rubMinor < -maxAmountMinor || rubMinor > maxAmountMinor {
		return "", ErrAmountTooLarge
	}
	return s.adjustments.PutWindowAdjustment(ctx, s.scope, start, rubMinor)
}

func (c calc) fixedBalanceAdjustment(w Window) (int64, error) {
	if w.FixedBalanceRUBMinor == 0 {
		return 0, nil
	}
	return Convert(c.in.Rate, Money{Minor: w.FixedBalanceRUBMinor, Cur: CurRUB}, c.in.Cur)
}
