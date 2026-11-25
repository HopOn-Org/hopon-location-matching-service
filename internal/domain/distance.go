package domain

import "math"

const earthRadiusMeters = 6371008.8

func DistanceMeters(a, b GeoPoint) float64 {
	lat1 := a.Latitude * math.Pi / 180
	lat2 := b.Latitude * math.Pi / 180

	dLat := (b.Latitude - a.Latitude) * math.Pi / 180
	dLng := (b.Longitude - a.Longitude) * math.Pi / 180

	sinLat := math.Sin(dLat / 2)
	sinLng := math.Sin(dLng / 2)

	h := sinLat*sinLat +
		math.Cos(lat1)*math.Cos(lat2)*sinLng*sinLng

	h = math.Max(0, math.Min(1, h))

	return 2 * earthRadiusMeters * math.Asin(math.Sqrt(h))
}
