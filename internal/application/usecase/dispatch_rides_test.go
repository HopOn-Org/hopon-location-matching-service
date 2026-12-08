package usecase

import (
	"context"
	"errors"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"testing"
	"time"
)

type dispatchTestStore struct {
	ports.DispatchStore
	state     domain.DispatchState
	scheduled int
	attachErr error
}

func (s *dispatchTestStore) Get(context.Context, string) (domain.DispatchState, error) {
	return s.state, nil
}
func (s *dispatchTestStore) Now(context.Context) (time.Time, error) { return time.Now(), nil }
func (s *dispatchTestStore) ScheduleAfter(context.Context, string, time.Duration) error {
	s.scheduled++
	return nil
}
func (s *dispatchTestStore) Cancel(context.Context, string) error {
	s.state.Status = domain.DispatchCancelled
	return nil
}
func (s *dispatchTestStore) MarkFinished(_ context.Context, _ string, status domain.DispatchStatus) error {
	s.state.Status = status
	return nil
}
func (s *dispatchTestStore) MarkNoDriverPending(context.Context, string) (bool, error) {
	s.state.Status = domain.DispatchNoDriverPending
	return true, nil
}
func (s *dispatchTestStore) AttachOffer(_ context.Context, _ string, r domain.DriverReservation) (bool, error) {
	if s.attachErr != nil {
		return false, s.attachErr
	}
	s.state.Status = domain.DispatchOffered
	s.state.DriverID = r.DriverID
	s.state.ReservationID = r.ReservationID
	s.state.OfferExpiresAt = r.ExpiresAt
	s.state.Attempts++
	s.state.TriedDrivers[r.DriverID] = true
	return true, nil
}
func (s *dispatchTestStore) ClearOffer(context.Context, string, string, string) (bool, error) {
	s.state.Status = domain.DispatchSearching
	s.state.Reservation = nil
	return true, nil
}

type dispatchTestRides struct {
	status    string
	callbacks int
	err       error
}

func (r *dispatchTestRides) GetRideState(context.Context, string) (ports.DispatchRideState, error) {
	return ports.DispatchRideState{Status: r.status}, nil
}
func (r *dispatchTestRides) MarkNoDriver(context.Context, string) error { r.callbacks++; return r.err }

type dispatchTestFinder struct {
	input FindMatchingDriversInput
	calls int
}

func (f *dispatchTestFinder) Execute(_ context.Context, in FindMatchingDriversInput) (FindMatchingDriversResult, error) {
	f.input = in
	f.calls++
	return FindMatchingDriversResult{Candidates: []domain.MatchingCandidate{{DriverID: reserveTestDriverA, VehicleID: reserveTestVehicleA, VehicleType: "MINI", Point: domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}}}}, nil
}

type dispatchTestETA struct{}

func (dispatchTestETA) Execute(_ context.Context, _ domain.GeoPoint, c []domain.MatchingCandidate) ([]domain.MatchingCandidate, error) {
	for i := range c {
		n := int64(120)
		c[i].PickupETASeconds = &n
		c[i].PickupRoadDistanceMeters = &n
	}
	return c, nil
}

type dispatchTestReserver struct{ calls int }

func (r *dispatchTestReserver) Execute(_ context.Context, in ReserveDriverInput) (ReserveDriverResult, error) {
	r.calls++
	return ReserveDriverResult{Reservation: domain.DriverReservation{RideID: in.RideID, DriverID: in.Candidates[0].DriverID, VehicleID: in.Candidates[0].VehicleID, VehicleType: "MINI", ReservationID: offerTestReservation, ExpiresAt: time.Now().Add(20 * time.Second)}}, nil
}

type dispatchTestOffers struct {
	current   *domain.RideOffer
	published int
	err       error
}

func (o *dispatchTestOffers) Publish(_ context.Context, r domain.DriverReservation, p domain.GeoPoint) (domain.RideOffer, error) {
	o.published++
	if o.err != nil {
		return domain.RideOffer{}, o.err
	}
	o.current = &domain.RideOffer{RideID: r.RideID, DriverID: r.DriverID, ExpiresAt: r.ExpiresAt, Pickup: p}
	return *o.current, nil
}
func (o *dispatchTestOffers) Current(context.Context, string) (*domain.RideOffer, error) {
	return o.current, nil
}

type dispatchTestConfirmations struct {
	pending  *domain.PendingAssignment
	finished int
}

