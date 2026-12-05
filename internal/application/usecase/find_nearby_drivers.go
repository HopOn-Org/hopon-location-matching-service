package usecase

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

type NearbySearchConfig struct {
	MaxRadiusMeters float64
	MaxCells        int
	MaxCandidates   int
	MaxResults      int
	Freshness       time.Duration
	QueryTimeout    time.Duration
}

type FindNearbyDriversInput struct {
	Point        domain.GeoPoint
	RadiusMeters float64
	Limit        int
}

type FindNearbyDriversResult struct {
	Drivers           []domain.NearbyDriver
	CellsSearched     int
	CandidatesChecked int
}

type FindNearbyDrivers struct {
	geoCoverer ports.GeoCellCoverer
	reader     ports.NearbyDriverReader
	config     NearbySearchConfig
}

func NewFindNearbyDrivers(
	geoCoverer ports.GeoCellCoverer,
	reader ports.NearbyDriverReader,
	config NearbySearchConfig,
) *FindNearbyDrivers {
	return &FindNearbyDrivers{
		geoCoverer: geoCoverer,
		reader:     reader,
		config:     config,
	}
}

func (u *FindNearbyDrivers) Execute(
	ctx context.Context,
	input FindNearbyDriversInput,
) (FindNearbyDriversResult, error) {
	return u.execute(ctx, input, nil)
}

func (u *FindNearbyDrivers) execute(ctx context.Context, input FindNearbyDriversInput, eligible func(domain.DriverState) bool) (FindNearbyDriversResult, error) {

	if err := ctx.Err(); err != nil {
		return FindNearbyDriversResult{}, err
	}

	if err := input.Point.Validate(); err != nil {
		return FindNearbyDriversResult{}, err
	}

	if math.IsNaN(input.RadiusMeters) ||
		math.IsInf(input.RadiusMeters, 0) ||
		input.RadiusMeters <= 0 ||
		input.RadiusMeters > u.config.MaxRadiusMeters {
		return FindNearbyDriversResult{},
			fmt.Errorf("invalid nearby search radius")
	}

	if input.Limit <= 0 ||
		input.Limit > u.config.MaxResults {
		return FindNearbyDriversResult{},
			fmt.Errorf("invalid nearby search limit")
	}

	if math.IsNaN(u.config.MaxRadiusMeters) || math.IsInf(u.config.MaxRadiusMeters, 0) || u.config.MaxRadiusMeters <= 0 ||
		u.config.MaxResults <= 0 || u.config.MaxResults > u.config.MaxCandidates || u.config.Freshness <= 0 ||
		u.config.MaxCells <= 0 ||
		u.config.MaxCandidates <= 0 ||
		u.config.QueryTimeout <= 0 {
		return FindNearbyDriversResult{},
			fmt.Errorf("invalid nearby search configuration")
	}

	cells, err := u.geoCoverer.CoveringCells(
		input.Point,
		input.RadiusMeters,
		u.config.MaxCells,
	)

	if err != nil {
		return FindNearbyDriversResult{},
			fmt.Errorf("cover nearby H3 cells: %w", err)
	}

	now := time.Now().UTC()
	cutoff := now.Add(-u.config.Freshness)

	queryCtx, cancel := context.WithTimeout(
		ctx,
		u.config.QueryTimeout,
	)
	defer cancel()

	candidates, err := u.reader.FindCandidates(
		queryCtx,
		cells,
		cutoff,
		u.config.MaxCandidates,
	)

	if err != nil {
		return FindNearbyDriversResult{},
			fmt.Errorf("find nearby candidates: %w", err)
	}

	nearby := make([]domain.NearbyDriver, 0)

	for _, driver := range candidates {
		if eligible != nil && !eligible(driver) {
			continue
		}
		if driver.Point.Validate() != nil {
			continue
		}
		if driver.Availability != domain.DriverAvailable {
			continue
		}

		if driver.UpdatedAt.Before(cutoff) ||
			driver.UpdatedAt.After(now) {
			continue
		}

		distance := domain.DistanceMeters(
			input.Point,
			driver.Point,
		)

		if distance > input.RadiusMeters {
			continue
		}

		nearby = append(nearby, domain.NearbyDriver{
			VehicleID:      driver.VehicleID,
			DriverID:       driver.DriverID,
			VehicleType:    driver.VehicleType,
			Point:          driver.Point,
			Cell:           driver.Cell,
			DistanceMeters: distance,
			LastSeenAt:     driver.UpdatedAt,
		})
	}

	sort.Slice(nearby, func(i, j int) bool {
		if nearby[i].DistanceMeters ==
			nearby[j].DistanceMeters {
			return nearby[i].DriverID < nearby[j].DriverID
		}

		return nearby[i].DistanceMeters <
			nearby[j].DistanceMeters
	})

	if len(nearby) > input.Limit {
		nearby = nearby[:input.Limit]
	}

	return FindNearbyDriversResult{
		Drivers:           nearby,
		CellsSearched:     len(cells),
		CandidatesChecked: len(candidates),
	}, nil
}
