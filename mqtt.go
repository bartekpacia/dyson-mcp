package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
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
func talk(ctx context.Context, dev device, payloads [][]byte, done func(map[string]string) bool, enough func(map[string]string) bool, settle time.Duration) (observation, error) {
	if dev.host == "" {
		return observation{}, errors.New("no host; run dyson-mcp import while the fan is on the LAN")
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
		return observation{}, redact(err, dev.password)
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
		return observation{}, redact(err, dev.password)
	}
	for _, payload := range payloads {
		if err := waitToken(ctx, client.Publish(dev.commandTopic(), 2, false, payload)); err != nil {
			return observation{}, redact(err, dev.password)
		}
	}
	return collectState(ctx, ch, done, enough, settle)
}

func waitToken(ctx context.Context, t paho.Token) error {
	select {
	case <-t.Done():
		return t.Error()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// collectState merges fan messages until done reports a complete answer.
// After settle, enough is also accepted, so a status read still returns the
// device state when the sensor message never arrives. A cancelled context
// returns that partial answer on the same terms.
func collectState(ctx context.Context, ch <-chan []byte, done func(map[string]string) bool, enough func(map[string]string) bool, settle time.Duration) (observation, error) {
	var obs observation
	var (
		timer *time.Timer
		grace <-chan time.Time
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	ready := func() bool {
		return done != nil && done(obs.merged())
	}
	partial := func() bool {
		if ready() {
			return true
		}
		return enough != nil && enough(obs.merged())
	}
	for {
		select {
		case <-ctx.Done():
			if partial() {
				return obs, nil
			}
			return observation{}, errors.New("fan did not answer")
		case <-grace:
			grace = nil
			if partial() {
				return obs, nil
			}
		case payload := <-ch:
			if err := obs.add(payload); err != nil {
				continue
			}
			if ready() {
				return obs, nil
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
