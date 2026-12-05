package usecase

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"hopon-location-matching-service/internal/domain"
)

type matchingCoverer struct{ err error }

func (c matchingCoverer) CoveringCells(domain.GeoPoint, float64, int) ([]domain.Cell, error) {
	return []domain.Cell{{ID: "cell", Resolution: 9}}, c.err
}

type matchingReader struct {
	drivers []domain.DriverState
	err     error
}

func (r matchingReader) FindCandidates(ctx context.Context, cells []domain.Cell, since time.Time, max int) ([]domain.DriverState, error) {
	return r.drivers, r.err
}
func matchingConfig() NearbySearchConfig {
	return NearbySearchConfig{MaxRadiusMeters: 5000, MaxCells: 2000, MaxCandidates: 2000, MaxResults: 50, Freshness: 30 * time.Second, QueryTimeout: time.Second}
}
func matchingInput() FindMatchingDriversInput {
	return FindMatchingDriversInput{Pickup: domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}, VehicleType: "MINI", RadiusMeters: 1000, Limit: 10}
}
func matchingDriver() domain.DriverState {
	return domain.DriverState{DriverID: "6f76cd04-7f15-4299-85d0-d63c43245a21", VehicleID: "9e40d5ab-32cb-4f8b-a97b-00d1d6064c3e", VehicleType: "MINI", MatchingEligible: true, Availability: domain.DriverAvailable, Point: matchingInput().Pickup, UpdatedAt: time.Now().Add(-time.Second)}
}

func TestMatchingFilters(t *testing.T) {
	cases := []struct {
		name   string
		change func(*domain.DriverState)
	}{
		{"wrong type", func(d *domain.DriverState) { d.VehicleType = "TUK" }},
		{"ineligible or missing", func(d *domain.DriverState) { d.MatchingEligible = false }},
		{"offline", func(d *domain.DriverState) { d.Availability = domain.DriverOffline }},
		{"busy", func(d *domain.DriverState) { d.Availability = domain.DriverBusy }},
		{"reserved", func(d *domain.DriverState) { d.Availability = domain.DriverReserved }},
		{"stale", func(d *domain.DriverState) { d.UpdatedAt = time.Now().Add(-time.Minute) }},
		{"future", func(d *domain.DriverState) { d.UpdatedAt = time.Now().Add(time.Minute) }},
		{"outside radius", func(d *domain.DriverState) { d.Point.Latitude += 1 }},
		{"invalid coordinate", func(d *domain.DriverState) { d.Point.Latitude = math.NaN() }},
		{"invalid driver ID", func(d *domain.DriverState) { d.DriverID = "123" }},
		{"missing vehicle ID", func(d *domain.DriverState) { d.VehicleID = "" }},
		{"nil UUID", func(d *domain.DriverState) { d.VehicleID = "00000000-0000-0000-0000-000000000000" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := matchingDriver()
			tc.change(&d)
			u := NewFindMatchingDrivers(matchingCoverer{}, matchingReader{drivers: []domain.DriverState{d}}, matchingConfig())
			got, err := u.Execute(context.Background(), matchingInput())
			if err != nil || len(got.Candidates) != 0 {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestMatchingOrderingAndLimitAfterFiltering(t *testing.T) {
	first := matchingDriver()
	first.Point.Latitude += 0.001
	second := first
	second.DriverID = "6f76cd04-7f15-4299-85d0-d63c43245a22"
	far := matchingDriver()
	far.Point.Latitude += 0.002
	wrong := matchingDriver()
	wrong.VehicleType = "TUK"
	u := NewFindMatchingDrivers(matchingCoverer{}, matchingReader{drivers: []domain.DriverState{wrong, far, second, first}}, matchingConfig())
	in := matchingInput()
	in.Limit = 2
	got, err := u.Execute(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 2 || got.Candidates[0].DriverID != first.DriverID || got.Candidates[1].DriverID != second.DriverID {
		t.Fatalf("unexpected order: %+v", got)
	}
	if got.Candidates[0].VehicleID != first.VehicleID || got.Candidates[0].DistanceMeters <= 0 || !got.Candidates[0].LastSeenAt.Equal(first.UpdatedAt) || got.CandidatesChecked != 4 {
		t.Fatalf("lost candidate data: %+v", got)
	}
}

func TestMatchingValidationAndErrors(t *testing.T) {
	for _, change := range []func(*FindMatchingDriversInput){
		func(i *FindMatchingDriversInput) { i.VehicleType = "mini" },
		func(i *FindMatchingDriversInput) { i.VehicleType = "" },
		func(i *FindMatchingDriversInput) { i.Pickup.Latitude = 91 },
		func(i *FindMatchingDriversInput) { i.RadiusMeters = math.NaN() },
		func(i *FindMatchingDriversInput) { i.RadiusMeters = 5001 },
		func(i *FindMatchingDriversInput) { i.Limit = 0 },
	} {
		in := matchingInput()
		change(&in)
		_, err := NewFindMatchingDrivers(matchingCoverer{}, matchingReader{}, matchingConfig()).Execute(context.Background(), in)
		if err == nil {
			t.Fatalf("accepted invalid input %+v", in)
		}
	}
	sentinel := errors.New("candidate limit exceeded")
	for _, u := range []*FindMatchingDrivers{
		NewFindMatchingDrivers(matchingCoverer{err: sentinel}, matchingReader{}, matchingConfig()),
		NewFindMatchingDrivers(matchingCoverer{}, matchingReader{err: sentinel}, matchingConfig()),
	} {
		if _, err := u.Execute(context.Background(), matchingInput()); !errors.Is(err, sentinel) {
			t.Fatalf("lost error: %v", err)
		}
	}
	u := NewFindMatchingDrivers(matchingCoverer{}, matchingReader{}, matchingConfig())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := u.Execute(ctx, matchingInput()); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	got, err := u.Execute(context.Background(), matchingInput())
	if err != nil || got.Candidates == nil || len(got.Candidates) != 0 {
		t.Fatalf("empty result: %+v %v", got, err)
	}
}

func TestMatchingRadiusBoundary(t *testing.T) {
	driver := matchingDriver()
	driver.Point.Latitude += 0.001
	in := matchingInput()
	in.RadiusMeters = domain.DistanceMeters(in.Pickup, driver.Point)
	u := NewFindMatchingDrivers(matchingCoverer{}, matchingReader{drivers: []domain.DriverState{driver}}, matchingConfig())
	got, err := u.Execute(context.Background(), in)
	if err != nil || len(got.Candidates) != 1 {
		t.Fatalf("boundary excluded: %+v %v", got, err)
	}
	in.RadiusMeters -= 0.001
	got, err = u.Execute(context.Background(), in)
	if err != nil || len(got.Candidates) != 0 {
		t.Fatalf("outside boundary included: %+v %v", got, err)
	}
}
