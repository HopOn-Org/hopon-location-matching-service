package usecase

import (
	"context"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"time"
)

type ReleaseDriverReservationInput struct{ RideID, DriverID, ReservationID string }

type ReleaseDriverReservation struct {
	repo      ports.ReservationLifecycleRepository
	maxGPSAge time.Duration
}

func NewReleaseDriverReservation(repo ports.ReservationLifecycleRepository, maxGPSAge time.Duration) *ReleaseDriverReservation {
	return &ReleaseDriverReservation{repo: repo, maxGPSAge: maxGPSAge}
}

func (u *ReleaseDriverReservation) Execute(ctx context.Context, in ReleaseDriverReservationInput) (domain.ReservationReleaseResult, error) {
	var empty domain.ReservationReleaseResult
	if u == nil || u.repo == nil {
		return empty, domain.ErrReservationInvalidInput
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	req := domain.ReleaseReservationRequest{RideID: in.RideID, DriverID: in.DriverID, ReservationID: in.ReservationID, MaxGPSAge: u.maxGPSAge}
	if err := req.Validate(); err != nil {
		return empty, err
	}
	return u.repo.Release(ctx, req)
}
