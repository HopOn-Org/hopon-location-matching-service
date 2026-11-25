package domain

import "time"

type DriverLocation struct {
	DriverID   string
	Point      GeoPoint
	Cell       Cell
	RecordedAt time.Time // GPS event timestamp
	UpdatedAt  time.Time // Backend processing timestamp
}
