package config

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type WorkerConfig struct {
	Dispatch              DispatchConfig
	Offers                OfferConfig
	MQTTBrokerURL         string
	MQTTClientID          string
	MQTTUsername          string
	MQTTPassword          string
	MQTTLocationTopic     string
	MQTTAvailabilityTopic string

	H3Resolution int

	RedisURL       string
	RedisDriverTTL time.Duration

	GPSMaxAge        time.Duration
	GPSMaxFutureSkew time.Duration

	CleanupInterval              time.Duration
	CleanupScanCount             int64
	ReservationRecoveryInterval  time.Duration
	ReservationRecoveryBatchSize int
	ReservationMaxGPSAge         time.Duration
}

func LoadWorker() (WorkerConfig, error) {
	loadDotEnv()
	offers, err := loadOfferConfig()
	if err != nil {
		return WorkerConfig{}, err
	}

	dispatch, err := loadDispatchConfig(offers)
	if err != nil {
		return WorkerConfig{}, err
	}
	// Validate H3 resolution.
	resolution, err := strconv.Atoi(
		getEnv("H3_RESOLUTION", "9"),
	)
	if err != nil || resolution < 0 || resolution > 15 {
		return WorkerConfig{},
			fmt.Errorf("invalid H3_RESOLUTION")
	}

	// Load Redis driver TTL.
	ttl, err := durationEnv("REDIS_DRIVER_TTL", "60s")
	if err != nil {
		return WorkerConfig{}, err
	}

	// Load maximum GPS event age.
	maxAge, err := durationEnv("GPS_MAX_AGE", "30s")
	if err != nil {
		return WorkerConfig{}, err
	}

	// Load maximum allowed future timestamp difference.
	maxFuture, err := durationEnv(
		"GPS_MAX_FUTURE_SKEW", "5s",
	)
	if err != nil {
		return WorkerConfig{}, err
	}

	// Load cleanup interval.
	interval, err := durationEnv(
		"CLEANUP_INTERVAL", "15s",
	)
	if err != nil {
		return WorkerConfig{}, err
	}

	// Load Redis cleanup scan count.
	scanCount, err := strconv.ParseInt(
		getEnv("CLEANUP_SCAN_COUNT", "100"),
		10, 64,
	)
	if err != nil || scanCount <= 0 {
		return WorkerConfig{},
			fmt.Errorf("invalid CLEANUP_SCAN_COUNT")
	}

	// Validate timing configuration.
	recoveryInterval, recoveryBatch, recoveryGPSAge, err := loadReservationRecoveryConfig()
	if err != nil {
		return WorkerConfig{}, err
	}
	if ttl < time.Second ||
		maxAge <= 0 ||
		maxAge >= ttl ||
		maxFuture < 0 ||
		interval <= 0 {
		return WorkerConfig{},
			fmt.Errorf("invalid timing configuration")
	}

	return WorkerConfig{
		Offers: offers, Dispatch: dispatch,
		MQTTBrokerURL: getEnv(
			"MQTT_BROKER_URL",
			"tcp://127.0.0.1:1883",
		),
		MQTTClientID: getEnv(
			"MQTT_CLIENT_ID",
			"hopon-location-worker-dev",
		),
		MQTTUsername: os.Getenv("MQTT_USERNAME"),
		MQTTPassword: os.Getenv("MQTT_PASSWORD"),
		MQTTLocationTopic: getEnv(
			"MQTT_LOCATION_TOPIC",
			"hopon/drivers/+/location",
		),
		MQTTAvailabilityTopic: getEnv(
			"MQTT_AVAILABILITY_TOPIC",
			"hopon/drivers/+/availability",
		),

		H3Resolution: resolution,

		RedisURL: getEnv(
			"REDIS_URL",
			"redis://127.0.0.1:6379/0",
		),
		RedisDriverTTL: ttl,

		GPSMaxAge:        maxAge,
		GPSMaxFutureSkew: maxFuture,

		CleanupInterval:              interval,
		CleanupScanCount:             scanCount,
		ReservationRecoveryInterval:  recoveryInterval,
		ReservationRecoveryBatchSize: recoveryBatch,
		ReservationMaxGPSAge:         recoveryGPSAge,
	}, nil
}

func loadReservationRecoveryConfig() (time.Duration, int, time.Duration, error) {
	interval, err := durationEnv("RESERVATION_RECOVERY_INTERVAL", "2s")
	if err != nil || interval <= 0 {
		return 0, 0, 0, fmt.Errorf("invalid RESERVATION_RECOVERY_INTERVAL")
	}
	batch, err := strconv.Atoi(getEnv("RESERVATION_RECOVERY_BATCH_SIZE", "100"))
	if err != nil || batch <= 0 || batch > 500 {
		return 0, 0, 0, fmt.Errorf("invalid RESERVATION_RECOVERY_BATCH_SIZE")
	}
	age, err := durationEnv("RESERVATION_MAX_GPS_AGE", getEnv("SEARCH_FRESHNESS", "30s"))
	if err != nil || age < time.Millisecond {
		return 0, 0, 0, fmt.Errorf("invalid RESERVATION_MAX_GPS_AGE")
	}
	return interval, batch, age, nil
}

func durationEnv(
	key, fallback string,
) (time.Duration, error) {
	value := getEnv(key, fallback)

	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf(
			"invalid %s: %w",
			key, err,
		)
	}

	return duration, nil
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)

	if value == "" {
		return fallback
	}

	return value
}

