package usecase

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"strings"
	"time"
)

type DriverOnline struct {
	Store         ports.DriverOnlineStore
	Eligibility   ports.DriverEligibility
	CredentialKey []byte
	MQTTURL       string
	TTL           time.Duration
}

func NewDriverOnline(s ports.DriverOnlineStore, e ports.DriverEligibility, secret, mqttURL string) *DriverOnline {
	// A domain-separated key prevents MQTT credentials from being used as marker signatures.
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("hopon/driver-mqtt-credentials/v1"))
	key := mac.Sum(nil)
	if len(secret) < 32 {
		key = nil
	}
	return &DriverOnline{Store: s, Eligibility: e, CredentialKey: key, MQTTURL: mqttURL, TTL: 90 * time.Second}
}
func (u *DriverOnline) valid() bool {
	return u != nil && u.Store != nil && u.Eligibility != nil && len(u.CredentialKey) >= 32 && strings.HasPrefix(u.MQTTURL, "wss://") && u.TTL >= 30*time.Second && u.TTL <= 5*time.Minute
}
func (u *DriverOnline) password(s domain.DriverOnlineSession) string {
	mac := hmac.New(sha256.New, u.CredentialKey)
	mac.Write([]byte(s.DriverID + ":" + s.SessionID))
	return hex.EncodeToString(mac.Sum(nil))
}
func (u *DriverOnline) response(s domain.DriverOnlineSession) domain.DriverOnlineResponse {
	return domain.DriverOnlineResponse{DriverOnlineSession: s, MQTT: domain.DriverMQTTCredentials{URL: u.MQTTURL, ClientID: "hopon-driver-" + s.SessionID, Username: s.DriverID, Password: u.password(s), ExpiresAt: s.ExpiresAt}}
}
func (u *DriverOnline) Online(ctx context.Context, raw, driver, vehicle string) (domain.DriverOnlineResponse, error) {
	var empty domain.DriverOnlineResponse
	if !u.valid() || !domain.ValidInternalUUID(driver) || !domain.ValidInternalUUID(vehicle) {
		return empty, domain.ErrOnlineInvalid
	}
	v, err := u.Eligibility.EligibleVehicle(ctx, raw, driver, vehicle)
	if err != nil {
		return empty, err
	}
	if !v.MatchingEligible || v.VehicleID != vehicle || v.Validate() != nil {
		return empty, domain.ErrOnlineForbidden
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return empty, err
	}
	s, err := u.Store.Online(ctx, driver, v, hex.EncodeToString(random[:]), u.TTL)
	if err != nil {
		return empty, err
	}
	return u.response(s), nil
}
func (u *DriverOnline) Renew(ctx context.Context, raw, driver, id string) (domain.DriverOnlineResponse, error) {
	var empty domain.DriverOnlineResponse
	if !u.valid() || !domain.ValidInternalUUID(driver) || !domain.ValidOfferToken(id) {
		return empty, domain.ErrOnlineInvalid
	}
	s, err := u.Store.Session(ctx, driver)
	if err != nil {
		return empty, err
	}
	if s == nil || s.SessionID != id {
		return empty, domain.ErrOnlineConflict
	}
	v, err := u.Eligibility.EligibleVehicle(ctx, raw, driver, s.VehicleID)
	if err != nil {
		if errors.Is(err, domain.ErrOnlineForbidden) {
			_ = u.Store.Offline(ctx, driver, id)
		}
		return empty, err
	}
	if v.VehicleType != s.VehicleType || !v.MatchingEligible {
		_ = u.Store.Offline(ctx, driver, id)
		return empty, domain.ErrOnlineForbidden
	}
	next, err := u.Store.Renew(ctx, driver, id, u.TTL)
	if err != nil {
		return empty, err
	}
	return u.response(next), nil
}
func (u *DriverOnline) Offline(ctx context.Context, driver, id string) error {
	if !u.valid() || !domain.ValidInternalUUID(driver) || !domain.ValidOfferToken(id) {
		return domain.ErrOnlineInvalid
	}
	return u.Store.Offline(ctx, driver, id)
}

// AuthenticateMQTT and AuthorizeMQTT back broker HTTP authentication/ACL hooks.
// Existing broker connections are still fenced by session checks in the worker.
func (u *DriverOnline) AuthenticateMQTT(ctx context.Context, driver, client, password string) bool {
	if !u.valid() || !domain.ValidInternalUUID(driver) {
		return false
	}
	s, err := u.Store.Session(ctx, driver)
	return err == nil && s != nil && s.DriverID == driver && client == "hopon-driver-"+s.SessionID && hmac.Equal([]byte(password), []byte(u.password(*s)))
}
func (u *DriverOnline) AuthorizeMQTT(ctx context.Context, driver, client, action, topic string) bool {
	if !u.valid() || !domain.ValidInternalUUID(driver) || action != "publish" || topic != "hopon/drivers/"+driver+"/location" {
		return false
	}
	s, err := u.Store.Session(ctx, driver)
	return err == nil && s != nil && s.DriverID == driver && client == "hopon-driver-"+s.SessionID
}
