package config

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type WorkerConfig struct {
	MQTTBrokerURL string
	MQTTClientID  string
	MQTTUsername  string
	MQTTPassword  string
	MQTTTopic     string
	H3Resolution  int
}

func LoadWorker() (WorkerConfig, error) {

	if err := godotenv.Load(); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Failed to load .env file: %v", err)
		}
	}

	resolutionText := getEnv("H3_RESOLUTION", "9")

	resolution, err := strconv.Atoi(resolutionText)
	if err != nil {
		return WorkerConfig{}, fmt.Errorf(
			"invalid H3_RESOLUTION: %w",
			err,
		)
	}

	if resolution < 0 || resolution > 15 {
		return WorkerConfig{}, fmt.Errorf(
			"H3_RESOLUTION must be between 0 and 15",
		)
	}

	return WorkerConfig{
		MQTTBrokerURL: getEnv("MQTT_BROKER_URL", "tcp://127.0.0.1:1883"),
		MQTTClientID:  getEnv("MQTT_CLIENT_ID", "hopon-location-worker-dev"),
		MQTTUsername:  os.Getenv("MQTT_USERNAME"),
		MQTTPassword:  os.Getenv("MQTT_PASSWORD"),
		MQTTTopic:     getEnv("MQTT_LOCATION_TOPIC", "hopon/drivers/+/location"),
		H3Resolution:  resolution,
	}, nil
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)

	if value == "" {
		return fallback
	}

	return value
}
