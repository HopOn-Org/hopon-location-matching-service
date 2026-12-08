package bootstrap

import (
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	httpadapter "hopon-location-matching-service/internal/adapters/inbound/http"
	identityadapter "hopon-location-matching-service/internal/adapters/outbound/identity"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/platform/config"
	"net/http"
	"net/url"
	"os"
)

func newDriverOnlineHandler(c *goredis.Client, cfg config.APIConfig, v httpadapter.OnlineDriverVerifier) (http.Handler, error) {
	broker := os.Getenv("DRIVER_MQTT_URL")
	if broker == "" {
		broker = "wss://hopon-mqtt.duckdns.org/mqtt"
	}
	u, err := url.Parse(broker)
	if err != nil || u.Scheme != "wss" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid DRIVER_MQTT_URL")
	}
	secret := os.Getenv("MQTT_DRIVER_CREDENTIAL_SECRET")
	if secret == "" {
		secret = cfg.MarkerSecret
	}
	if len(secret) < 32 {
		return nil, fmt.Errorf("driver MQTT credential secret must contain at least 32 characters")
	}
	callback, err := config.MQTTCallbackSecret(cfg.MarkerSecret, os.Getenv("MQTT_AUTH_CALLBACK_SECRET"))
	if err != nil {
		return nil, err
	}
	online := usecase.NewDriverOnline(redisadapter.NewDriverOnlineRepository(c), identityadapter.NewDriverEligibilityClient(cfg.Offers.IdentityURL), secret, broker)
	return &httpadapter.DriverOnlineHandler{Verifier: v, Online: online, BrokerSecret: callback}, nil
}
