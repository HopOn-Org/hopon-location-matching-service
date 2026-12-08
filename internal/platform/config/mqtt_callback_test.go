package config

import (
	"strings"
	"testing"
)

func TestMQTTCallbackSecretIsSeparatedAndStable(t *testing.T) {
	root := strings.Repeat("x", 32)
	first, e := MQTTCallbackSecret(root, "")
	if e != nil || len(first) != 64 || first == root {
		t.Fatal("invalid derived secret")
	}
	second, _ := MQTTCallbackSecret(root, "")
	other, _ := MQTTCallbackSecret(strings.Repeat("y", 32), "")
	if first != second || first == other {
		t.Fatal("callback derivation unstable")
	}
	if _, e := MQTTCallbackSecret("short", ""); e == nil {
		t.Fatal("weak root accepted")
	}
	if _, e := MQTTCallbackSecret(root, "short"); e == nil {
		t.Fatal("weak override accepted")
	}
	override := strings.Repeat("z", 32)
	if value, e := MQTTCallbackSecret(root, override); e != nil || value != override {
		t.Fatal(e)
	}
}
