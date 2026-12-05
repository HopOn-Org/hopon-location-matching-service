package domain

import "time"

type DriverState struct {
	VehicleID        string
	MatchingEligible bool
	VehicleType      string
	DriverID         string
	Point            GeoPoint
	Cell             Cell
	Availability     DriverAvailability
	UpdatedAt        time.Time
}
