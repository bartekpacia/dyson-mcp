package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type heatRequest struct {
	device     string
	on         bool
	celsius    *float64
	fahrenheit *float64
}

type fanRequest struct {
	device string
	on     bool
	speed  *int
}

type rotationRequest struct {
	device string
	on     bool
	low    *int
	high   *int
}

// clientError means the request itself is wrong: an unknown device,
// a bad temperature, a speed while the fan is off.
// The fan was not contacted. The HTTP API answers 400.
// A failure while talking to the fan is not a clientError.
type clientError struct{ error }

func (e clientError) Unwrap() error { return e.error }

func runHeat(ctx context.Context, cat catalog, dry bool, timeout time.Duration, in heatRequest) (string, error) {
	hmax, err := targetHmax(in.celsius, in.fahrenheit)
	if err != nil {
		return "", clientError{err}
	}
	data := heatCommand(in.on, hmax)
	return runSet(ctx, cat, in.device, dry, timeout, data)
}

func runFan(ctx context.Context, cat catalog, dry bool, timeout time.Duration, in fanRequest) (string, error) {
	if !in.on && in.speed != nil {
		return "", clientError{fmt.Errorf("speed needs the fan on")}
	}
	if in.speed != nil && (*in.speed < 1 || *in.speed > 10) {
		return "", clientError{fmt.Errorf("invalid speed %d (want 1 to 10)", *in.speed)}
	}
	return runSet(ctx, cat, in.device, dry, timeout, fanCommand(in.on, in.speed))
}

func runRotation(ctx context.Context, cat catalog, dry bool, timeout time.Duration, in rotationRequest) (string, error) {
	if err := checkAngle(in.low, "low"); err != nil {
		return "", clientError{err}
	}
	if err := checkAngle(in.high, "high"); err != nil {
		return "", clientError{err}
	}
	return runSet(ctx, cat, in.device, dry, timeout, rotationCommand(in.on, in.low, in.high))
}

func checkAngle(v *int, name string) error {
	if v == nil {
		return nil
	}
	if *v < 0 || *v > 355 {
		return fmt.Errorf("invalid %s %d (want 0 to 355 degrees)", name, *v)
	}
	return nil
}

func runSet(ctx context.Context, cat catalog, name string, dry bool, timeout time.Duration, data *setData) (string, error) {
	payload, err := marshalCommand(msgSet, data, time.Now())
	if err != nil {
		return "", err
	}
	return run(ctx, cat, name, dry, timeout, [][]byte{payload}, confirmReady(data), nil, 0)
}

func runStatus(ctx context.Context, cat catalog, dry bool, timeout time.Duration, name string) (string, error) {
	at := time.Now()
	stateReq, err := marshalCommand(msgRequest, nil, at)
	if err != nil {
		return "", err
	}
	envReq, err := marshalCommand(msgEnvRequest, nil, at)
	if err != nil {
		return "", err
	}
	// A second is long enough for the sensor reply, which arrives with the
	// state. The read still returns the device state if the sensor stays quiet.
	return run(ctx, cat, name, dry, timeout, [][]byte{stateReq, envReq}, statusComplete, hasHeatAndFan, time.Second)
}

func hasHeatAndFan(f map[string]string) bool {
	_, heat := f["hmod"]
	_, fan := f["fpwr"]
	return heat && fan
}

func statusComplete(f map[string]string) bool {
	return hasHeatAndFan(f) && hasEnvironment(f)
}

func hasEnvironment(f map[string]string) bool {
	for _, key := range []string{
		"tact", "hact", "pm25", "pm10", "p25r", "p10r", "va10", "vact",
		"noxl", "hcho", "hchr", "co2r", "co2", "pact",
	} {
		if _, ok := f[key]; ok {
			return true
		}
	}
	return false
}

func run(ctx context.Context, cat catalog, name string, dry bool, timeout time.Duration, payloads [][]byte, done func(map[string]string) bool, enough func(map[string]string) bool, settle time.Duration) (string, error) {
	devs, err := cat.resolve(name)
	if err != nil {
		return "", clientError{err}
	}
	var b strings.Builder
	var errs []error
	for _, dev := range devs {
		if dry {
			for _, payload := range payloads {
				b.WriteString(formatCommand(dev, payload))
			}
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		obs, err := talk(ctx, dev, payloads, done, enough, settle)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dev.name, err))
			continue
		}
		b.WriteString(formatReading(dev.name, dev.serial, obs))
	}
	return b.String(), errors.Join(errs...)
}

func confirmReady(data *setData) func(map[string]string) bool {
	return func(f map[string]string) bool {
		if data.Hmod != "" && f["hmod"] != data.Hmod {
			return false
		}
		if data.Hmax != "" && f["hmax"] != data.Hmax {
			return false
		}
		if data.Fpwr != "" && f["fpwr"] != data.Fpwr {
			return false
		}
		if data.Fnsp != "" && strings.TrimLeft(f["fnsp"], "0") != strings.TrimLeft(data.Fnsp, "0") {
			return false
		}
		if data.Oson != "" && f["oson"] != data.Oson {
			return false
		}
		if data.Osal != "" && !sameCode(f["osal"], data.Osal) {
			return false
		}
		if data.Osau != "" && !sameCode(f["osau"], data.Osau) {
			return false
		}
		return true
	}
}

func sameCode(got, want string) bool {
	return strings.TrimLeft(got, "0") == strings.TrimLeft(want, "0")
}
