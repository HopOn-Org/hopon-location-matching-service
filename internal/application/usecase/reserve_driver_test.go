package usecase

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"hopon-location-matching-service/internal/domain"
)

const (
	reserveTestRideID   = "550e8400-e29b-41d4-a716-446655440000"
	reserveTestDriverA  = "11111111-1111-4111-8111-111111111111"
	reserveTestDriverB  = "22222222-2222-4222-8222-222222222222"
	reserveTestVehicleA = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	reserveTestVehicleB = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

type fakeDriverReservationRepository struct {
	calls     []domain.ReserveDriverRequest
	failures  map[string]error
	afterCall func()
}

func (f *fakeDriverReservationRepository) TryReserve(_ context.Context, r domain.ReserveDriverRequest) (domain.DriverReservation, error) {
	f.calls = append(f.calls, r)
	if f.afterCall != nil {
		f.afterCall()
	}
	if err := f.failures[r.DriverID]; err != nil {
		return domain.DriverReservation{}, err
	}
	return domain.DriverReservation{RideID: r.RideID, DriverID: r.DriverID, VehicleID: r.VehicleID, VehicleType: r.VehicleType, ReservationID: "token", ExpiresAt: time.Now().Add(r.LeaseTTL)}, nil
}
func reserveTestCandidates() []domain.MatchingCandidate {
	return []domain.MatchingCandidate{
		{DriverID: reserveTestDriverA, VehicleID: reserveTestVehicleA, VehicleType: "MINI", PickupETASeconds: rankI64(120), PickupRoadDistanceMeters: rankI64(800)},
		{DriverID: reserveTestDriverB, VehicleID: reserveTestVehicleB, VehicleType: "MINI", PickupETASeconds: rankI64(180), PickupRoadDistanceMeters: rankI64(1300)},
	}
}
func reserveTestInput() ReserveDriverInput {
	return ReserveDriverInput{RideID: reserveTestRideID, VehicleType: " mini ", Candidates: reserveTestCandidates()}
}
func reserveTestUsecase(r *fakeDriverReservationRepository) *ReserveDriver {
	return NewReserveDriver(r, 20*time.Second, 30*time.Second)
}

func TestReserveDriverRankedFallback(t *testing.T) {
	for _, rejection := range []error{domain.ErrReservationDriverLocked, domain.ErrReservationDriverUnavailable, domain.ErrReservationCandidateChanged, domain.ErrReservationStaleLocation, domain.ErrReservationNotIndexed} {
		t.Run(rejection.Error(), func(t *testing.T) {
			repo := &fakeDriverReservationRepository{failures: map[string]error{reserveTestDriverA: fmt.Errorf("wrapped: %w", rejection)}}
			got, err := reserveTestUsecase(repo).Execute(context.Background(), reserveTestInput())
			if err != nil || got.CandidatesAttempted != 2 || got.Reservation.DriverID != reserveTestDriverB {
				t.Fatalf("%+v %v", got, err)
			}
			if len(repo.calls) != 2 || repo.calls[0].DriverID != reserveTestDriverA || repo.calls[1].DriverID != reserveTestDriverB || repo.calls[1].VehicleID != reserveTestVehicleB || repo.calls[1].VehicleType != "MINI" || repo.calls[1].LeaseTTL != 20*time.Second || repo.calls[1].MaxGPSAge != 30*time.Second {
				t.Fatal("incorrect ranked requests")
			}
		})
	}
	repo := &fakeDriverReservationRepository{}
	got, err := reserveTestUsecase(repo).Execute(context.Background(), reserveTestInput())
	if err != nil || len(repo.calls) != 1 || got.CandidatesAttempted != 1 || got.Reservation.DriverID != reserveTestDriverA {
		t.Fatalf("did not stop at success: %+v %v", got, err)
	}
}

func TestReserveDriverTerminalFailures(t *testing.T) {
	for _, failure := range []error{domain.ErrReservationRideLocked, domain.ErrReservationInconsistent, errors.New("redis connection lost"), context.Canceled, context.DeadlineExceeded} {
		repo := &fakeDriverReservationRepository{failures: map[string]error{reserveTestDriverA: failure}}
		got, err := reserveTestUsecase(repo).Execute(context.Background(), reserveTestInput())
		if !errors.Is(err, failure) || got.CandidatesAttempted != 1 || len(repo.calls) != 1 {
			t.Fatalf("did not stop on %v: %+v %v", failure, got, err)
		}
	}
	repo := &fakeDriverReservationRepository{failures: map[string]error{reserveTestDriverA: domain.ErrReservationDriverLocked, reserveTestDriverB: domain.ErrReservationDriverUnavailable}}
	got, err := reserveTestUsecase(repo).Execute(context.Background(), reserveTestInput())
	if !errors.Is(err, domain.ErrNoReservableDriver) || got.CandidatesAttempted != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	in := reserveTestInput()
	in.Candidates = nil
	got, err = reserveTestUsecase(repo).Execute(context.Background(), in)
	if !errors.Is(err, domain.ErrNoReservableDriver) || got.CandidatesAttempted != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestReserveDriverValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ReserveDriverInput)
	}{
		{"ride", func(i *ReserveDriverInput) { i.RideID = "123" }},
		{"nil UUID", func(i *ReserveDriverInput) { i.RideID = "00000000-0000-0000-0000-000000000000" }},
		{"type", func(i *ReserveDriverInput) { i.VehicleType = "TUK" }},
		{"bad type", func(i *ReserveDriverInput) { i.VehicleType = "MINI;DROP" }},
		{"late invalid driver", func(i *ReserveDriverInput) { i.Candidates[1].DriverID = "123" }},
		{"vehicle", func(i *ReserveDriverInput) { i.Candidates[1].VehicleID = "456" }},
		{"duplicate", func(i *ReserveDriverInput) { i.Candidates[1] = i.Candidates[0] }},
		{"missing ETA", func(i *ReserveDriverInput) { i.Candidates[1].PickupETASeconds = nil }},
		{"missing road", func(i *ReserveDriverInput) { i.Candidates[1].PickupRoadDistanceMeters = nil }},
		{"negative ETA", func(i *ReserveDriverInput) { i.Candidates[1].PickupETASeconds = rankI64(-1) }},
		{"negative road", func(i *ReserveDriverInput) { i.Candidates[1].PickupRoadDistanceMeters = rankI64(-1) }},
		{"limit", func(i *ReserveDriverInput) { i.Candidates = make([]domain.MatchingCandidate, 51) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDriverReservationRepository{}
			in := reserveTestInput()
			tc.mutate(&in)
			if _, err := reserveTestUsecase(repo).Execute(context.Background(), in); !errors.Is(err, domain.ErrReservationInvalidInput) || len(repo.calls) != 0 {
				t.Fatalf("invalid input caused writes: %v", err)
			}
		})
	}
	for _, config := range []struct{ lease, age time.Duration }{{0, time.Second}, {time.Microsecond, time.Second}, {31 * time.Second, time.Second}, {time.Second, 0}, {time.Second, time.Microsecond}} {
		repo := &fakeDriverReservationRepository{}
		if _, err := NewReserveDriver(repo, config.lease, config.age).Execute(context.Background(), reserveTestInput()); !errors.Is(err, domain.ErrReservationInvalidInput) || len(repo.calls) != 0 {
			t.Fatal(err)
		}
	}
	for _, u := range []*ReserveDriver{nil, NewReserveDriver(nil, time.Second, time.Second)} {
		if _, err := u.Execute(context.Background(), reserveTestInput()); !errors.Is(err, domain.ErrReservationInvalidInput) {
			t.Fatal(err)
		}
	}
}

func TestReserveDriverCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	repo := &fakeDriverReservationRepository{}
	if _, err := reserveTestUsecase(repo).Execute(ctx, reserveTestInput()); !errors.Is(err, context.Canceled) || len(repo.calls) != 0 {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	repo = &fakeDriverReservationRepository{failures: map[string]error{reserveTestDriverA: domain.ErrReservationDriverLocked}, afterCall: cancel}
	got, err := reserveTestUsecase(repo).Execute(ctx, reserveTestInput())
	if !errors.Is(err, context.Canceled) || got.CandidatesAttempted != 1 || len(repo.calls) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}
