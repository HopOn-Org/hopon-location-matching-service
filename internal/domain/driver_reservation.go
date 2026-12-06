package domain

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrReservationInvalidInput      = errors.New("invalid reservation input")
	ErrReservationDriverUnavailable = errors.New("driver is not available")
	ErrReservationDriverLocked      = errors.New("driver is reserved for another ride")
	ErrReservationRideLocked        = errors.New("ride already has another reserved driver")
	ErrReservationCandidateChanged  = errors.New("driver cell or verified vehicle changed")
	ErrReservationStaleLocation     = errors.New("driver location is stale")
	ErrReservationNotIndexed        = errors.New("driver is missing from available H3 index")
	ErrReservationInconsistent      = errors.New("inconsistent reservation state")
	ErrNoReservableDriver           = errors.New("no driver could be reserved")
	reservationUUIDPattern          = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

type ReserveDriverRequest struct {
	RideID      string
	DriverID    string
	VehicleID   string
	VehicleType string
	LeaseTTL    time.Duration
	MaxGPSAge   time.Duration
}

func (r ReserveDriverRequest) Validate() error {
	for _, id := range []string{r.RideID, r.DriverID, r.VehicleID} {
		if !reservationUUIDPattern.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" {
			return ErrReservationInvalidInput
		}
	}
	if !vehicleTypePattern.MatchString(r.VehicleType) || r.LeaseTTL < time.Millisecond || r.LeaseTTL > 30*time.Second || r.MaxGPSAge < time.Millisecond {
		return ErrReservationInvalidInput
	}
	return nil
}

type DriverReservation struct {
	RideID        string
	DriverID      string
	VehicleID     string
	VehicleType   string
	ReservationID string
	ExpiresAt     time.Time
	Reused        bool
}