type APIConfig struct {
	Dispatch DispatchConfig
	Offers   OfferConfig
	Port     string

	RedisURL     string
	H3Resolution int

	SearchMaxRadiusMeters float64
	SearchMaxCells        int
	SearchMaxCandidates   int
	SearchMaxResults      int
	SearchFreshness       time.Duration
	SearchTimeout         time.Duration

	KeycloakIssuer   string
	KeycloakJWKSURL  string
	KeycloakAudience string
	KeycloakClientID string

	MarkerSecret    string
	ShutdownTimeout time.Duration
}

func LoadAPI() (APIConfig, error) {
	loadDotEnv()
	offers, err := loadOfferConfig()
	if err != nil {
		return APIConfig{}, err
	}

	dispatch, err := loadDispatchConfig(offers)
	if err != nil {
		return APIConfig{}, err
	}
	port := getEnv("PORT", "8090")
	portNumber, err := strconv.Atoi(port)

	if err != nil || portNumber < 1 || portNumber > 65535 {
		return APIConfig{}, fmt.Errorf("invalid PORT")
	}

	resolution, err := intEnvAPI("H3_RESOLUTION", "9")
	if err != nil || resolution < 0 || resolution > 15 {
		return APIConfig{}, fmt.Errorf("invalid H3_RESOLUTION")
	}

	maxCells, err := intEnvAPI("SEARCH_MAX_CELLS", "2000")
	if err != nil || maxCells <= 0 {
		return APIConfig{}, fmt.Errorf("invalid SEARCH_MAX_CELLS")
	}

	maxCandidates, err := intEnvAPI(
		"SEARCH_MAX_CANDIDATES", "2000",
	)
	if err != nil || maxCandidates <= 0 {
		return APIConfig{}, fmt.Errorf("invalid SEARCH_MAX_CANDIDATES")
	}

	maxResults, err := intEnvAPI("SEARCH_MAX_RESULTS", "50")
	if err != nil || maxResults <= 0 ||
		maxResults > maxCandidates {
		return APIConfig{}, fmt.Errorf("invalid SEARCH_MAX_RESULTS")
	}

	maxRadius, err := strconv.ParseFloat(
		getEnv("SEARCH_MAX_RADIUS_METERS", "5000"), 64,
	)
	if err != nil || maxRadius <= 0 ||
		maxRadius > 10000 {
		return APIConfig{}, fmt.Errorf("invalid search radius config")
	}

	freshness, err := durationEnv(
		"SEARCH_FRESHNESS", "30s",
	)
	if err != nil || freshness <= 0 {
		return APIConfig{}, fmt.Errorf("invalid SEARCH_FRESHNESS")
	}

	timeout, err := durationEnv(
		"SEARCH_TIMEOUT", "5s",
	)
	if err != nil || timeout <= 0 {
		return APIConfig{}, fmt.Errorf("invalid SEARCH_TIMEOUT")
	}

	shutdown, err := durationEnv(
		"API_SHUTDOWN_TIMEOUT", "10s",
	)
	if err != nil || shutdown <= 0 {
		return APIConfig{}, fmt.Errorf("invalid API_SHUTDOWN_TIMEOUT")
	}

	issuer := strings.TrimSpace(
		os.Getenv("KEYCLOAK_ISSUER"),
	)

	if issuer == "" {
		return APIConfig{}, fmt.Errorf("KEYCLOAK_ISSUER is required")
	}

	jwksURL := getEnv(
		"KEYCLOAK_JWKS_URL",
		strings.TrimRight(issuer, "/")+
			"/protocol/openid-connect/certs",
	)

	if err := validateAuthURL(issuer); err != nil {
		return APIConfig{}, fmt.Errorf(
			"invalid Keycloak issuer: %w", err,
		)
	}

	if err := validateAuthURL(jwksURL); err != nil {
		return APIConfig{}, fmt.Errorf(
			"invalid Keycloak JWKS URL: %w", err,
		)
	}

	secret := os.Getenv("MAP_MARKER_SECRET")
	if len(secret) < 32 {
		return APIConfig{}, fmt.Errorf(
			"MAP_MARKER_SECRET must be at least 32 bytes",
		)
	}

	return APIConfig{
		Offers: offers, Dispatch: dispatch,
		Port: port,

		RedisURL: getEnv(
			"REDIS_URL",
			"redis://127.0.0.1:6379/0",
		),
		H3Resolution: resolution,

		SearchMaxRadiusMeters: maxRadius,
		SearchMaxCells:        maxCells,
		SearchMaxCandidates:   maxCandidates,
		SearchMaxResults:      maxResults,
		SearchFreshness:       freshness,
		SearchTimeout:         timeout,

		KeycloakIssuer:  issuer,
		KeycloakJWKSURL: jwksURL,
		KeycloakAudience: getEnv(
			"KEYCLOAK_AUDIENCE",
			"hopon-location-matching-service",
		),
		KeycloakClientID: getEnv(
			"KEYCLOAK_PASSENGER_CLIENT_ID",
			"hopon-passenger-app",
		),

		MarkerSecret:    secret,
		ShutdownTimeout: shutdown,
	}, nil
}

func intEnvAPI(key, fallback string) (int, error) {
	return strconv.Atoi(getEnv(key, fallback))
}

func loadDotEnv() {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("Failed to load .env file: %v", err)
	}
}

func validateAuthURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("invalid URL")
	}

	if parsed.Scheme == "https" {
		return nil
	}

	// Plain HTTP is permitted only for local development.
	host := parsed.Hostname()
	if parsed.Scheme == "http" &&
		(host == "localhost" || host == "127.0.0.1") {
		return nil
	}

	return fmt.Errorf("HTTPS is required outside localhost")
}
