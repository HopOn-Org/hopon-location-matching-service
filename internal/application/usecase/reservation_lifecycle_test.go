package usecase

import (
	"context"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"testing"
	"time"
)

const lifecycleTestToken = "0123456789abcdef0123456789abcdef"

type fakeReservationLifecycleRepo struct {
	releaseCalls, recoverCalls int
	lastRelease                domain.ReleaseReservationRequest
	lastLimit                  int
	lastGPSAge                 int64
	releaseResult              domain.ReservationReleaseResult
	recoveryResult             domain.ReservationRecoveryStats
	err                        error
}

func (f *fakeReservationLifecycleRepo) Release(_ context.Context, r domain.ReleaseReservationRequest) (domain.ReservationReleaseResult, error) {
	f.releaseCalls++
	f.lastRelease = r
	return f.releaseResult, f.err
}
func (f *fakeReservationLifecycleRepo) RecoverExpired(_ context.Context, limit int, age int64) (domain.ReservationRecoveryStats, error) {
	f.recoverCalls++
	f.lastLimit = limit
	f.lastGPSAge = age
	return f.recoveryResult, f.err
}
func lifecycleTestInput() ReleaseDriverReservationInput {
	return ReleaseDriverReservationInput{RideID: reserveTestRideID, DriverID: reserveTestDriverA, ReservationID: lifecycleTestToken}
}

func TestReleaseDriverReservation(t *testing.T) {
	f := &fakeReservationLifecycleRepo{releaseResult: domain.ReservationReleaseResult{Released: true, Availability: domain.DriverAvailable}}
	u := NewReleaseDriverReservation(f, 30*time.Second)
	got, err := u.Execute(context.Background(), lifecycleTestInput())
	if err != nil || !got.Released || f.releaseCalls != 1 || f.lastRelease.MaxGPSAge != 30*time.Second || f.lastRelease.ReservationID != lifecycleTestToken || f.lastRelease.RideID != reserveTestRideID || f.lastRelease.DriverID != reserveTestDriverA {
		t.Fatalf("%+v %v", got, err)
	}
	f.err = domain.ErrReservationNotOwner
	if _, err := u.Execute(context.Background(), lifecycleTestInput()); !errors.Is(err, f.err) {
		t.Fatal(err)
	}
}

func TestReservationLifecycleValidation(t *testing.T) {
	for _, mutate := range []func(*ReleaseDriverReservationInput){
		func(i *ReleaseDriverReservationInput) { i.RideID = "123" },
		func(i *ReleaseDriverReservationInput) { i.DriverID = "123" },
		func(i *ReleaseDriverReservationInput) { i.DriverID = "00000000-0000-0000-0000-000000000000" },
		func(i *ReleaseDriverReservationInput) { i.ReservationID = "bad-token" },
	} {
		f := &fakeReservationLifecycleRepo{}
		in := lifecycleTestInput()
		mutate(&in)
		if _, err := NewReleaseDriverReservation(f, time.Second).Execute(context.Background(), in); !errors.Is(err, domain.ErrReservationInvalidInput) || f.releaseCalls != 0 {
			t.Fatal(err)
		}
	}
	for _, age := range []time.Duration{0, -time.Second, time.Microsecond} {
		f := &fakeReservationLifecycleRepo{}
		if _, err := NewReleaseDriverReservation(f, age).Execute(context.Background(), lifecycleTestInput()); !errors.Is(err, domain.ErrReservationInvalidInput) || f.releaseCalls != 0 {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		batch int
		age   time.Duration
	}{{0, time.Second}, {501, time.Second}, {100, 0}, {100, time.Microsecond}} {
		f := &fakeReservationLifecycleRepo{}
		if _, err := NewRecoverExpiredReservations(f, c.batch, c.age).Execute(context.Background()); !errors.Is(err, domain.ErrReservationInvalidInput) || f.recoverCalls != 0 {
			t.Fatal(err)
		}
	}
	var release *ReleaseDriverReservation
	var recovery *RecoverExpiredReservations
	if _, err := release.Execute(context.Background(), lifecycleTestInput()); !errors.Is(err, domain.ErrReservationInvalidInput) {
		t.Fatal(err)
	}
	if _, err := recovery.Execute(context.Background()); !errors.Is(err, domain.ErrReservationInvalidInput) {
		t.Fatal(err)
	}
	if _, err := NewReleaseDriverReservation(nil, time.Second).Execute(context.Background(), lifecycleTestInput()); !errors.Is(err, domain.ErrReservationInvalidInput) {
		t.Fatal(err)
	}
	if _, err := NewRecoverExpiredReservations(nil, 100, time.Second).Execute(context.Background()); !errors.Is(err, domain.ErrReservationInvalidInput) {
		t.Fatal(err)
	}
}

func TestRecoverExpiredReservations(t *testing.T) {
	f := &fakeReservationLifecycleRepo{recoveryResult: domain.ReservationRecoveryStats{Checked: 3, Released: 2, Orphaned: 1}}
	got, err := NewRecoverExpiredReservations(f, 100, 30*time.Second).Execute(context.Background())
	if err != nil || got != f.recoveryResult || f.lastLimit != 100 || f.lastGPSAge != 30000 {
		t.Fatalf("%+v %v", got, err)
	}
	f.err = errors.New("redis unavailable")
	got, err = NewRecoverExpiredReservations(f, 100, 30*time.Second).Execute(context.Background())
	if !errors.Is(err, f.err) || got != f.recoveryResult {
		t.Fatal("lost partial stats or error")
	}
}

func TestReservationLifecycleCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &fakeReservationLifecycleRepo{}
	if _, err := NewReleaseDriverReservation(f, time.Second).Execute(ctx, lifecycleTestInput()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := NewRecoverExpiredReservations(f, 100, time.Second).Execute(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if f.releaseCalls != 0 || f.recoverCalls != 0 {
		t.Fatal("called repository after cancellation")
	}
}
