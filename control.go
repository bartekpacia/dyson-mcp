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
	return runSet(ctx, cat, in.device, dry, timeout, rotationCommand(in.on))
}

func runSet(ctx context.Context, cat catalog, name string, dry bool, timeout time.Duration, data *setData) (string, error) {
	payload, err := marshalCommand(msgSet, data, time.Now())
	if err != nil {
		return "", err
	}
	return run(ctx, cat, name, dry, timeout, payload, confirmReady(data), 0)
}

func runStatus(ctx context.Context, cat catalog, dry bool, timeout time.Duration, name string) (string, error) {
	payload, err := marshalCommand(msgRequest, nil, time.Now())
	if err != nil {
		return "", err
	}
	return run(ctx, cat, name, dry, timeout, payload, hasHeatAndFan, 500*time.Millisecond)
}

func hasHeatAndFan(f map[string]string) bool {
	_, heat := f["hmod"]
	_, fan := f["fpwr"]
	return heat && fan
}

func run(ctx context.Context, cat catalog, name string, dry bool, timeout time.Duration, payload []byte, ready func(map[string]string) bool, settle time.Duration) (string, error) {
	devs, err := cat.resolve(name)
	if err != nil {
		return "", clientError{err}
	}
	var b strings.Builder
	var errs []error
	for _, dev := range devs {
		if dry {
			b.WriteString(formatCommand(dev, payload))
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		fields, err := talk(ctx, dev, payload, ready, settle)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dev.name, err))
			continue
		}
		b.WriteString(formatStatus(dev.name, dev.serial, fields))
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
		return true
	}
}
