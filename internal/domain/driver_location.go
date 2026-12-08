package domain

import "time"

type DriverLocation struct {
	OnlineSessionID string
	Vehicle         Vehicle
	DriverID        string
	Point           GeoPoint
	Cell            Cell
	RecordedAt      time.Time // GPS event timestamp
	UpdatedAt       time.Time // Backend processing timestamp
}
