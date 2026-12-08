package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

type dispatchFinder interface {
	Execute(context.Context, FindMatchingDriversInput) (FindMatchingDriversResult, error)
}
type dispatchETA interface {
	Execute(context.Context, domain.GeoPoint, []domain.MatchingCandidate) ([]domain.MatchingCandidate, error)
}
type dispatchRanker interface {
	Execute(context.Context, RankMatchingDriversInput) (RankMatchingDriversResult, error)
}
type dispatchReserver interface {
	Execute(context.Context, ReserveDriverInput) (ReserveDriverResult, error)
}
type dispatchOffers interface {
	Publish(context.Context, domain.DriverReservation, domain.GeoPoint) (domain.RideOffer, error)
	Current(context.Context, string) (*domain.RideOffer, error)
}
type DispatchRides struct {
	Store                                        ports.DispatchStore
	Rides                                        ports.DispatchRideClient
	Finder                                       dispatchFinder
	ETA                                          dispatchETA
	Ranker                                       dispatchRanker
	Reserver                                     dispatchReserver
	Offers                                       dispatchOffers
	Reservations                                 ports.ReservationLifecycleRepository
	Confirmations                                ports.DispatchConfirmationReader
	SearchWindow, RetryDelay, MaxGPSAge          time.Duration
	MaxAttempts, CandidateLimit, SearchPoolLimit int
	RadiusMeters                                 float64
}

