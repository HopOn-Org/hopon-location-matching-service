package config

import (
	"testing"
	"time"
)

func TestDispatchConfig(t *testing.T) {
	t.Setenv("DISPATCH_ENABLED", "false")
	if c, e := loadDispatchConfig(OfferConfig{}); e != nil || c.Enabled {
		t.Fatal(e)
	}
	t.Setenv("DISPATCH_ENABLED", "true")
	if _, e := loadDispatchConfig(OfferConfig{}); e == nil {
		t.Fatal("dispatch accepted without offers")
	}
	t.Setenv("GOOGLE_MAPS_API_KEY", "local-test-key")
	t.Setenv("SEARCH_MAX_RESULTS", "50")
	t.Setenv("SEARCH_MAX_RADIUS_METERS", "5000")
	t.Setenv("DISPATCH_RADIUS_METERS", "3000")
	t.Setenv("DISPATCH_CANDIDATE_LIMIT", "10")
	t.Setenv("DRIVER_RESERVATION_TTL", "20s")
	c, e := loadDispatchConfig(OfferConfig{Enabled: true})
	if e != nil || c.SearchPoolLimit != 50 || c.LeaseTTL != 20*time.Second {
		t.Fatal(e)
	}
	for _, bad := range []struct{ name, value string }{{"DISPATCH_RADIUS_METERS", "NaN"}, {"DISPATCH_RADIUS_METERS", "6000"}, {"DRIVER_RESERVATION_TTL", "1m"}, {"DISPATCH_CANDIDATE_LIMIT", "51"}, {"DISPATCH_RETRY_DELAY", "0"}, {"SEARCH_MAX_CELLS", "0"}} {
		t.Run(bad.name+bad.value, func(t *testing.T) {
			t.Setenv(bad.name, bad.value)
			if _, e := loadDispatchConfig(OfferConfig{Enabled: true}); e == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}
