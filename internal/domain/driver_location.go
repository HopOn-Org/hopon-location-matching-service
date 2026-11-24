package domain

import "time"

type DriverLocation struct {
	DriverID  string
	Point     GeoPoint
	Cell      Cell
	UpdatedAt time.Time
}
