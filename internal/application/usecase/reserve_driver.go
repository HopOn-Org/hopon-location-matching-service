package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

const maxReservationCandidates = 50

type ReserveDriverInput struct {
	RideID      string
	VehicleType string
	Candidates  []domain.MatchingCandidate
}

type ReserveDriverResult struct {
	Reservation         domain.DriverReservation
	CandidatesAttempted int
}

type ReserveDriver struct {
	repo      ports.DriverReservationRepository
	leaseTTL  time.Duration
	maxGPSAge time.Duration
}

func NewReserveDriver(repo ports.DriverReservationRepository, leaseTTL, maxGPSAge time.Duration) *ReserveDriver {
	return &ReserveDriver{repo: repo, leaseTTL: leaseTTL, maxGPSAge: maxGPSAge}
}

func (u *ReserveDriver) Execute(ctx context.Context, input ReserveDriverInput) (ReserveDriverResult, error) {
	var result ReserveDriverResult
	if u == nil || u.repo == nil {
		return result, domain.ErrReservationInvalidInput
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}

	vehicleType := strings.ToUpper(strings.TrimSpace(input.VehicleType))
	if !validMatchingID(input.RideID) ||
		(domain.Vehicle{VehicleID: "validation", VehicleType: vehicleType}).Validate() != nil ||
		u.leaseTTL < time.Millisecond || u.leaseTTL > 30*time.Second ||
		u.maxGPSAge < time.Millisecond || len(input.Candidates) > maxReservationCandidates {
		return result, domain.ErrReservationInvalidInput
	}

	request := domain.ReserveDriverRequest{
		RideID:      input.RideID,
		VehicleType: vehicleType,
		LeaseTTL:    u.leaseTTL,
		MaxGPSAge:   u.maxGPSAge,
	}

	seen := make(map[string]struct{}, len(input.Candidates))

	for _, candidate := range input.Candidates {
		request.DriverID, request.VehicleID = candidate.DriverID, candidate.VehicleID
		if request.Validate() != nil || strings.ToUpper(strings.TrimSpace(candidate.VehicleType)) != vehicleType || candidate.PickupETASeconds == nil || candidate.PickupRoadDistanceMeters == nil || *candidate.PickupETASeconds < 0 || *candidate.PickupRoadDistanceMeters < 0 {
			return result, domain.ErrReservationInvalidInput
		}

		if _, exists := seen[candidate.DriverID]; exists {
			return result, domain.ErrReservationInvalidInput
		}

		seen[candidate.DriverID] = struct{}{}
	}

	for _, candidate := range input.Candidates {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		request.DriverID, request.VehicleID = candidate.DriverID, candidate.VehicleID
		result.CandidatesAttempted++
		reservation, err := u.repo.TryReserve(ctx, request)
		if err == nil {
			result.Reservation = reservation
			return result, nil
		}

		switch {
		case errors.Is(err, domain.ErrReservationDriverUnavailable), errors.Is(err, domain.ErrReservationDriverLocked), errors.Is(err, domain.ErrReservationCandidateChanged), errors.Is(err, domain.ErrReservationStaleLocation), errors.Is(err, domain.ErrReservationNotIndexed):
			continue
		default:
			return result, fmt.Errorf("reserve ranked candidate: %w", err)
		}
	}

	return result, domain.ErrNoReservableDriver
}
