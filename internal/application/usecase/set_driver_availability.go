package usecase

import (
	"context"
	"fmt"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

type SetDriverAvailability struct {
	stateRepo     ports.DriverStateRepository
	maxAge        time.Duration
	maxFutureSkew time.Duration
}

type SetAvailabilityInput struct {
	OnlineSessionID string
	Vehicle         domain.Vehicle
	DriverID        string
	Status          domain.DriverAvailability
	EventAt         time.Time
}

func NewSetDriverAvailability(
	stateRepo ports.DriverStateRepository,
	maxAge time.Duration,
	maxFutureSkew time.Duration,
) *SetDriverAvailability {
	return &SetDriverAvailability{
		stateRepo:     stateRepo,
		maxAge:        maxAge,
		maxFutureSkew: maxFutureSkew,
	}
}

func (u *SetDriverAvailability) Execute(
	ctx context.Context,
	input SetAvailabilityInput,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if !validDriverID.MatchString(input.DriverID) {
		return fmt.Errorf("invalid driver ID")
	}

	if !input.Status.IsDriverControlled() {
		return fmt.Errorf(
			"drivers cannot set availability to %s",
			input.Status,
		)
	}

	if err := validateEventTime(
		input.EventAt,
		u.maxAge,
		u.maxFutureSkew,
	); err != nil {
		return err
	}

	saveCtx, cancel := context.WithTimeout(
		ctx,
		3*time.Second,
	)
	defer cancel()

	if input.OnlineSessionID != "" {
		if repo, ok := u.stateRepo.(ports.SessionAvailabilityRepository); ok {
			return repo.SetSessionAvailability(saveCtx, input.DriverID, input.Status, input.EventAt.UTC(), input.OnlineSessionID, input.Vehicle)
		}
		return domain.ErrOnlineInvalid
	}
	return u.stateRepo.SetAvailability(
		saveCtx,
		input.DriverID,
		input.Status,
		input.EventAt.UTC(),
		input.Vehicle,
	)
}
