package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"strings"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

func init() {
	// The broker library logs to stdout. The server's stdout is the listen line.
	discard := log.New(io.Discard, "", 0)
	paho.ERROR = discard
	paho.CRITICAL = discard
	paho.WARN = discard
}

// link is the fan. One local MQTT session at a time.
var link sync.Mutex

func (d device) commandTopic() string {
	return d.topic + "/" + d.serial + "/command"
}

func (d device) statusTopic() string {
	return d.topic + "/" + d.serial + "/status/current"
}

// talk dials the saved host. It does not discover the fan: opendyson's
// discovery panics the process about ten seconds after a successful lookup.
func talk(ctx context.Context, dev device, payload []byte, ready func(map[string]string) bool, settle time.Duration) (map[string]string, error) {
	if dev.host == "" {
		return nil, errors.New("no host; run dyson-mcp import while the fan is on the LAN")
	}
	link.Lock()
	defer link.Unlock()

	client := paho.NewClient(paho.NewClientOptions().
		AddBroker("tcp://" + net.JoinHostPort(dev.host, "1883")).
		SetClientID("dyson-mcp").
		SetUsername(dev.serial).
		SetPassword(dev.password).
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetConnectTimeout(10 * time.Second).
		SetOrderMatters(false))
	if err := waitToken(ctx, client.Connect()); err != nil {
		return nil, redact(err, dev.password)
	}
	defer client.Disconnect(200)

	ch := make(chan []byte, 16)
	sub := client.Subscribe(dev.statusTopic(), 0, func(_ paho.Client, msg paho.Message) {
		buf := append([]byte(nil), msg.Payload()...)
		select {
		case ch <- buf:
		default:
		}
	})
	if err := waitToken(ctx, sub); err != nil {
		return nil, redact(err, dev.password)
	}
	if err := waitToken(ctx, client.Publish(dev.commandTopic(), 2, false, payload)); err != nil {
		return nil, redact(err, dev.password)
	}
	return collectState(ctx, ch, ready, settle)
}

func waitToken(ctx context.Context, t paho.Token) error {
	select {
	case <-t.Done():
		return t.Error()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func collectState(ctx context.Context, ch <-chan []byte, ready func(map[string]string) bool, settle time.Duration) (map[string]string, error) {
	merged := map[string]string{}
	var (
		timer   *time.Timer
		grace   <-chan time.Time
		settled bool
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			if ready != nil && ready(merged) {
				return merged, nil
			}
			return nil, errors.New("fan did not answer")
		case <-grace:
			grace = nil
			settled = true
			if ready == nil || ready(merged) {
				return merged, nil
			}
		case payload := <-ch:
			fields, err := parseState(payload)
			if err != nil {
				continue
			}
			maps.Copy(merged, fields)
			if ready != nil && ready(merged) && (settle <= 0 || settled) {
				return merged, nil
			}
			if settle > 0 && timer == nil {
				timer = time.NewTimer(settle)
				grace = timer.C
			}
		}
	}
}

func redact(err error, secret string) error {
	if err == nil || secret == "" || !strings.Contains(err.Error(), secret) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "***"))
}

func lookupFan(ctx context.Context, serial string) (string, error) {
	name := strings.ToLower(serial) + ".lan"
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", name)
	if err != nil {
		return "", fmt.Errorf("lookup %s: %w", name, err)
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("lookup %s: no address", name)
	}
	return ips[0].String(), nil
}
