package domain

import "time"

type DriverState struct {
	VehicleType  string
	DriverID     string
	Point        GeoPoint
	Cell         Cell
	Availability DriverAvailability
	UpdatedAt    time.Time
}
