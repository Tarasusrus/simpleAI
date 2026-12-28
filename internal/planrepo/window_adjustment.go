package planrepo

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"simpleAI/internal/budget"
	"simpleAI/internal/plan"
)

type WindowAdjustmentSink interface {
	PutPlanWindowAdjustment(context.Context, []int64, time.Time, int64) (uuid.UUID, error)
}

type WindowAdjustmentStore struct{ sink WindowAdjustmentSink }

func NewWindowAdjustmentStore(sink WindowAdjustmentSink) *WindowAdjustmentStore {
	return &WindowAdjustmentStore{sink: sink}
}

func (s *WindowAdjustmentStore) PutWindowAdjustment(ctx context.Context, scope plan.Scope, start plan.Date, rubMinor int64) (string, error) {
	if len(scope.ChatIDs) == 0 {
		return "", errEmptyScope
	}
	id, err := s.sink.PutPlanWindowAdjustment(ctx, scope.ChatIDs, *dbDate(&start), rubMinor)
	if errors.Is(err, budget.ErrPlanWindowAmbiguous) {
		return "", plan.ErrWindowAdjustmentAmbiguous
	}
	if err != nil {
		return "", mapWindowErr(err)
	}
	return id.String(), nil
}
