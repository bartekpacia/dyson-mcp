package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

func importFromOpendyson(ctx context.Context, bin, path string, dry bool, stderr io.Writer) (string, error) {
	cmd := exec.CommandContext(ctx, bin, "devices")
	cmd.Stdin = bytes.NewReader(nil)
	out, err := cmd.Output()
	if err != nil {
		var stderrText string
		if ee, ok := err.(*exec.ExitError); ok {
			stderrText = strings.TrimSpace(string(ee.Stderr))
		}
		if stderrText != "" {
			return "", fmt.Errorf("opendyson devices: %w (%s)", err, stderrText)
		}
		return "", fmt.Errorf("opendyson devices: %w", err)
	}
	devs, err := parseOpendysonOutput(out)
	if err != nil {
		return "", err
	}
	if !dry {
		fillHosts(ctx, devs, stderr)
	}
	if dry {
		b, err := devicesJSON(devs)
		if err != nil {
			return "", err
		}
		fmt.Fprintln(stderr, "dry-run: not written")
		return string(b), nil
	}
	if err := writeDevices(path, devs); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "wrote %d device", len(devs))
	if len(devs) != 1 {
		b.WriteByte('s')
	}
	fmt.Fprintf(&b, " to %s\n", path)
	names := make([]string, 0, len(devs))
	for name := range devs {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		cfg := devs[name]
		host := cfg.Host
		if host == "" {
			host = "-"
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", name, cfg.Serial, cfg.Topic, host)
	}
	return b.String(), nil
}

func fillHosts(ctx context.Context, devs map[string]deviceConfig, stderr io.Writer) {
	for name, cfg := range devs {
		if cfg.Host != "" {
			continue
		}
		host, err := lookupFan(ctx, cfg.Serial)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", name, err)
			continue
		}
		cfg.Host = host
		devs[name] = cfg
	}
}

// opendyson prints the embedded BaseDevice as "basedevice", not flat fields.
type odDevice struct {
	Name   string `yaml:"name"`
	Serial string `yaml:"serial"`
	Base   struct {
		Name   string `yaml:"name"`
		Serial string `yaml:"serial"`
	} `yaml:"basedevice"`
	MQTT struct {
		Password  string `yaml:"password"`
		TopicRoot string `yaml:"root_topic"`
		Address   string `yaml:"address"`
	} `yaml:"mqtt"`
}

func parseOpendysonOutput(out []byte) (map[string]deviceConfig, error) {
	doc, err := extractDeviceYAML(out)
	if err != nil {
		return nil, err
	}
	var list []odDevice
	if err := yaml.Unmarshal(doc, &list); err != nil {
		return nil, fmt.Errorf("parse opendyson devices: %w", err)
	}
	devs := make(map[string]deviceConfig)
	for _, item := range list {
		if item.MQTT.Password == "" {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = strings.TrimSpace(item.Base.Name)
		}
		serial := strings.TrimSpace(item.Serial)
		if serial == "" {
			serial = strings.TrimSpace(item.Base.Serial)
		}
		if name == "" {
			name = serial
		}
		cfg := deviceConfig{
			Serial:   serial,
			Topic:    strings.TrimSpace(item.MQTT.TopicRoot),
			Host:     strings.TrimSpace(item.MQTT.Address),
			Password: item.MQTT.Password,
		}
		if _, err := newDevice(name, cfg); err != nil {
			return nil, err
		}
		if _, ok := devs[name]; ok {
			return nil, fmt.Errorf("duplicate device name %q", name)
		}
		devs[name] = cfg
	}
	if len(devs) == 0 {
		return nil, fmt.Errorf("opendyson returned no connected devices")
	}
	return devs, nil
}

func extractDeviceYAML(out []byte) ([]byte, error) {
	lines := strings.Split(string(out), "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "- ") {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("opendyson devices printed no devices")
	}
	var b strings.Builder
	for _, line := range lines[start:] {
		if strings.TrimSpace(line) == "" {
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}
