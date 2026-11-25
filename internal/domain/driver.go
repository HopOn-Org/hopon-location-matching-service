package domain

import "time"

type DriverState struct {
	DriverID     string
	Point        GeoPoint
	Cell         Cell
	Availability DriverAvailability
	UpdatedAt    time.Time
}
