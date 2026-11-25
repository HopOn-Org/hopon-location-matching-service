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
	MQTTBrokerURL string
	MQTTClientID  string
	MQTTUsername  string
	MQTTPassword  string
	MQTTTopic     string

	H3Resolution int

	RedisURL       string
	RedisDriverTTL time.Duration
}

func LoadWorker() (WorkerConfig, error) {

	// Load .env file.
	if err := godotenv.Load(); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Failed to load .env file: %v", err)
		}
	}

	// Validate H3 resolution.
	resolutionText := getEnv("H3_RESOLUTION", "9")

	resolution, err := strconv.Atoi(resolutionText)
	if err != nil {
		return WorkerConfig{},
			fmt.Errorf("invalid H3_RESOLUTION: %w", err)
	}

	if resolution < 0 || resolution > 15 {
		return WorkerConfig{},
			fmt.Errorf("H3_RESOLUTION must be between 0 and 15")
	}

	// Validate Redis driver TTL.
	ttlText := getEnv("REDIS_DRIVER_TTL", "60s")

	ttl, err := time.ParseDuration(ttlText)
	if err != nil {
		return WorkerConfig{},
			fmt.Errorf("invalid REDIS_DRIVER_TTL: %w", err)
	}

	if ttl <= 0 {
		return WorkerConfig{},
			fmt.Errorf("REDIS_DRIVER_TTL must be positive")
	}

	return WorkerConfig{
		MQTTBrokerURL: getEnv("MQTT_BROKER_URL", "tcp://127.0.0.1:1883"),
		MQTTClientID:  getEnv("MQTT_CLIENT_ID", "hopon-location-worker-dev"),
		MQTTUsername:  os.Getenv("MQTT_USERNAME"),
		MQTTPassword:  os.Getenv("MQTT_PASSWORD"),
		MQTTTopic:     getEnv("MQTT_LOCATION_TOPIC", "hopon/drivers/+/location"),

		H3Resolution: resolution,

		RedisURL:       getEnv("REDIS_URL", "redis://127.0.0.1:6379/0"),
		RedisDriverTTL: ttl,
	}, nil
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)

	if value == "" {
		return fallback
	}

	return value
}
