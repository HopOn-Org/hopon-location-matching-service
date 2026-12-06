package usecase

import (
	"context"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"time"
)

type RecoverExpiredReservations struct {
	repo      ports.ReservationLifecycleRepository
	batchSize int
	maxGPSAge time.Duration
}

func NewRecoverExpiredReservations(repo ports.ReservationLifecycleRepository, batchSize int, maxGPSAge time.Duration) *RecoverExpiredReservations {
	return &RecoverExpiredReservations{repo: repo, batchSize: batchSize, maxGPSAge: maxGPSAge}
}
func (u *RecoverExpiredReservations) Execute(ctx context.Context) (domain.ReservationRecoveryStats, error) {
	var empty domain.ReservationRecoveryStats
	if u == nil || u.repo == nil || u.batchSize <= 0 || u.batchSize > 500 || u.maxGPSAge < time.Millisecond {
		return empty, domain.ErrReservationInvalidInput
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return u.repo.RecoverExpired(ctx, u.batchSize, u.maxGPSAge.Milliseconds())
}
