package domain

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrDispatchInvalid  = errors.New("invalid dispatch request")
	ErrDispatchNotFound = errors.New("dispatch not found")
	ErrDispatchConflict = errors.New("dispatch exists with different data")
	ErrDispatchInactive = errors.New("dispatch is no longer searching")
	ErrDispatchLocked   = errors.New("dispatch processing lease lost")
)

type DispatchStatus string

const (
	DispatchSearching       DispatchStatus = "SEARCHING"
	DispatchOffered         DispatchStatus = "OFFERED"
	DispatchNoDriverPending DispatchStatus = "NO_DRIVER_PENDING"
	DispatchNoDriver        DispatchStatus = "NO_DRIVER_FOUND"
	DispatchAssigned        DispatchStatus = "ASSIGNED"
	DispatchCancelled       DispatchStatus = "CANCELLED"
	DispatchCompleted       DispatchStatus = "COMPLETED"
)

type MatchDispatchRequest struct {
	RideID      string   `json:"ride_id"`
	Pickup      GeoPoint `json:"pickup"`
	VehicleType string   `json:"vehicle_type"`
}

func (r *MatchDispatchRequest) Validate() error {
	r.VehicleType = strings.ToUpper(strings.TrimSpace(r.VehicleType))
	if !ValidInternalUUID(r.RideID) || r.Pickup.Validate() != nil || (Vehicle{VehicleID: "validation", VehicleType: r.VehicleType}).Validate() != nil {
		return ErrDispatchInvalid
	}
	return nil
}

type DispatchState struct {
	Request                 MatchDispatchRequest
	Status                  DispatchStatus
	SearchDeadline          time.Time
	Attempts                int
	TriedDrivers            map[string]bool
	DriverID, ReservationID string
	OfferExpiresAt          time.Time
	ConfirmationStatus      string
	Finished                bool

	Reservation *DriverReservation
}
