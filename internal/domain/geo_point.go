package domain

import (
	"fmt"
	"math"
)

type GeoPoint struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func (p GeoPoint) Validate() error {
	if math.IsNaN(p.Latitude) ||
		math.IsInf(p.Latitude, 0) ||
		p.Latitude < -90 ||
		p.Latitude > 90 {
		return fmt.Errorf("invalid latitude: %v", p.Latitude)
	}

	if math.IsNaN(p.Longitude) ||
		math.IsInf(p.Longitude, 0) ||
		p.Longitude < -180 ||
		p.Longitude > 180 {
		return fmt.Errorf("invalid longitude: %v", p.Longitude)
	}

	return nil
}