func NewDispatchRides(s ports.DispatchStore, r ports.DispatchRideClient, f dispatchFinder, e dispatchETA, k dispatchRanker, v dispatchReserver, o dispatchOffers, l ports.ReservationLifecycleRepository, c ports.DispatchConfirmationReader) *DispatchRides {
	return &DispatchRides{Store: s, Rides: r, Finder: f, ETA: e, Ranker: k, Reserver: v, Offers: o, Reservations: l, Confirmations: c, SearchWindow: time.Minute, RetryDelay: 2 * time.Second, MaxGPSAge: 30 * time.Second, MaxAttempts: 10, CandidateLimit: 10, SearchPoolLimit: 50, RadiusMeters: 3000}
}
func (u *DispatchRides) validate() error {
	if u == nil || u.Store == nil || u.Rides == nil || u.Finder == nil || u.ETA == nil || u.Ranker == nil || u.Reserver == nil || u.Offers == nil || u.Reservations == nil || u.Confirmations == nil || u.SearchWindow < time.Millisecond || u.SearchWindow > 10*time.Minute || u.RetryDelay < time.Millisecond || u.RetryDelay > time.Minute || u.MaxGPSAge < time.Millisecond || u.MaxAttempts < 1 || u.MaxAttempts > 50 || u.CandidateLimit < 1 || u.CandidateLimit > 50 || u.SearchPoolLimit < u.CandidateLimit || u.SearchPoolLimit > 50 || u.RadiusMeters <= 0 {
		return domain.ErrDispatchInvalid
	}
	return nil
}
func (u *DispatchRides) Request(ctx context.Context, r domain.MatchDispatchRequest) (bool, error) {
	if u == nil || u.Store == nil || u.SearchWindow < time.Millisecond {
		return false, domain.ErrDispatchInvalid
	}
	if err := r.Validate(); err != nil {
		return false, err
	}
	return u.Store.Enqueue(ctx, r, u.SearchWindow)
}
func (u *DispatchRides) Cancel(ctx context.Context, id string) error {
	if u == nil || u.Store == nil || !domain.ValidInternalUUID(id) {
		return domain.ErrDispatchInvalid
	}
	return u.Store.Cancel(ctx, id)
}
func (u *DispatchRides) retry(ctx context.Context, id string) error {
	return u.Store.ScheduleAfter(ctx, id, u.RetryDelay)
}
func (u *DispatchRides) release(ctx context.Context, id, driver, token string) error {
	_, err := u.Reservations.Release(ctx, domain.ReleaseReservationRequest{RideID: id, DriverID: driver, ReservationID: token, MaxGPSAge: u.MaxGPSAge})
	if errors.Is(err, domain.ErrReservationNotOwner) || errors.Is(err, domain.ErrReservationNotFound) {
		return nil
	}
	return err
}
func (u *DispatchRides) terminal(ctx context.Context, s domain.DispatchState, status string) error {
	p, err := u.Confirmations.Confirmation(ctx, s.Request.RideID)
	if err != nil {
		return err
	}
	if p != nil {
		if err := u.Confirmations.FinishRide(ctx, *p, status); err != nil {
			return err
		}
	} else {
		if s.DriverID != "" {
			if err := u.release(ctx, s.Request.RideID, s.DriverID, s.ReservationID); err != nil {
				return err
			}
		}
		if s.Reservation != nil && (s.Reservation.DriverID != s.DriverID || s.Reservation.ReservationID != s.ReservationID) {
			if err := u.release(ctx, s.Request.RideID, s.Reservation.DriverID, s.Reservation.ReservationID); err != nil {
				return err
			}
		}
	}
	next := domain.DispatchCancelled
	if status == "COMPLETED" {
		next = domain.DispatchCompleted
	}
	if status == "NO_DRIVER_FOUND" {
		next = domain.DispatchNoDriver
	}
	return u.Store.MarkFinished(ctx, s.Request.RideID, next)
}
func (u *DispatchRides) noDriver(ctx context.Context, id string) error {
	ok, err := u.Store.MarkNoDriverPending(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrDispatchInactive
	}
	if err := u.Rides.MarkNoDriver(ctx, id); err != nil {
		return err
	}
	return u.Store.MarkFinished(ctx, id, domain.DispatchNoDriver)
}
func (u *DispatchRides) publish(ctx context.Context, s domain.DispatchState, r domain.DriverReservation) error {
	ok, err := u.Store.AttachOffer(ctx, s.Request.RideID, r)
	if err != nil || !ok {
		if errors.Is(err, domain.ErrDispatchLocked) {
			return err
		}
		// This worker may have lost its lease. Release is independently token
		// protected; a newer driver's reservation can never be deleted here.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		releaseErr := u.release(releaseCtx, r.RideID, r.DriverID, r.ReservationID)
		if err != nil {
			return errors.Join(err, releaseErr)
		}
		if releaseErr != nil {
			return releaseErr
		}
		return u.retry(ctx, r.RideID)
	}
	_, err = u.Offers.Publish(ctx, r, s.Request.Pickup)
	return err
}
func (u *DispatchRides) search(ctx context.Context, s domain.DispatchState, now time.Time) error {
	id := s.Request.RideID
	if s.ConfirmationStatus == "PENDING" || s.ConfirmationStatus == "CONFIRMED" {
		return u.retry(ctx, id)
	}
	// Adopt an unrecorded reservation after a reserve-before-attach crash.
	if s.Reservation != nil && s.Reservation.ExpiresAt.After(now) {
		return u.publish(ctx, s, *s.Reservation)
	}
	if s.Attempts >= u.MaxAttempts || !now.Before(s.SearchDeadline) {
		return u.noDriver(ctx, id)
	}
	found, err := u.Finder.Execute(ctx, FindMatchingDriversInput{Pickup: s.Request.Pickup, VehicleType: s.Request.VehicleType, RadiusMeters: u.RadiusMeters, Limit: u.SearchPoolLimit})
	if err != nil {
		return err
	}
	candidates := make([]domain.MatchingCandidate, 0, u.CandidateLimit)
	for _, c := range found.Candidates {
		if !s.TriedDrivers[c.DriverID] {
			candidates = append(candidates, c)
			if len(candidates) == u.CandidateLimit {
				break
			}
		}
	}
	if len(candidates) == 0 {
		return u.retry(ctx, id)
	}
	enriched, err := u.ETA.Execute(ctx, s.Request.Pickup, candidates)
	if err != nil {
		return err
	}
	ranked, err := u.Ranker.Execute(ctx, RankMatchingDriversInput{Candidates: enriched, Limit: u.CandidateLimit})
	if errors.Is(err, ErrNoRoutableCandidates) {
		return u.retry(ctx, id)
	}
	if err != nil {
		return err
	}
	if len(ranked.Candidates) == 0 {
		return u.retry(ctx, id)
	}
	// Recheck authority after routing latency, before any reservation mutation.
	ride, err := u.Rides.GetRideState(ctx, id)
	if err != nil {
		return err
	}
	if ride.Status != "SEARCHING" {
		return u.retry(ctx, id)
	}
	now, err = u.Store.Now(ctx)
	if err != nil {
		return err
	}
	if !now.Before(s.SearchDeadline) {
		return u.noDriver(ctx, id)
	}
	reserved, err := u.Reserver.Execute(ctx, ReserveDriverInput{RideID: id, VehicleType: s.Request.VehicleType, Candidates: ranked.Candidates})
	if errors.Is(err, domain.ErrNoReservableDriver) || errors.Is(err, domain.ErrReservationRideLocked) {
		return u.retry(ctx, id)
	}
	if err != nil {
		return err
	}
	return u.publish(ctx, s, reserved.Reservation)
}

