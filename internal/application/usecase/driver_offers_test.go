package usecase

import (
	"context"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"testing"
	"time"
)

const offerTestID = "0123456789abcdef0123456789abcdef"
const offerTestReservation = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type fakeRideOfferStore struct {
	stored                                *domain.StoredRideOffer
	pending                               domain.PendingAssignment
	items                                 []domain.PendingAssignment
	created, accepted, confirmed, retries int
	err, confirmErr                       error
}

func (f *fakeRideOfferStore) Create(_ context.Context, r domain.DriverReservation, p domain.GeoPoint) (domain.RideOffer, error) {
	f.created++
	return domain.RideOffer{OfferID: offerTestID, RideID: r.RideID, DriverID: r.DriverID, Pickup: p}, f.err
}
func (f *fakeRideOfferStore) Current(context.Context, string) (*domain.StoredRideOffer, error) {
	return f.stored, f.err
}
func (f *fakeRideOfferStore) Accept(context.Context, string, string, string) (domain.PendingAssignment, error) {
	f.accepted++
	return f.pending, f.err
}
func (f *fakeRideOfferStore) Confirm(context.Context, domain.PendingAssignment) error {
	f.confirmed++
	return f.confirmErr
}
func (f *fakeRideOfferStore) Pending(context.Context, int) ([]domain.PendingAssignment, error) {
	return f.items, f.err
}
func (f *fakeRideOfferStore) RetryLater(context.Context, string, time.Duration) error {
	f.retries++
	return nil
}
func (f *fakeRideOfferStore) AssignmentForDriver(context.Context, string) (*domain.PendingAssignment, error) {
	return &f.pending, f.err
}

type fakeOfferRides struct {
	calls int
	err   error
}

func (f *fakeOfferRides) AssignDriver(context.Context, string, string, string) error {
	f.calls++
	return f.err
}
func testOfferPending() domain.PendingAssignment {
	return domain.PendingAssignment{RideID: reserveTestRideID, DriverID: reserveTestDriverA, VehicleID: reserveTestVehicleA, OfferID: offerTestID, ReservationID: offerTestReservation, Status: "PENDING"}
}
func TestDriverOffersAccept(t *testing.T) {
	for _, tc := range []struct {
		name              string
		callback, confirm error
		status            string
		want              error
		calls             int
	}{{"confirmed", nil, nil, "PENDING", nil, 1}, {"callback failed", errors.New("unavailable"), nil, "PENDING", domain.ErrAssignmentPending, 1}, {"Redis finalization failed", nil, errors.New("lost write"), "PENDING", domain.ErrAssignmentPending, 1}, {"idempotent", nil, nil, "CONFIRMED", nil, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			p := testOfferPending()
			p.Status = tc.status
			store := &fakeRideOfferStore{pending: p, confirmErr: tc.confirm}
			rides := &fakeOfferRides{err: tc.callback}
			lifecycle := &fakeReservationLifecycleRepo{}
			u := NewDriverOffers(store, lifecycle, rides, 30*time.Second)
			err := u.Decide(context.Background(), p.DriverID, p.RideID, p.OfferID, true)
			if !errors.Is(err, tc.want) || rides.calls != tc.calls || lifecycle.releaseCalls != 0 {
				t.Fatalf("%v calls=%d released=%d", err, rides.calls, lifecycle.releaseCalls)
			}
			if tc.callback != nil && store.confirmed != 0 {
				t.Fatal("failed callback confirmed")
			}
			if tc.want != nil && store.retries != 1 {
				t.Fatal("callback not rescheduled")
			}
		})
	}
}
func TestDriverOffersPublishRejectAndRetry(t *testing.T) {
	p := testOfferPending()
	s := &fakeRideOfferStore{pending: p, stored: &domain.StoredRideOffer{Offer: domain.RideOffer{OfferID: p.OfferID, RideID: p.RideID, DriverID: p.DriverID}, ReservationID: p.ReservationID}}
	l := &fakeReservationLifecycleRepo{releaseResult: domain.ReservationReleaseResult{Released: true}}
	r := &fakeOfferRides{}
	u := NewDriverOffers(s, l, r, 30*time.Second)
	if _, err := u.Publish(context.Background(), domain.DriverReservation{RideID: p.RideID, DriverID: p.DriverID, VehicleID: p.VehicleID, ReservationID: p.ReservationID}, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}); err != nil || s.created != 1 {
		t.Fatal(err)
	}
	if err := u.Decide(context.Background(), p.DriverID, p.RideID, "ffffffffffffffffffffffffffffffff", false); !errors.Is(err, domain.ErrOfferUnavailable) || l.releaseCalls != 0 {
		t.Fatal(err)
	}
	if err := u.Decide(context.Background(), p.DriverID, p.RideID, p.OfferID, false); err != nil || l.lastRelease.ReservationID != p.ReservationID || l.lastRelease.DriverID != p.DriverID {
		t.Fatal(err)
	}
	s.items = []domain.PendingAssignment{p}
	if err := u.RetryConfirmations(context.Background(), 50); err != nil || s.confirmed != 1 || r.calls != 1 {
		t.Fatal(err)
	}
	s.err = errors.New("another pending record is corrupt")
	if err := u.RetryConfirmations(context.Background(), 50); err == nil || r.calls != 2 {
		t.Fatal("one bad pending record blocked valid callbacks")
	}
}
func TestDriverOffersValidationAndCancellation(t *testing.T) {
	p := testOfferPending()
	s := &fakeRideOfferStore{pending: p}
	r := &fakeOfferRides{}
	u := NewDriverOffers(s, &fakeReservationLifecycleRepo{}, r, time.Second)
	if err := u.Decide(context.Background(), "spoofed", p.RideID, p.OfferID, true); !errors.Is(err, domain.ErrOfferInvalid) || s.accepted != 0 {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := u.Decide(ctx, p.DriverID, p.RideID, p.OfferID, true); !errors.Is(err, context.Canceled) || s.accepted != 0 {
		t.Fatal(err)
	}
	s.pending.DriverID = reserveTestDriverB
	if err := u.Decide(context.Background(), p.DriverID, p.RideID, p.OfferID, true); !errors.Is(err, domain.ErrAssignmentInconsistent) || r.calls != 0 {
		t.Fatal("store identity mismatch trusted")
	}
}
