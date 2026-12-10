package main

import (
	"strings"
	"testing"
)

func TestParseOpendysonOutput(t *testing.T) {
	const out = "Available devices:\n" +
		"- basedevice:\n" +
		"    name: Living room\n" +
		"    serial: ABC-US-EXAMPLE01\n" +
		"    model: HP11\n" +
		"  mqtt:\n" +
		"    password: secret-password\n" +
		"    username: ABC-US-EXAMPLE01\n" +
		"    root_topic: 527M\n" +
		"    address: 192.168.1.50\n" +
		"  iot:\n" +
		"    endpoint: example.iot.amazonaws.com\n" +
		"    token_signature: should-not-be-saved\n" +
		"- basedevice:\n" +
		"    name: Old\n" +
		"    serial: NOT-CONNECTED\n" +
		"\n" +
		"This is sensitive information. token_signature should-not-be-saved\n"

	devs, err := parseOpendysonOutput([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 {
		t.Fatalf("got %d devices, want 1", len(devs))
	}
	cfg := devs["Living room"]
	if cfg.Serial != "ABC-US-EXAMPLE01" || cfg.Topic != "527M" || cfg.Password != "secret-password" || cfg.Host != "192.168.1.50" {
		t.Fatalf("cfg = %+v", cfg)
	}
	b, err := devicesJSON(devs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "should-not-be-saved") || strings.Contains(string(b), "amazonaws") {
		t.Fatalf("saved cloud credentials:\n%s", b)
	}
}
