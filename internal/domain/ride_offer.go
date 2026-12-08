package domain

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrOfferInvalid           = errors.New("invalid ride offer")
	ErrOfferUnavailable       = errors.New("ride offer unavailable or expired")
	ErrOfferNotOwner          = errors.New("ride offer does not belong to driver")
	ErrAssignmentPending      = errors.New("driver accepted; assignment confirmation pending")
	ErrAssignmentInconsistent = errors.New("assignment confirmation state inconsistent")
	offerTokenPattern         = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

func ValidInternalUUID(id string) bool {
	return reservationUUIDPattern.MatchString(id) && id != "00000000-0000-0000-0000-000000000000"
}
func ValidOfferToken(id string) bool { return offerTokenPattern.MatchString(id) }

type RideOffer struct {
	OfferID   string    `json:"offer_id"`
	RideID    string    `json:"ride_id"`
	DriverID  string    `json:"-"`
	VehicleID string    `json:"-"`
	Pickup    GeoPoint  `json:"pickup"`
	ExpiresAt time.Time `json:"expires_at"`
}
type StoredRideOffer struct {
	Offer         RideOffer
	ReservationID string `json:"-"`
}
type PendingAssignment struct {
	RideID        string `json:"ride_id"`
	DriverID      string `json:"-"`
	VehicleID     string `json:"-"`
	OfferID       string `json:"offer_id"`
	ReservationID string `json:"-"`
	Status        string `json:"status"`
}

func (p PendingAssignment) Validate() error {
	if !ValidInternalUUID(p.RideID) || !ValidInternalUUID(p.DriverID) || !ValidInternalUUID(p.VehicleID) || !ValidOfferToken(p.OfferID) || !ValidOfferToken(p.ReservationID) || (p.Status != "PENDING" && p.Status != "CONFIRMED" && p.Status != "ABORTED" && p.Status != "COMPLETED") {
		return ErrAssignmentInconsistent
	}
	return nil
}
