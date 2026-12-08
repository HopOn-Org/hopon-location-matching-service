package usecase

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

var validDriverID = regexp.MustCompile(
	`^[A-Za-z0-9_-]{1,64}$`,
)

type UpdateLocationInput struct {
	OnlineSessionID string
	Vehicle         domain.Vehicle
	DriverID        string
	Point           domain.GeoPoint
	RecordedAt      time.Time
}

type UpdateDriverLocation struct {
	geoIndexer    ports.GeoIndexer
	stateRepo     ports.DriverStateRepository
	maxAge        time.Duration
	maxFutureSkew time.Duration
}

func NewUpdateDriverLocation(
	geoIndexer ports.GeoIndexer,
	stateRepo ports.DriverStateRepository,
	maxAge time.Duration,
	maxFutureSkew time.Duration,
) *UpdateDriverLocation {
	return &UpdateDriverLocation{
		geoIndexer:    geoIndexer,
		stateRepo:     stateRepo,
		maxAge:        maxAge,
		maxFutureSkew: maxFutureSkew,
	}
}

func (u *UpdateDriverLocation) Execute(
	ctx context.Context,
	input UpdateLocationInput,
) (domain.DriverLocation, error) {
	if err := ctx.Err(); err != nil {
		return domain.DriverLocation{}, err
	}

	if !validDriverID.MatchString(input.DriverID) {
		return domain.DriverLocation{},
			fmt.Errorf("invalid driver ID")
	}

	if err := input.Point.Validate(); err != nil {
		return domain.DriverLocation{}, err
	}

	if err := validateEventTime(
		input.RecordedAt,
		u.maxAge,
		u.maxFutureSkew,
	); err != nil {
		return domain.DriverLocation{}, err
	}

	cell, err := u.geoIndexer.CellForPoint(input.Point)
	if err != nil {
		return domain.DriverLocation{},
			fmt.Errorf("calculate H3 cell: %w", err)
	}

	location := domain.DriverLocation{
		Vehicle: input.Vehicle, OnlineSessionID: input.OnlineSessionID,
		DriverID:   input.DriverID,
		Point:      input.Point,
		Cell:       cell,
		RecordedAt: input.RecordedAt.UTC(),
		UpdatedAt:  time.Now().UTC(),
	}

	saveCtx, cancel := context.WithTimeout(
		ctx,
		3*time.Second,
	)
	defer cancel()

	if err := u.stateRepo.Save(
		saveCtx,
		location,
	); err != nil {
		return domain.DriverLocation{},
			fmt.Errorf("save driver location: %w", err)
	}

	return location, nil
}
