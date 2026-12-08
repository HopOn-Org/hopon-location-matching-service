package usecase

import (
	"context"
	"errors"
	"fmt"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"time"
)

type DriverOffers struct {
	Offers       ports.RideOfferStore
	Reservations ports.ReservationLifecycleRepository
	Rides        ports.RideAssignmentClient
	MaxGPSAge    time.Duration
}

func NewDriverOffers(o ports.RideOfferStore, r ports.ReservationLifecycleRepository, c ports.RideAssignmentClient, age time.Duration) *DriverOffers {
	return &DriverOffers{Offers: o, Reservations: r, Rides: c, MaxGPSAge: age}
}

func (u *DriverOffers) Publish(ctx context.Context, r domain.DriverReservation, p domain.GeoPoint) (domain.RideOffer, error) {
	if u == nil || u.Offers == nil || !domain.ValidInternalUUID(r.RideID) || !domain.ValidInternalUUID(r.DriverID) || !domain.ValidInternalUUID(r.VehicleID) || !domain.ValidOfferToken(r.ReservationID) || p.Validate() != nil {
		return domain.RideOffer{}, domain.ErrOfferInvalid
	}
	if err := ctx.Err(); err != nil {
		return domain.RideOffer{}, err
	}
	return u.Offers.Create(ctx, r, p)
}

func (u *DriverOffers) Current(ctx context.Context, id string) (*domain.RideOffer, error) {
	if u == nil || u.Offers == nil || !domain.ValidInternalUUID(id) {
		return nil, domain.ErrOfferInvalid
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s, err := u.Offers.Current(ctx, id)
	if err != nil || s == nil {
		return nil, err
	}

	if s.Offer.DriverID != id {
		return nil, domain.ErrOfferNotOwner
	}

	o := s.Offer
	return &o, nil
}

func (u *DriverOffers) Assignment(ctx context.Context, id string) (*domain.PendingAssignment, error) {
	if u == nil || u.Offers == nil || !domain.ValidInternalUUID(id) {
		return nil, domain.ErrOfferInvalid
	}
	p, err := u.Offers.AssignmentForDriver(ctx, id)
	if err != nil || p == nil {
		return nil, err
	}
	if p.DriverID != id || p.Validate() != nil {
		return nil, domain.ErrAssignmentInconsistent
	}
	return p, nil
}

func (u *DriverOffers) Decide(ctx context.Context, driver, ride, offer string, accept bool) error {
	if u == nil || u.Offers == nil || u.Reservations == nil || u.Rides == nil || u.MaxGPSAge < time.Millisecond || !domain.ValidInternalUUID(driver) || !domain.ValidInternalUUID(ride) || !domain.ValidOfferToken(offer) {
		return domain.ErrOfferInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if accept {
		p, err := u.Offers.Accept(ctx, driver, ride, offer)
		if err != nil {
			return err
		}
		if p.Validate() != nil || p.DriverID != driver || p.RideID != ride || p.OfferID != offer {
			return domain.ErrAssignmentInconsistent
		}
		if err := u.confirmOne(ctx, p); err != nil {
			retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			_ = u.Offers.RetryLater(retryCtx, ride, 5*time.Second)
			return fmt.Errorf("%w: %v", domain.ErrAssignmentPending, err)
		}
		return nil
	}
	s, err := u.Offers.Current(ctx, driver)
	if err != nil {
		return err
	}
	if s == nil || s.Offer.DriverID != driver || s.Offer.RideID != ride || s.Offer.OfferID != offer {
		return domain.ErrOfferUnavailable
	}
	_, err = u.Reservations.Release(ctx, domain.ReleaseReservationRequest{RideID: ride, DriverID: driver, ReservationID: s.ReservationID, MaxGPSAge: u.MaxGPSAge})
	if errors.Is(err, domain.ErrReservationNotOwner) || errors.Is(err, domain.ErrReservationNotFound) {
		return domain.ErrOfferUnavailable
	}
	return err
}

func (u *DriverOffers) confirmOne(ctx context.Context, p domain.PendingAssignment) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.Status == "ABORTED" || p.Status == "COMPLETED" {
		return domain.ErrOfferUnavailable
	}
	if p.Status == "CONFIRMED" {
		return nil
	}
	if err := u.Rides.AssignDriver(ctx, p.RideID, p.DriverID, p.VehicleID); err != nil {
		return err
	}
	return u.Offers.Confirm(ctx, p)
}

func (u *DriverOffers) RetryConfirmations(ctx context.Context, limit int) error {
	if u == nil || u.Offers == nil || u.Rides == nil || limit < 1 || limit > 100 {
		return domain.ErrOfferInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	items, err := u.Offers.Pending(ctx, limit)
	var failures []error
	if err != nil {
		failures = append(failures, err)
	}
	for _, p := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := u.confirmOne(ctx, p); err != nil {
			failures = append(failures, fmt.Errorf("ride %s: %w", p.RideID, err))
			if e := u.Offers.RetryLater(ctx, p.RideID, 5*time.Second); e != nil {
				failures = append(failures, e)
			}
		}
	}
	return errors.Join(failures...)
}
