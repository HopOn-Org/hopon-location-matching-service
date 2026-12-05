package usecase

import (
	"context"
	"errors"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"reflect"
	"testing"
)

type fakeETAProvider struct {
	routes  []ports.PickupRoute
	err     error
	origins []domain.GeoPoint
	pickup  domain.GeoPoint
	calls   int
}

func (f *fakeETAProvider) ComputePickupETAs(_ context.Context, origins []domain.GeoPoint, pickup domain.GeoPoint) ([]ports.PickupRoute, error) {
	f.calls++
	f.origins = origins
	f.pickup = pickup
	return f.routes, f.err
}

func TestCalculatePickupETAsPartialAndOrder(t *testing.T) {
	old := int64(999)
	pickup := domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}
	candidates := []domain.MatchingCandidate{
		{DriverID: "a", VehicleID: "vehicle-a", Point: pickup, DistanceMeters: 100, PickupETASeconds: &old},
		{DriverID: "b", Point: domain.GeoPoint{Latitude: 6.928, Longitude: 79.861}, PickupETASeconds: &old, PickupRoadDistanceMeters: &old},
		{DriverID: "c", Point: domain.GeoPoint{Latitude: 6.929, Longitude: 79.861}},
	}
	before := append([]domain.MatchingCandidate(nil), candidates...)
	f := &fakeETAProvider{routes: []ports.PickupRoute{{Available: true, DurationSeconds: 240, DistanceMeters: 2600}, {}, {Available: true, DurationSeconds: 0, DistanceMeters: 0}}}
	got, err := NewCalculatePickupETAs(f).Execute(context.Background(), pickup, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, candidates) || old != 999 {
		t.Fatal("input mutated")
	}
	if f.calls != 1 || f.pickup != pickup || len(f.origins) != 3 {
		t.Fatal("incorrect provider call")
	}
	for i := range got {
		if got[i].DriverID != candidates[i].DriverID || f.origins[i] != candidates[i].Point {
			t.Fatal("order changed")
		}
	}
	if *got[0].PickupETASeconds != 240 || *got[0].PickupRoadDistanceMeters != 2600 || got[0].VehicleID != "vehicle-a" || got[0].DistanceMeters != 100 {
		t.Fatalf("lost data: %+v", got[0])
	}
	if got[1].PickupETASeconds != nil || got[1].PickupRoadDistanceMeters != nil {
		t.Fatal("unavailable route retained old ETA")
	}
	if got[2].PickupETASeconds == nil || *got[2].PickupETASeconds != 0 || *got[2].PickupRoadDistanceMeters != 0 {
		t.Fatal("valid zero route rejected")
	}
}

func TestCalculatePickupETAsValidation(t *testing.T) {
	point := domain.GeoPoint{Latitude: 6, Longitude: 79}
	one := []domain.MatchingCandidate{{DriverID: "a", Point: point}}
	failure := errors.New("failed")
	cases := []struct {
		name       string
		pickup     domain.GeoPoint
		candidates []domain.MatchingCandidate
		provider   *fakeETAProvider
		want       error
	}{
		{"pickup", domain.GeoPoint{Latitude: 100}, nil, &fakeETAProvider{}, ErrInvalidETAInput},
		{"origin", point, []domain.MatchingCandidate{{DriverID: "a", Point: domain.GeoPoint{Latitude: 100}}}, &fakeETAProvider{}, ErrInvalidETAInput},
		{"driver", point, []domain.MatchingCandidate{{Point: point}}, &fakeETAProvider{}, ErrInvalidETAInput},
		{"limit", point, make([]domain.MatchingCandidate, 51), &fakeETAProvider{}, ErrInvalidETAInput},
		{"provider", point, one, &fakeETAProvider{err: failure}, failure},
		{"count", point, one, &fakeETAProvider{}, ErrInvalidETAResult},
		{"duration", point, one, &fakeETAProvider{routes: []ports.PickupRoute{{Available: true, DurationSeconds: -1}}}, ErrInvalidETAResult},
		{"distance", point, one, &fakeETAProvider{routes: []ports.PickupRoute{{Available: true, DistanceMeters: -1}}}, ErrInvalidETAResult},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewCalculatePickupETAs(tc.provider).Execute(context.Background(), tc.pickup, tc.candidates)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.want == ErrInvalidETAInput && tc.provider.calls != 0 {
				t.Fatal("invalid input called provider")
			}
		})
	}
	f := &fakeETAProvider{}
	u := NewCalculatePickupETAs(f)
	got, err := u.Execute(context.Background(), point, nil)
	if err != nil || got == nil || len(got) != 0 || f.calls != 0 {
		t.Fatal("empty input called provider")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := u.Execute(ctx, point, one); !errors.Is(err, context.Canceled) || f.calls != 0 {
		t.Fatal("cancellation ignored")
	}
	if _, err := NewCalculatePickupETAs(nil).Execute(context.Background(), point, one); !errors.Is(err, ErrETAProviderMissing) {
		t.Fatal(err)
	}
}
