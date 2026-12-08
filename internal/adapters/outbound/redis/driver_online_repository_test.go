package redis

import (
	"context"
	"errors"
	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/domain"
	"strings"
	"testing"
	"time"
)

func onlineFixture(t *testing.T) (*goredis.Client, *DriverOnlineRepository, reservationIntegrationFixture, domain.DriverOnlineSession) {
	t.Helper()
	c := reservationIntegrationClient(t)
	f := reservationIntegrationSeed(t, c)
	repo := NewDriverOnlineRepository(c)
	s, e := repo.Online(context.Background(), f.DriverID, domain.Vehicle{VehicleID: f.VehicleID, VehicleType: "MINI", MatchingEligible: true}, strings.Repeat("a", 32), 90*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Del(context.Background(), driverOnlineKey(f.DriverID)) })
	return c, repo, f, s
}
func onlineLocation(f reservationIntegrationFixture, s domain.DriverOnlineSession) domain.DriverLocation {
	return domain.DriverLocation{DriverID: f.DriverID, OnlineSessionID: s.SessionID, Vehicle: domain.Vehicle{VehicleID: s.VehicleID, VehicleType: s.VehicleType, MatchingEligible: true}, Point: domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}, Cell: f.Cell, RecordedAt: time.Now().Add(time.Millisecond), UpdatedAt: time.Now().Add(time.Millisecond)}
}
func TestDriverOnlineRedisSessionAndGPSFencing(t *testing.T) {
	c, repo, f, s := onlineFixture(t)
	ctx := context.Background()
	state := NewDriverStateRepository(c, time.Minute, 30*time.Second, true)
	gps := onlineLocation(f, s)
	if e := state.Save(ctx, gps); e != nil {
		t.Fatal(e)
	}
	if _, e := c.ZScore(ctx, f.IndexKey, f.DriverID).Result(); e != nil {
		t.Fatal("online GPS not indexed", e)
	}
	again, e := repo.Online(ctx, f.DriverID, gps.Vehicle, strings.Repeat("b", 32), 90*time.Second)
	if e != nil || again.SessionID != s.SessionID {
		t.Fatal("lost-response retry replaced session", e)
	}
	if e = repo.Offline(ctx, f.DriverID, s.SessionID); e != nil {
		t.Fatal(e)
	}
	gps.RecordedAt = gps.RecordedAt.Add(time.Second)
	gps.UpdatedAt = gps.RecordedAt
	if e = state.Save(ctx, gps); !errors.Is(e, domain.ErrOnlineForbidden) {
		t.Fatal("offline GPS revived driver", e)
	}
	if _, e = c.ZScore(ctx, f.IndexKey, f.DriverID).Result(); !errors.Is(e, goredis.Nil) {
		t.Fatal("offline driver indexed")
	}
	next, e := repo.Online(ctx, f.DriverID, gps.Vehicle, strings.Repeat("b", 32), 90*time.Second)
	if e != nil {
		t.Fatal("same vehicle could not reconnect", e)
	}
	if e = repo.Offline(ctx, f.DriverID, s.SessionID); !errors.Is(e, domain.ErrOnlineConflict) {
		t.Fatal("old offline closed new session", e)
	}
	gps.OnlineSessionID = next.SessionID
	if e = state.Save(ctx, gps); e != nil {
		t.Fatal("reconnected GPS rejected", e)
	}
	gps.OnlineSessionID = ""
	gps.RecordedAt = gps.RecordedAt.Add(time.Second)
	if e = state.Save(ctx, gps); !errors.Is(e, domain.ErrOnlineForbidden) {
		t.Fatal("missing session accepted", e)
	}
	gps.OnlineSessionID = next.SessionID
	gps.Vehicle.VehicleID = reservationIntegrationUUID(t)
	if e = state.Save(ctx, gps); !errors.Is(e, domain.ErrOnlineForbidden) {
		t.Fatal("vehicle spoof allowed", e)
	}
}
func TestDriverOnlineOfflinePreservesReservedAndBusy(t *testing.T) {
	for _, availability := range []string{"RESERVED", "BUSY"} {
		t.Run(availability, func(t *testing.T) {
			c, repo, f, s := onlineFixture(t)
			ctx := context.Background()
			c.HSet(ctx, f.StateKey, "availability", availability, "reservation_id", strings.Repeat("f", 32))
			if e := repo.Offline(ctx, f.DriverID, s.SessionID); e != nil {
				t.Fatal(e)
			}
			if c.HGet(ctx, f.StateKey, "availability").Val() != availability || c.HGet(ctx, f.StateKey, "availability_intent").Val() != "OFFLINE" {
				t.Fatal("active ride lock overwritten")
			}
			if _, e := repo.Renew(ctx, f.DriverID, s.SessionID, 90*time.Second); !errors.Is(e, domain.ErrOnlineConflict) {
				t.Fatal("revoked session renewed")
			}
		})
	}
}
func TestDriverOnlineExpiredSessionCannotPublishOrReserve(t *testing.T) {
	c, repo, f, s := onlineFixture(t)
	ctx := context.Background()
	state := NewDriverStateRepository(c, time.Minute, 30*time.Second, true)
	gps := onlineLocation(f, s)
	if e := state.Save(ctx, gps); e != nil {
		t.Fatal(e)
	}
	c.Del(ctx, driverOnlineKey(f.DriverID))
	c.HSet(ctx, f.StateKey, "online_session_expires_at_ms", time.Now().Add(-time.Second).UnixMilli())
	gps.RecordedAt = gps.RecordedAt.Add(time.Second)
	if e := state.Save(ctx, gps); !errors.Is(e, domain.ErrOnlineForbidden) {
		t.Fatal("expired GPS accepted", e)
	}
	if current, e := repo.Session(ctx, f.DriverID); e != nil || current != nil {
		t.Fatal("expired session returned", e)
	}
	req := reservationIntegrationRequest(t, c, f, "")
	if _, e := NewReservationRepository(c).TryReserve(ctx, req); e == nil {
		t.Fatal("expired session reserved")
	}
	found, e := NewNearbyDriverReader(c).FindCandidates(ctx, []domain.Cell{f.Cell}, time.Now().Add(-30*time.Second), 50)
	if e != nil || len(found) != 0 {
		t.Fatal("expired session searchable", e)
	}
}

func TestDriverOnlineNativeModeRejectsLegacyState(t *testing.T) {
	c := reservationIntegrationClient(t)
	f := reservationIntegrationSeed(t, c)
	ctx := context.Background()
	req := reservationIntegrationRequest(t, c, f, "")
	if _, e := NewReservationRepository(c, true).TryReserve(ctx, req); e == nil {
		t.Fatal("native mode reserved legacy driver without online session")
	}
	found, e := NewNearbyDriverReader(c, true).FindCandidates(ctx, []domain.Cell{f.Cell}, time.Now().Add(-30*time.Second), 50)
	if e != nil || len(found) != 0 {
		t.Fatal("legacy driver visible in native mode", e)
	}
}
