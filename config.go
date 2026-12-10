package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
)

func defaultDevicesPath() string {
	const system = "/etc/dyson-devices.json"
	if _, err := os.Stat(system); err == nil {
		return system
	}
	return "devices.json"
}

type device struct {
	name     string
	serial   string
	topic    string
	host     string
	password string
}

type deviceConfig struct {
	Serial   string `json:"serial"`
	Topic    string `json:"topic"`
	Host     string `json:"host,omitempty"`
	Password string `json:"password"`
}

type catalog struct {
	devices []device // sorted by name
}

func loadCatalog(path string) (catalog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return catalog{}, fmt.Errorf("no devices file at %s (run opendyson login, then dyson-mcp import)", path)
		}
		return catalog{}, fmt.Errorf("read devices %s: %w", path, err)
	}
	var raw map[string]deviceConfig
	if err := json.Unmarshal(b, &raw); err != nil {
		return catalog{}, fmt.Errorf("parse devices %s: %w", path, err)
	}
	if len(raw) == 0 {
		return catalog{}, fmt.Errorf("devices file %s has no devices", path)
	}
	devices := make([]device, 0, len(raw))
	for name, cfg := range raw {
		dev, err := newDevice(name, cfg)
		if err != nil {
			return catalog{}, fmt.Errorf("devices file %s: %w", path, err)
		}
		devices = append(devices, dev)
	}
	slices.SortFunc(devices, func(a, b device) int {
		return strings.Compare(a.name, b.name)
	})
	return catalog{devices: devices}, nil
}

func newDevice(name string, cfg deviceConfig) (device, error) {
	name = strings.TrimSpace(name)
	if !validName(name) {
		return device{}, fmt.Errorf("device name %q is not allowed", name)
	}
	cfg.Serial = strings.TrimSpace(cfg.Serial)
	cfg.Topic = strings.TrimSpace(cfg.Topic)
	cfg.Host = strings.TrimSpace(cfg.Host)
	if !validID(cfg.Serial) {
		return device{}, fmt.Errorf("device %q has invalid serial %q", name, cfg.Serial)
	}
	if !validID(cfg.Topic) {
		return device{}, fmt.Errorf("device %q has invalid topic %q", name, cfg.Topic)
	}
	if !validHost(cfg.Host) {
		return device{}, fmt.Errorf("device %q has invalid host %q", name, cfg.Host)
	}
	if cfg.Password == "" {
		return device{}, fmt.Errorf("device %q has no mqtt password", name)
	}
	return device{
		name:     name,
		serial:   cfg.Serial,
		topic:    cfg.Topic,
		host:     cfg.Host,
		password: cfg.Password,
	}, nil
}

func (c catalog) names() string {
	parts := make([]string, len(c.devices))
	for i, d := range c.devices {
		parts[i] = d.name
	}
	return strings.Join(parts, ", ")
}

func (c catalog) resolve(name string) ([]device, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		if len(c.devices) == 1 {
			return []device{c.devices[0]}, nil
		}
		return nil, fmt.Errorf("name the device (want %s)", c.names())
	}
	if strings.EqualFold(name, "all") {
		return slices.Clone(c.devices), nil
	}
	for _, d := range c.devices {
		if d.name == name || strings.EqualFold(d.serial, name) {
			return []device{d}, nil
		}
	}
	return nil, fmt.Errorf("unknown device %q (want %s)", name, c.names())
}

func validName(s string) bool {
	if s == "" || strings.EqualFold(s, "all") || len(s) > 80 {
		return false
	}
	return !strings.ContainsAny(s, "\r\n\t")
}

func validID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func validHost(s string) bool {
	if s == "" || net.ParseIP(s) != nil {
		return true
	}
	if len(s) > 253 || strings.ContainsAny(s, " /\\") {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func devicesJSON(devs map[string]deviceConfig) ([]byte, error) {
	b, err := json.MarshalIndent(devs, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func writeDevices(path string, devs map[string]deviceConfig) error {
	b, err := devicesJSON(devs)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
