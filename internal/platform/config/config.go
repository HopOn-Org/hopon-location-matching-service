package config

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type WorkerConfig struct {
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

	CleanupInterval  time.Duration
	CleanupScanCount int64
}

func LoadWorker() (WorkerConfig, error) {

	// Load .env file.
	if err := godotenv.Load(); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Failed to load .env file: %v", err)
		}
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
	if ttl < time.Second ||
		maxAge <= 0 ||
		maxAge >= ttl ||
		maxFuture < 0 ||
		interval <= 0 {
		return WorkerConfig{},
			fmt.Errorf("invalid timing configuration")
	}

	return WorkerConfig{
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

		CleanupInterval:  interval,
		CleanupScanCount: scanCount,
	}, nil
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
