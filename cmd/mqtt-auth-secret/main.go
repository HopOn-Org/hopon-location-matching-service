// mqtt-auth-secret prints the broker callback secret for operator configuration.
// Pipe directly to Set-Clipboard; never paste its output into chat or logs.
package main

import (
	"fmt"
	"github.com/joho/godotenv"
	"hopon-location-matching-service/internal/platform/config"
	"os"
)

func main() {
	_ = godotenv.Load()
	secret, err := config.MQTTCallbackSecret(os.Getenv("MAP_MARKER_SECRET"), os.Getenv("MQTT_AUTH_CALLBACK_SECRET"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(secret)
}