// Process performs one bounded, leased reconciliation pass. ASSIGNED remains
// monitored until authoritative cancellation/completion, including missed pushes.
func (u *DispatchRides) Process(ctx context.Context, id string) error {
	if err := u.validate(); err != nil {
		return err
	}
	if !domain.ValidInternalUUID(id) {
		return domain.ErrDispatchInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := u.Store.Get(ctx, id)
	if errors.Is(err, domain.ErrDispatchNotFound) {
		return u.Store.ScheduleAfter(ctx, id, 0)
	}
	if err != nil {
		return err
	}
	if s.Finished {
		return u.Store.ScheduleAfter(ctx, id, 0)
	}
	ride, err := u.Rides.GetRideState(ctx, id)
	if err != nil {
		return err
	}
	switch ride.Status {
	case "CANCELLED", "COMPLETED":
		if ride.Status == "CANCELLED" && s.Status != domain.DispatchCancelled {
			if err := u.Store.Cancel(ctx, id); err != nil {
				return err
			}
		}
		return u.terminal(ctx, s, ride.Status)
	case "NO_DRIVER_FOUND":
		return u.terminal(ctx, s, ride.Status)
	case "DRIVER_ASSIGNED", "DRIVER_ARRIVED", "IN_PROGRESS":
		return u.Store.MarkFinished(ctx, id, domain.DispatchAssigned)
	case "SEARCHING":
	default:
		return fmt.Errorf("unrecognized authoritative ride status %q", ride.Status)
	}
	if s.Status == domain.DispatchCancelled || s.Status == domain.DispatchAssigned {
		return u.retry(ctx, id)
	}
	if s.Status == domain.DispatchNoDriverPending {
		return u.noDriver(ctx, id)
	}
	now, err := u.Store.Now(ctx)
	if err != nil {
		return err
	}
	if s.Status == domain.DispatchSearching {
		return u.search(ctx, s, now)
	}
	if s.Status != domain.DispatchOffered {
		return domain.ErrDispatchInactive
	}
	if s.ConfirmationStatus == "PENDING" || s.ConfirmationStatus == "CONFIRMED" {
		return u.retry(ctx, id)
	}
	offer, err := u.Offers.Current(ctx, s.DriverID)
	if err != nil {
		return err
	}
	if offer != nil && offer.RideID == id && s.OfferExpiresAt.After(now) {
		return u.retry(ctx, id)
	}
	// An active lease with no offer can be a crash before/after Publish. Reuse it
	// only when the durable dispatch and reservation still identify the same owner.
	if s.Reservation != nil && s.Reservation.DriverID == s.DriverID && s.Reservation.ReservationID == s.ReservationID && s.Reservation.ExpiresAt.After(now) {
		if _, err := u.Offers.Publish(ctx, *s.Reservation, s.Request.Pickup); err == nil {
			return u.retry(ctx, id)
		} else if !errors.Is(err, domain.ErrOfferUnavailable) {
			return err
		}
	}
	if err := u.release(ctx, id, s.DriverID, s.ReservationID); err != nil {
		return err
	}
	ok, err := u.Store.ClearOffer(ctx, id, s.DriverID, s.ReservationID)
	if err != nil {
		return err
	}
	if !ok {
		return u.retry(ctx, id)
	}
	// Wake-up is durable; another pass rechecks authority before the next driver.
	return nil
}
