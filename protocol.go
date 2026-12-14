package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// hmax and tact are deci-kelvin: 2965 is 296.5 K, 23.4°C, 74.0°F.

const (
	msgSet        = "STATE-SET"
	msgRequest    = "REQUEST-CURRENT-STATE"
	msgEnvRequest = "REQUEST-PRODUCT-ENVIRONMENT-CURRENT-SENSOR-DATA"
	modeReason    = "LAPP"

	heatOn  = "HEAT"
	heatOff = "OFF"
	fanOn   = "ON"
	fanOff  = "OFF"
	fanMode = "FAN"
)

type setData struct {
	Fpwr string `json:"fpwr,omitempty"`
	Fnst string `json:"fnst,omitempty"`
	Fnsp string `json:"fnsp,omitempty"`
	Hmod string `json:"hmod,omitempty"`
	Hmax string `json:"hmax,omitempty"`
	Oson string `json:"oson,omitempty"`
	Osal string `json:"osal,omitempty"`
	Osau string `json:"osau,omitempty"`
}

type command struct {
	Msg        string   `json:"msg"`
	Time       string   `json:"time"`
	ModeReason string   `json:"mode-reason"`
	Data       *setData `json:"data,omitempty"`
}

func marshalCommand(msg string, data *setData, at time.Time) ([]byte, error) {
	return json.Marshal(command{
		Msg:        msg,
		Time:       at.UTC().Format("2006-01-02T15:04:05.000Z"),
		ModeReason: modeReason,
		Data:       data,
	})
}

func heatCommand(on bool, hmax string) *setData {
	data := &setData{Hmod: heatOff}
	if on {
		data.Fpwr = fanOn
		data.Hmod = heatOn
	}
	data.Hmax = hmax
	return data
}

func fanCommand(on bool, speed *int) *setData {
	if !on {
		return &setData{Fpwr: fanOff, Hmod: heatOff}
	}
	data := &setData{Fpwr: fanOn, Fnst: fanMode}
	if speed != nil {
		data.Fnsp = fmt.Sprintf("%04d", *speed)
	}
	return data
}

// rotationCommand sets oscillation, and the angle range when low or high is set.
// It does not change fan power or heat. The fan swings while it is running.
// Angles are degrees, sent zero-padded, the same way the fan reports osal and osau.
func rotationCommand(on bool, low, high *int) *setData {
	data := &setData{Oson: fanOff}
	if on {
		data.Oson = fanOn
	}
	if low != nil {
		data.Osal = fmt.Sprintf("%04d", *low)
	}
	if high != nil {
		data.Osau = fmt.Sprintf("%04d", *high)
	}
	return data
}

func targetHmax(celsius, fahrenheit *float64) (string, error) {
	if celsius != nil && fahrenheit != nil {
		return "", fmt.Errorf("set celsius or fahrenheit, not both")
	}
	if fahrenheit != nil {
		c := (*fahrenheit - 32) * 5 / 9
		celsius = &c
	}
	if celsius == nil {
		return "", nil
	}
	// NaN is neither < 1 nor > 37, so it used to pass this check and
	// become a heat command near 0°C.
	if math.IsNaN(*celsius) || math.IsInf(*celsius, 0) || *celsius < 1 || *celsius > 37 {
		return "", fmt.Errorf("temperature %.1f°C is outside 1°C to 37°C", *celsius)
	}
	// 23.4 is not an exact float. Round in milli-celsius, then to deci-kelvin.
	milli := int(math.Round(*celsius * 1000))
	deci := roundDivHalfAway(milli+273150, 100)
	return strconv.Itoa(deci), nil
}

func roundDivHalfAway(n, d int) int {
	if n >= 0 {
		return (n + d/2) / d
	}
	return -((-n + d/2) / d)
}

func parseState(payload []byte) (map[string]string, error) {
	var body struct {
		ProductState map[string]json.RawMessage `json:"product-state"`
		Data         map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, fmt.Errorf("parse fan message: %w", err)
	}
	fields := map[string]string{}
	takeFields(fields, body.ProductState)
	takeFields(fields, body.Data)
	if len(fields) == 0 {
		return nil, fmt.Errorf("fan message has no state")
	}
	return fields, nil
}

func takeFields(dst map[string]string, src map[string]json.RawMessage) {
	for key, raw := range src {
		if v, ok := fieldValue(raw); ok {
			dst[key] = v
		}
	}
}

// fieldValue accepts a string, a [previous, current] pair, or a number.
// The current value of a pair wins.
func fieldValue(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var pair []string
	if json.Unmarshal(raw, &pair) == nil && len(pair) > 0 {
		return pair[len(pair)-1], true
	}
	var n json.Number
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&n) == nil {
		return n.String(), true
	}
	return "", false
}

func formatDeciKelvin(raw string) (string, error) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("temperature %q", raw)
	}
	cHund := v*10 - 27315
	fHund := cHund*18/10 + 3200
	return formatTenths(roundDivHalfAway(cHund, 10)) + "°C (" + formatTenths(roundDivHalfAway(fHund, 10)) + "°F)", nil
}

func formatTenths(t int) string {
	sign := ""
	if t < 0 {
		sign = "-"
		t = -t
	}
	return fmt.Sprintf("%s%d.%d", sign, t/10, t%10)
}

func formatStatus(name, serial string, f map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", name, serial)
	if h, ok := f["hmod"]; ok {
		switch h {
		case heatOn:
			b.WriteString("heat: on")
		case heatOff:
			b.WriteString("heat: off")
		default:
			fmt.Fprintf(&b, "heat: %s", h)
		}
		if raw, ok := f["hmax"]; ok {
			if s, err := formatDeciKelvin(raw); err == nil {
				fmt.Fprintf(&b, ", target %s", s)
			}
		}
		b.WriteByte('\n')
	}
	if p, ok := f["fpwr"]; ok {
		fmt.Fprintf(&b, "fan: %s", strings.ToLower(p))
		if m, ok := f["fnst"]; ok {
			fmt.Fprintf(&b, ", %s", m)
		}
		if sp, ok := f["fnsp"]; ok {
			fmt.Fprintf(&b, ", speed %s", speedLabel(sp))
		}
		b.WriteByte('\n')
	}
	if o, ok := f["oson"]; ok {
		on := o == fanOn
		switch o {
		case fanOn:
			b.WriteString("rotation: on")
		case fanOff:
			b.WriteString("rotation: off")
		default:
			fmt.Fprintf(&b, "rotation: %s", o)
		}
		if extra := rotationExtra(f, on); extra != "" {
			fmt.Fprintf(&b, ", %s", extra)
		}
		b.WriteByte('\n')
	}
	if raw, ok := f["tact"]; ok {
		if s, err := formatDeciKelvin(raw); err == nil {
			fmt.Fprintf(&b, "room: %s\n", s)
		} else if label, ok := sentinelLabel(raw); ok {
			fmt.Fprintf(&b, "room: %s\n", label)
		} else {
			fmt.Fprintf(&b, "room: %s\n", raw)
		}
	}
	if raw, ok := f["hact"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n >= 0 {
			fmt.Fprintf(&b, "humidity: %d%%\n", n)
		} else if label, ok := sentinelLabel(raw); ok {
			fmt.Fprintf(&b, "humidity: %s\n", label)
		} else {
			fmt.Fprintf(&b, "humidity: %s\n", raw)
		}
	}
	return b.String()
}

func speedLabel(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil {
		return s
	}
	return strconv.Itoa(n)
}

func formatCommand(dev device, payload []byte) string {
	return fmt.Sprintf("%s %s %s\n", dev.name, dev.commandTopic(), payload)
}
