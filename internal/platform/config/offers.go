package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type OfferConfig struct {
	Enabled                                                                                                  bool
	RideServiceURL, TokenURL, ClientID, ClientSecret, Issuer, JWKSURL, Audience, DriverClientID, IdentityURL string
	AllowedOrigins                                                                                           map[string]bool
	RetryInterval, MaxGPSAge                                                                                 time.Duration
}

func loadOfferConfig() (OfferConfig, error) {
	var c OfferConfig
	enabled, err := strconv.ParseBool(getEnv("DRIVER_OFFERS_ENABLED", "false"))
	if err != nil {
		return c, fmt.Errorf("invalid DRIVER_OFFERS_ENABLED")
	}
	c.Enabled = enabled
	if !enabled {
		return c, nil
	}
	c.RideServiceURL = getEnv("RIDE_SERVICE_URL", "")
	c.IdentityURL = getEnv("IDENTITY_SERVICE_URL", "")
	c.Issuer = getEnv("KEYCLOAK_ISSUER", "")
	c.TokenURL = getEnv("KEYCLOAK_TOKEN_URL", strings.TrimRight(c.Issuer, "/")+"/protocol/openid-connect/token")
	c.JWKSURL = getEnv("KEYCLOAK_JWKS_URL", strings.TrimRight(c.Issuer, "/")+"/protocol/openid-connect/certs")
	c.Audience = getEnv("KEYCLOAK_LOCATION_AUDIENCE", getEnv("KEYCLOAK_AUDIENCE", "hopon-location-matching-service"))
	c.DriverClientID = getEnv("KEYCLOAK_DRIVER_CLIENT_ID", "hopon-driver-app")
	c.ClientID = getEnv("MATCHING_SERVICE_CLIENT_ID", "hopon-location-matching-service")
	c.ClientSecret = getEnv("MATCHING_SERVICE_CLIENT_SECRET", "")
	for name, raw := range map[string]string{"RIDE_SERVICE_URL": c.RideServiceURL, "IDENTITY_SERVICE_URL": c.IdentityURL, "KEYCLOAK_ISSUER": c.Issuer, "KEYCLOAK_JWKS_URL": c.JWKSURL, "KEYCLOAK_TOKEN_URL": c.TokenURL} {
		u, e := url.Parse(raw)
		if e != nil || validateAuthURL(raw) != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, fmt.Errorf("invalid %s", name)
		}
	}

	if c.ClientSecret == "" {
		return c, fmt.Errorf("MATCHING_SERVICE_CLIENT_SECRET is required when driver offers are enabled")
	}

	c.RetryInterval, err = durationEnv("ASSIGNMENT_CONFIRMATION_RETRY_INTERVAL", "5s")

	if err != nil || c.RetryInterval <= 0 {
		return c, fmt.Errorf("invalid ASSIGNMENT_CONFIRMATION_RETRY_INTERVAL")
	}

	c.MaxGPSAge, err = durationEnv("RESERVATION_MAX_GPS_AGE", getEnv("SEARCH_FRESHNESS", "30s"))
	if err != nil || c.MaxGPSAge < time.Millisecond {
		return c, fmt.Errorf("invalid RESERVATION_MAX_GPS_AGE")
	}

	c.AllowedOrigins = map[string]bool{}

	for _, origin := range strings.Split(getEnv("DRIVER_OFFER_ALLOWED_ORIGINS", ""), ",") {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		u, e := url.Parse(origin)
		if e != nil || validateAuthURL(origin) != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
			return c, fmt.Errorf("invalid DRIVER_OFFER_ALLOWED_ORIGINS")
		}
		c.AllowedOrigins[origin] = true
	}

	return c, nil
}
