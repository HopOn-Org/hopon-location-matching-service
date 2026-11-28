package websocket

import "hopon-location-matching-service/internal/domain"

type subscription struct {
	Type      string   `json:"type"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Radius    float64  `json:"radius_meters"`
}

func (s subscription) point() domain.GeoPoint {
	return domain.GeoPoint{Latitude: *s.Latitude, Longitude: *s.Longitude}
}
