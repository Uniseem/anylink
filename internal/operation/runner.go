package operation

import (
	"context"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// Runner coordinates configuration transaction phases (T11).
type Runner struct {
	Store *repository.Store
}

// Advance moves operation toward succeeded when all participants applied config.
func (r *Runner) Advance(ctx context.Context, opID domain.OperationID) error {
	op, err := r.Store.GetOperation(ctx, opID)
	if err != nil {
		return err
	}
	if op.State.IsTerminal() {
		return nil
	}
	next := domain.OpSucceeded
	switch op.State {
	case domain.OpPlanning:
		next = domain.OpPreparing
	case domain.OpPreparing:
		next = domain.OpPrepared
	case domain.OpPrepared:
		next = domain.OpActivating
	case domain.OpActivating:
		next = domain.OpVerifying
	case domain.OpVerifying:
		next = domain.OpCommitDecided
	case domain.OpCommitDecided:
		next = domain.OpFinalizing
	case domain.OpFinalizing:
		next = domain.OpSucceeded
	}
	return r.Store.UpdateOperationState(ctx, nil, opID, next, `{}`)
}
