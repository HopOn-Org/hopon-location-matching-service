package config

import (
	"testing"
	"time"
)

func TestReservationRecoveryConfig(t *testing.T) {
	for _, key := range []string{"RESERVATION_RECOVERY_INTERVAL", "RESERVATION_RECOVERY_BATCH_SIZE", "RESERVATION_MAX_GPS_AGE", "SEARCH_FRESHNESS"} {
		t.Setenv(key, "")
	}
	interval, batch, age, err := loadReservationRecoveryConfig()
	if err != nil || interval != 2*time.Second || batch != 100 || age != 30*time.Second {
		t.Fatalf("%v %d %v %v", interval, batch, age, err)
	}
	t.Setenv("SEARCH_FRESHNESS", "15s")
	_, _, age, err = loadReservationRecoveryConfig()
	if err != nil || age != 15*time.Second {
		t.Fatal("search freshness not reused")
	}
	for _, tc := range []struct{ key, value string }{{"RESERVATION_RECOVERY_INTERVAL", "0s"}, {"RESERVATION_RECOVERY_INTERVAL", "bad"}, {"RESERVATION_RECOVERY_BATCH_SIZE", "501"}, {"RESERVATION_RECOVERY_BATCH_SIZE", "0"}, {"RESERVATION_MAX_GPS_AGE", "0s"}, {"RESERVATION_MAX_GPS_AGE", "1us"}} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, _, _, err := loadReservationRecoveryConfig(); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}
