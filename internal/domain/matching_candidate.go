package domain

import "time"

type MatchingCandidate struct {
	DriverID       string
	VehicleID      string
	VehicleType    string
	Point          GeoPoint
	DistanceMeters float64
	LastSeenAt     time.Time

	PickupETASeconds         *int64
	PickupRoadDistanceMeters *int64
}
