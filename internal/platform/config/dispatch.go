package config

import (
	"fmt"
	"strconv"
	"time"
)

type DispatchConfig struct {
	Enabled                                      bool
	RideClientID, GoogleAPIKey                   string
	SearchWindow, RetryDelay, LeaseTTL           time.Duration
	MaxAttempts, CandidateLimit, SearchPoolLimit int
	RadiusMeters                                 float64
	SearchMaxRadius                              float64
	SearchMaxCells, SearchMaxCandidates          int
	SearchTimeout                                time.Duration
}

func loadDispatchConfig(offers OfferConfig) (DispatchConfig, error) {
	var c DispatchConfig
	var err error
	c.Enabled, err = strconv.ParseBool(getEnv("DISPATCH_ENABLED", "false"))
	if err != nil {
		return c, fmt.Errorf("invalid DISPATCH_ENABLED")
	}
	if !c.Enabled {
		return c, nil
	}
	if !offers.Enabled {
		return c, fmt.Errorf("DISPATCH_ENABLED requires DRIVER_OFFERS_ENABLED")
	}
	c.RideClientID = getEnv("KEYCLOAK_RIDE_SERVICE_CLIENT_ID", "hopon-ride-service")
	c.GoogleAPIKey = getEnv("GOOGLE_MAPS_API_KEY", "")
	if c.RideClientID == "" || c.GoogleAPIKey == "" {
		return c, fmt.Errorf("dispatch requires Ride Service client ID and GOOGLE_MAPS_API_KEY")
	}
	for _, v := range []struct {
		name, def string
		out       *time.Duration
		max       time.Duration
	}{{"DISPATCH_SEARCH_WINDOW", "60s", &c.SearchWindow, 10 * time.Minute}, {"DISPATCH_RETRY_DELAY", "2s", &c.RetryDelay, time.Minute}, {"DRIVER_RESERVATION_TTL", "20s", &c.LeaseTTL, 30 * time.Second}} {
		*v.out, err = durationEnv(v.name, v.def)
		if err != nil || *v.out < time.Millisecond || *v.out > v.max {
			return c, fmt.Errorf("invalid %s", v.name)
		}
	}
	for _, v := range []struct {
		name, def string
		out       *int
	}{{"DISPATCH_MAX_ATTEMPTS", "10", &c.MaxAttempts}, {"DISPATCH_CANDIDATE_LIMIT", "10", &c.CandidateLimit}, {"SEARCH_MAX_RESULTS", "50", &c.SearchPoolLimit}} {
		*v.out, err = strconv.Atoi(getEnv(v.name, v.def))
		if err != nil || *v.out < 1 || *v.out > 50 {
			return c, fmt.Errorf("invalid %s", v.name)
		}
	}
	if c.SearchPoolLimit < c.CandidateLimit {
		return c, fmt.Errorf("dispatch candidate limit exceeds search pool")
	}
	c.RadiusMeters, err = strconv.ParseFloat(getEnv("DISPATCH_RADIUS_METERS", "3000"), 64)
	if err != nil || !(c.RadiusMeters > 0 && c.RadiusMeters <= 10000) {
		return c, fmt.Errorf("invalid DISPATCH_RADIUS_METERS")
	}
	c.SearchMaxRadius, err = strconv.ParseFloat(getEnv("SEARCH_MAX_RADIUS_METERS", "5000"), 64)
	if err != nil || !(c.SearchMaxRadius > 0 && c.SearchMaxRadius <= 10000) || c.RadiusMeters > c.SearchMaxRadius {
		return c, fmt.Errorf("dispatch radius exceeds SEARCH_MAX_RADIUS_METERS")
	}
	for _, v := range []struct {
		name string
		out  *int
	}{{"SEARCH_MAX_CELLS", &c.SearchMaxCells}, {"SEARCH_MAX_CANDIDATES", &c.SearchMaxCandidates}} {
		*v.out, err = strconv.Atoi(getEnv(v.name, "2000"))
		if err != nil || *v.out < 1 {
			return c, fmt.Errorf("invalid %s", v.name)
		}
	}
	c.SearchTimeout, err = durationEnv("SEARCH_TIMEOUT", "2s")
	if err != nil || c.SearchTimeout <= 0 {
		return c, fmt.Errorf("invalid SEARCH_TIMEOUT")
	}
	return c, nil
}
