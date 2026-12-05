package usecase

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"

	"hopon-location-matching-service/internal/domain"
)

func rankI64(v int64) *int64 { return &v }
func rankCandidate(id string, eta, road *int64, straight float64) domain.MatchingCandidate {
	return domain.MatchingCandidate{DriverID: id, VehicleID: "vehicle-" + id, VehicleType: "MINI", Point: domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}, DistanceMeters: straight, PickupETASeconds: eta, PickupRoadDistanceMeters: road}
}
func rankIDs(candidates []domain.MatchingCandidate) []string {
	ids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.DriverID)
	}
	return ids
}

func TestRankMatchingDriversOrdering(t *testing.T) {
	cases := []struct {
		name  string
		input []domain.MatchingCandidate
		want  []string
	}{
		{"ETA first", []domain.MatchingCandidate{
			rankCandidate("A", rankI64(360), rankI64(1200), 100),
			rankCandidate("B", rankI64(180), rankI64(2000), 750),
			rankCandidate("C", rankI64(240), rankI64(850), 300),
		}, []string{"B", "C", "A"}},
		{"tie breakers", []domain.MatchingCandidate{
			rankCandidate("z", rankI64(200), rankI64(2000), 400),
			rankCandidate("y", rankI64(200), rankI64(1500), 600),
			rankCandidate("x", rankI64(200), rankI64(1500), 500),
			rankCandidate("b", rankI64(200), rankI64(1500), 500),
			rankCandidate("a", rankI64(200), rankI64(1500), 500),
		}, []string{"a", "b", "x", "y", "z"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := append([]domain.MatchingCandidate(nil), tc.input...)
			for n := 0; n < 5; n++ {
				got, err := NewRankMatchingDrivers().Execute(context.Background(), RankMatchingDriversInput{Candidates: tc.input})
				if err != nil || !reflect.DeepEqual(rankIDs(got.Candidates), tc.want) {
					t.Fatalf("got %+v, %v", got, err)
				}
			}
			if !reflect.DeepEqual(tc.input, before) {
				t.Fatal("input changed")
			}
		})
	}
}

func TestRankMatchingDriversMissingRoutes(t *testing.T) {
	u := NewRankMatchingDrivers()
	missing := rankCandidate("missing", nil, nil, 1)
	valid := rankCandidate("valid", rankI64(0), rankI64(0), 0)
	got, err := u.Execute(context.Background(), RankMatchingDriversInput{Candidates: []domain.MatchingCandidate{missing, valid}, Limit: 1})
	if err != nil || got.UnroutableCount != 1 || !reflect.DeepEqual(rankIDs(got.Candidates), []string{"valid"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = u.Execute(context.Background(), RankMatchingDriversInput{Candidates: []domain.MatchingCandidate{missing}})
	if !errors.Is(err, ErrNoRoutableCandidates) || got.UnroutableCount != 1 || got.Candidates == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = u.Execute(context.Background(), RankMatchingDriversInput{})
	if err != nil || got.Candidates == nil || len(got.Candidates) != 0 || got.UnroutableCount != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRankMatchingDriversLimitsAndIsolation(t *testing.T) {
	input := make([]domain.MatchingCandidate, MaxRankingCandidates)
	for i := range input {
		input[i] = rankCandidate(fmt.Sprintf("driver-%02d", i), rankI64(int64(50-i)), rankI64(int64(100+i)), float64(i))
	}
	for _, limit := range []int{0, 1, 2, MaxRankingCandidates} {
		got, err := NewRankMatchingDrivers().Execute(context.Background(), RankMatchingDriversInput{Candidates: input, Limit: limit})
		want := limit
		if want == 0 {
			want = DefaultRankingLimit
		}
		if err != nil || len(got.Candidates) != want || got.Candidates[0].DriverID != "driver-49" {
			t.Fatalf("limit %d: %+v %v", limit, got, err)
		}
	}
	got, err := NewRankMatchingDrivers().Execute(context.Background(), RankMatchingDriversInput{Candidates: input, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	*input[49].PickupETASeconds = 999
	*input[49].PickupRoadDistanceMeters = 999
	if *got.Candidates[0].PickupETASeconds != 1 || *got.Candidates[0].PickupRoadDistanceMeters != 149 {
		t.Fatal("result aliases input")
	}
	*got.Candidates[0].PickupETASeconds = 888
	*got.Candidates[0].PickupRoadDistanceMeters = 888
	if *input[49].PickupETASeconds != 999 || *input[49].PickupRoadDistanceMeters != 999 {
		t.Fatal("input aliases result")
	}
}

func TestRankMatchingDriversRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*RankMatchingDriversInput)
	}{
		{"negative limit", func(i *RankMatchingDriversInput) { i.Limit = -1 }},
		{"large limit", func(i *RankMatchingDriversInput) { i.Limit = 51 }},
		{"too many", func(i *RankMatchingDriversInput) { i.Candidates = make([]domain.MatchingCandidate, 51) }},
		{"driver", func(i *RankMatchingDriversInput) { i.Candidates[0].DriverID = " " }},
		{"vehicle", func(i *RankMatchingDriversInput) { i.Candidates[0].VehicleID = "" }},
		{"type", func(i *RankMatchingDriversInput) { i.Candidates[0].VehicleType = "\t" }},
		{"coordinates", func(i *RankMatchingDriversInput) { i.Candidates[0].Point.Latitude = 91 }},
		{"negative distance", func(i *RankMatchingDriversInput) { i.Candidates[0].DistanceMeters = -1 }},
		{"NaN", func(i *RankMatchingDriversInput) { i.Candidates[0].DistanceMeters = math.NaN() }},
		{"infinity", func(i *RankMatchingDriversInput) { i.Candidates[0].DistanceMeters = math.Inf(1) }},
		{"missing road", func(i *RankMatchingDriversInput) { i.Candidates[0].PickupRoadDistanceMeters = nil }},
		{"missing ETA", func(i *RankMatchingDriversInput) { i.Candidates[0].PickupETASeconds = nil }},
		{"negative ETA", func(i *RankMatchingDriversInput) { i.Candidates[0].PickupETASeconds = rankI64(-1) }},
		{"negative road", func(i *RankMatchingDriversInput) { i.Candidates[0].PickupRoadDistanceMeters = rankI64(-1) }},
		{"duplicate", func(i *RankMatchingDriversInput) { i.Candidates = append(i.Candidates, i.Candidates[0]) }},
		{"duplicate unroutable", func(i *RankMatchingDriversInput) {
			i.Candidates[0].PickupETASeconds = nil
			i.Candidates[0].PickupRoadDistanceMeters = nil
			i.Candidates = append(i.Candidates, i.Candidates[0])
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := RankMatchingDriversInput{Candidates: []domain.MatchingCandidate{rankCandidate("driver", rankI64(10), rankI64(100), 50)}}
			tc.mutate(&in)
			if _, err := NewRankMatchingDrivers().Execute(context.Background(), in); !errors.Is(err, ErrInvalidRankingInput) {
				t.Fatalf("got %v", err)
			}
		})
	}
	var nilUsecase *RankMatchingDrivers
	if _, err := nilUsecase.Execute(context.Background(), RankMatchingDriversInput{}); !errors.Is(err, ErrInvalidRankingInput) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewRankMatchingDrivers().Execute(ctx, RankMatchingDriversInput{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
