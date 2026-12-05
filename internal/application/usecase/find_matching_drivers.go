package usecase

import (
	"context"
	"fmt"
	"regexp"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

type FindMatchingDriversInput struct {
	Pickup       domain.GeoPoint
	VehicleType  string
	RadiusMeters float64
	Limit        int
}

type FindMatchingDriversResult struct {
	Candidates        []domain.MatchingCandidate
	CellsSearched     int
	CandidatesChecked int
}

type FindMatchingDrivers struct{ search *FindNearbyDrivers }

func NewFindMatchingDrivers(coverer ports.GeoCellCoverer, reader ports.NearbyDriverReader, config NearbySearchConfig) *FindMatchingDrivers {
	return &FindMatchingDrivers{search: NewFindNearbyDrivers(coverer, reader, config)}
}

var matchingUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validMatchingID(id string) bool {
	return matchingUUID.MatchString(id) && id != "00000000-0000-0000-0000-000000000000"
}

func (u *FindMatchingDrivers) Execute(ctx context.Context, input FindMatchingDriversInput) (FindMatchingDriversResult, error) {
	if err := ctx.Err(); err != nil {
		return FindMatchingDriversResult{}, err
	}
	if err := (domain.Vehicle{VehicleID: "validation", VehicleType: input.VehicleType}).Validate(); err != nil {
		return FindMatchingDriversResult{}, fmt.Errorf("invalid matching vehicle type: %w", err)
	}
	result, err := u.search.execute(ctx, FindNearbyDriversInput{
		Point: input.Pickup, RadiusMeters: input.RadiusMeters, Limit: input.Limit,
	}, func(driver domain.DriverState) bool {
		return driver.MatchingEligible && driver.VehicleType == input.VehicleType &&
			validMatchingID(driver.DriverID) && validMatchingID(driver.VehicleID)
	})
	if err != nil {
		return FindMatchingDriversResult{}, err
	}
	candidates := make([]domain.MatchingCandidate, 0, len(result.Drivers))
	for _, driver := range result.Drivers {
		candidates = append(candidates, domain.MatchingCandidate{
			DriverID: driver.DriverID, VehicleID: driver.VehicleID, VehicleType: driver.VehicleType,
			Point: driver.Point, DistanceMeters: driver.DistanceMeters, LastSeenAt: driver.LastSeenAt,
		})
	}
	return FindMatchingDriversResult{Candidates: candidates, CellsSearched: result.CellsSearched, CandidatesChecked: result.CandidatesChecked}, nil
}
