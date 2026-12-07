package config

import (
	"testing"
	"time"
)

func TestOfferConfig(t *testing.T) {
	t.Setenv("DRIVER_OFFERS_ENABLED", "")
	c, err := loadOfferConfig()
	if err != nil || c.Enabled {
		t.Fatal("feature must stay disabled without configuration")
	}
	t.Setenv("DRIVER_OFFERS_ENABLED", "true")
	t.Setenv("RIDE_SERVICE_URL", "https://ride.example")
	t.Setenv("IDENTITY_SERVICE_URL", "https://identity.example")
	t.Setenv("KEYCLOAK_ISSUER", "https://auth.example/realms/hopon")
	t.Setenv("MATCHING_SERVICE_CLIENT_SECRET", "test-secret")
	t.Setenv("ASSIGNMENT_CONFIRMATION_RETRY_INTERVAL", "")
	t.Setenv("RESERVATION_MAX_GPS_AGE", "")
	t.Setenv("SEARCH_FRESHNESS", "")
	t.Setenv("DRIVER_OFFER_ALLOWED_ORIGINS", "")
	c, err = loadOfferConfig()
	if err != nil || !c.Enabled || c.RetryInterval != 5*time.Second || c.MaxGPSAge != 30*time.Second {
		t.Fatal(err)
	}
	for _, pair := range []struct{ key, value string }{{"MATCHING_SERVICE_CLIENT_SECRET", ""}, {"RIDE_SERVICE_URL", "http://remote.example"}, {"DRIVER_OFFER_ALLOWED_ORIGINS", "*"}, {"ASSIGNMENT_CONFIRMATION_RETRY_INTERVAL", "0s"}} {
		t.Run(pair.key, func(t *testing.T) {
			t.Setenv(pair.key, pair.value)
			if _, err := loadOfferConfig(); err == nil {
				t.Fatal("invalid offer config accepted")
			}
		})
	}
}
