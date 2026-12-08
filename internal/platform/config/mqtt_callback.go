package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// MQTTCallbackSecret separates broker administration from app/internal tokens.
func MQTTCallbackSecret(marker, override string) (string, error) {
	if override != "" {
		if len(override) < 32 {
			return "", fmt.Errorf("MQTT_AUTH_CALLBACK_SECRET must contain at least 32 characters")
		}
		return override, nil
	}
	if len(marker) < 32 {
		return "", fmt.Errorf("MAP_MARKER_SECRET must contain at least 32 characters")
	}
	mac := hmac.New(sha256.New, []byte(marker))
	mac.Write([]byte("hopon/emqx-callback/v1"))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
