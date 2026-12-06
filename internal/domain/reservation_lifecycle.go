package domain

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrReservationNotOwner       = errors.New("reservation ownership does not match")
	ErrReservationNotFound       = errors.New("reservation state not found")
	ErrReservationStateChanged   = errors.New("reservation state changed during operation")
	ErrReservationNotDue         = errors.New("reservation has not expired")
	reservationOwnerTokenPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

type ReleaseReservationRequest struct {
	RideID        string
	DriverID      string
	ReservationID string
	MaxGPSAge     time.Duration
}

func (r ReleaseReservationRequest) Validate() error {
	for _, id := range []string{r.RideID, r.DriverID} {
		if !reservationUUIDPattern.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" {
			return ErrReservationInvalidInput
		}
	}
	if !reservationOwnerTokenPattern.MatchString(r.ReservationID) || r.MaxGPSAge < time.Millisecond {
		return ErrReservationInvalidInput
	}
	return nil
}

type ReservationReleaseResult struct {
	DriverID     string
	RideID       string
	Availability DriverAvailability
	Released     bool
}

type ReservationRecoveryStats struct {
	Checked  int
	Released int
	Orphaned int
	Skipped  int
}