func (c *dispatchTestConfirmations) Confirmation(context.Context, string) (*domain.PendingAssignment, error) {
	return c.pending, nil
}
func (c *dispatchTestConfirmations) FinishRide(context.Context, domain.PendingAssignment, string) error {
	c.finished++
	return nil
}
func setupDispatchTest() (*DispatchRides, *dispatchTestStore, *dispatchTestRides, *dispatchTestOffers, *fakeReservationLifecycleRepo, *dispatchTestFinder, *dispatchTestReserver) {
	s := &dispatchTestStore{state: domain.DispatchState{Request: domain.MatchDispatchRequest{RideID: reserveTestRideID, Pickup: domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}, VehicleType: "MINI"}, Status: domain.DispatchSearching, SearchDeadline: time.Now().Add(time.Minute), TriedDrivers: map[string]bool{}}}
	r := &dispatchTestRides{status: "SEARCHING"}
	o := &dispatchTestOffers{}
	l := &fakeReservationLifecycleRepo{}
	f := &dispatchTestFinder{}
	v := &dispatchTestReserver{}
	return NewDispatchRides(s, r, f, dispatchTestETA{}, NewRankMatchingDrivers(), v, o, l, &dispatchTestConfirmations{}), s, r, o, l, f, v
}
func TestDispatchOffersThenSkipsRejectedDriver(t *testing.T) {
	u, s, _, o, l, f, v := setupDispatchTest()
	ctx := context.Background()
	if e := u.Process(ctx, reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if s.state.Status != domain.DispatchOffered || o.published != 1 || f.input.Limit != 50 || f.input.RadiusMeters <= 0 {
		t.Fatal("matching pipeline not invoked")
	}
	if e := u.Process(ctx, reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if v.calls != 1 {
		t.Fatal("duplicate reservation")
	}
	o.current = nil
	if e := u.Process(ctx, reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if l.releaseCalls != 1 {
		t.Fatal("offer not released")
	}
	if e := u.Process(ctx, reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if v.calls != 1 || s.scheduled == 0 {
		t.Fatal("rejected driver was retried")
	}
}
func TestDispatchNoDriverRetryAndCancellation(t *testing.T) {
	u, s, r, _, _, _, _ := setupDispatchTest()
	s.state.SearchDeadline = time.Now().Add(-time.Second)
	r.err = errors.New("lost response")
	if e := u.Process(context.Background(), reserveTestRideID); e == nil || s.state.Status != domain.DispatchNoDriverPending {
		t.Fatal("lost no-driver callback")
	}
	r.err = nil
	if e := u.Process(context.Background(), reserveTestRideID); e != nil || r.callbacks != 2 || s.state.Status != domain.DispatchNoDriver {
		t.Fatal(e)
	}
	u, s, r, o, l, _, _ := setupDispatchTest()
	if e := u.Process(context.Background(), reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	r.status = "CANCELLED"
	if e := u.Process(context.Background(), reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if s.state.Status != domain.DispatchCancelled || l.releaseCalls != 1 || o.published != 1 || r.callbacks != 0 {
		t.Fatal("cancellation not reconciled")
	}
}
func TestDispatchRecoversCrashWindowsAndFencesExpiredWorker(t *testing.T) {
	for _, offered := range []bool{false, true} {
		u, s, _, o, _, _, v := setupDispatchTest()
		s.state.Reservation = &domain.DriverReservation{RideID: reserveTestRideID, DriverID: reserveTestDriverA, VehicleID: reserveTestVehicleA, VehicleType: "MINI", ReservationID: offerTestReservation, ExpiresAt: time.Now().Add(time.Second)}
		if offered {
			s.state.Status = domain.DispatchOffered
			s.state.DriverID = reserveTestDriverA
			s.state.ReservationID = offerTestReservation
		}
		if e := u.Process(context.Background(), reserveTestRideID); e != nil {
			t.Fatal(e)
		}
		if o.published != 1 || v.calls != 0 {
			t.Fatal("crashed attempt was not reused")
		}
	}
	u, s, _, _, l, _, _ := setupDispatchTest()
	s.attachErr = domain.ErrDispatchLocked
	if e := u.Process(context.Background(), reserveTestRideID); !errors.Is(e, domain.ErrDispatchLocked) {
		t.Fatal(e)
	}
	if l.releaseCalls != 0 {
		t.Fatal("expired worker released an adopted reservation")
	}
}
func TestDispatchPendingAcceptanceAndTerminalCleanup(t *testing.T) {
	u, s, r, o, _, _, v := setupDispatchTest()
	s.state.Status = domain.DispatchOffered
	s.state.ConfirmationStatus = "PENDING"
	if e := u.Process(context.Background(), reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if v.calls != 0 || o.published != 0 {
		t.Fatal("pending assignment rematched")
	}
	c := &dispatchTestConfirmations{pending: &domain.PendingAssignment{}}
	u.Confirmations = c
	r.status = "COMPLETED"
	if e := u.Process(context.Background(), reserveTestRideID); e != nil {
		t.Fatal(e)
	}
	if c.finished != 1 || s.state.Status != domain.DispatchCompleted {
		t.Fatal("terminal driver lock not cleaned")
	}
}
