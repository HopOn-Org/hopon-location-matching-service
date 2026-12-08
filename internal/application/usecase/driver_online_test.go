package usecase

import (
	"context"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"strings"
	"testing"
	"time"
)

type onlineMemoryStore struct {
	session                  *domain.DriverOnlineSession
	created, renewed, closed int
}

func (s *onlineMemoryStore) Online(_ context.Context, driver string, v domain.Vehicle, id string, ttl time.Duration) (domain.DriverOnlineSession, error) {
	s.created++
	s.session = &domain.DriverOnlineSession{DriverID: driver, VehicleID: v.VehicleID, VehicleType: v.VehicleType, SessionID: id, Status: domain.DriverAvailable, ExpiresAt: time.Now().Add(ttl)}
	return *s.session, nil
}
func (s *onlineMemoryStore) Session(context.Context, string) (*domain.DriverOnlineSession, error) {
	return s.session, nil
}
func (s *onlineMemoryStore) Renew(context.Context, string, string, time.Duration) (domain.DriverOnlineSession, error) {
	s.renewed++
	return *s.session, nil
}
func (s *onlineMemoryStore) Offline(context.Context, string, string) error {
	s.closed++
	s.session = nil
	return nil
}

type onlineEligibility struct {
	calls int
	err   error
}

func (e *onlineEligibility) EligibleVehicle(_ context.Context, _, _, vehicle string) (domain.Vehicle, error) {
	e.calls++
	return domain.Vehicle{VehicleID: vehicle, VehicleType: "MINI", MatchingEligible: e.err == nil}, e.err
}
func TestDriverOnlineAuthorizationCredentialsAndACL(t *testing.T) {
	s := &onlineMemoryStore{}
	e := &onlineEligibility{}
	u := NewDriverOnline(s, e, strings.Repeat("s", 32), "wss://mqtt.example/mqtt")
	ctx := context.Background()
	r, err := u.Online(ctx, "driver-jwt", reserveTestDriverA, reserveTestVehicleA)
	if err != nil {
		t.Fatal(err)
	}
	if e.calls != 1 || s.created != 1 || !domain.ValidOfferToken(r.SessionID) || r.MQTT.Username != reserveTestDriverA || r.MQTT.Password == "driver-jwt" {
		t.Fatal("unverified online session")
	}
	renewed, err := u.Renew(ctx, "driver-jwt", r.DriverID, r.SessionID)
	if err != nil || renewed.MQTT.Password != r.MQTT.Password || renewed.SessionID != r.SessionID {
		t.Fatal("renewal rotated active session", err)
	}
	if !u.AuthenticateMQTT(ctx, r.DriverID, r.MQTT.ClientID, r.MQTT.Password) || u.AuthenticateMQTT(ctx, r.DriverID, r.MQTT.ClientID, "bad") || u.AuthenticateMQTT(ctx, reserveTestDriverB, r.MQTT.ClientID, r.MQTT.Password) {
		t.Fatal("credential ownership failure")
	}
	if !u.AuthorizeMQTT(ctx, r.DriverID, r.MQTT.ClientID, "publish", "hopon/drivers/"+r.DriverID+"/location") {
		t.Fatal("own topic rejected")
	}
	for _, topic := range []string{"hopon/drivers/" + reserveTestDriverB + "/location", "hopon/drivers/+/location", "hopon/drivers/" + r.DriverID + "/availability", "#"} {
		if u.AuthorizeMQTT(ctx, r.DriverID, r.MQTT.ClientID, "publish", topic) {
			t.Fatal("topic escaped", topic)
		}
	}
	if u.AuthorizeMQTT(ctx, r.DriverID, r.MQTT.ClientID, "subscribe", "hopon/drivers/"+r.DriverID+"/location") {
		t.Fatal("driver subscribed")
	}
	e.err = domain.ErrOnlineForbidden
	if _, err = u.Renew(ctx, "driver-jwt", r.DriverID, r.SessionID); !errors.Is(err, domain.ErrOnlineForbidden) || s.closed != 1 {
		t.Fatal("eligibility revocation ignored", err)
	}
	if u.AuthenticateMQTT(ctx, r.DriverID, r.MQTT.ClientID, r.MQTT.Password) {
		t.Fatal("revoked credential accepted")
	}
}
func TestDriverOnlineRejectsInvalidAndIneligibleRequests(t *testing.T) {
	s := &onlineMemoryStore{}
	e := &onlineEligibility{err: domain.ErrOnlineForbidden}
	u := NewDriverOnline(s, e, strings.Repeat("x", 32), "wss://mqtt.example/mqtt")
	if _, err := u.Online(context.Background(), "jwt", reserveTestDriverA, reserveTestVehicleA); !errors.Is(err, domain.ErrOnlineForbidden) || s.created != 0 {
		t.Fatal("ineligible driver authorized", err)
	}
	if _, err := u.Online(context.Background(), "jwt", "spoofed", reserveTestVehicleA); !errors.Is(err, domain.ErrOnlineInvalid) || e.calls != 1 {
		t.Fatal("invalid driver sent upstream", err)
	}
}
