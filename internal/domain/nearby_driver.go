package domain

import "time"

type NearbyDriver struct {
	DriverID       string
	Point          GeoPoint
	Cell           Cell
	DistanceMeters float64
	LastSeenAt     time.Time
}
