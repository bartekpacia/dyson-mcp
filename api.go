package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// newAPI is the JSON API the Shortcuts app calls.
// It is mounted at /v1/ and sits behind the same bearer token as MCP.
// Changing the fan is a POST, so a GET cannot turn it on by being prefetched.
func newAPI(cat catalog, dry bool, timeout time.Duration) http.Handler {
	h := &apiHandler{cat: cat, dry: dry, timeout: timeout}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/devices", h.devices)
	mux.HandleFunc("GET /v1/status", h.status)
	mux.HandleFunc("POST /v1/heat", h.heat)
	mux.HandleFunc("POST /v1/fan", h.fan)
	return mux
}

type apiHandler struct {
	cat     catalog
	dry     bool
	timeout time.Duration
}

type apiDevice struct {
	Name   string `json:"name"`
	Serial string `json:"serial"`
	Topic  string `json:"topic"`
	Host   string `json:"host,omitempty"`
}

type apiResult struct {
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (h *apiHandler) devices(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeCall(w, "", clientError{errors.New("this endpoint takes no parameters")})
		return
	}
	devs := make([]apiDevice, len(h.cat.devices))
	for i, d := range h.cat.devices {
		devs[i] = apiDevice{Name: d.name, Serial: d.serial, Topic: d.topic, Host: d.host}
	}
	writeJSON(w, http.StatusOK, struct {
		Devices []apiDevice `json:"devices"`
	}{devs})
}

func (h *apiHandler) status(w http.ResponseWriter, r *http.Request) {
	device, err := queryDevice(r.URL.Query())
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runStatus(r.Context(), h.cat, h.dry, h.timeout, device)
	writeCall(w, text, err)
}

func (h *apiHandler) heat(w http.ResponseWriter, r *http.Request) {
	in, err := decodeHeat(w, r)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runHeat(r.Context(), h.cat, h.dry, h.timeout, in)
	writeCall(w, text, err)
}

func (h *apiHandler) fan(w http.ResponseWriter, r *http.Request) {
	in, err := decodeFan(w, r)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runFan(r.Context(), h.cat, h.dry, h.timeout, in)
	writeCall(w, text, err)
}

type heatJSON struct {
	Device     string   `json:"device"`
	On         *bool    `json:"on"`
	Celsius    *float64 `json:"celsius"`
	Fahrenheit *float64 `json:"fahrenheit"`
}

type fanJSON struct {
	Device string `json:"device"`
	On     *bool  `json:"on"`
	Speed  *int   `json:"speed"`
}

func decodeHeat(w http.ResponseWriter, r *http.Request) (heatRequest, error) {
	var in heatJSON
	if err := decodeParams(w, r, &in, func(q url.Values) error {
		return fillHeatQuery(&in, q)
	}); err != nil {
		return heatRequest{}, err
	}
	if in.On == nil {
		return heatRequest{}, clientError{errors.New("set on to true or false")}
	}
	return heatRequest{
		device:     in.Device,
		on:         *in.On,
		celsius:    in.Celsius,
		fahrenheit: in.Fahrenheit,
	}, nil
}

func decodeFan(w http.ResponseWriter, r *http.Request) (fanRequest, error) {
	var in fanJSON
	if err := decodeParams(w, r, &in, func(q url.Values) error {
		return fillFanQuery(&in, q)
	}); err != nil {
		return fanRequest{}, err
	}
	if in.On == nil {
		return fanRequest{}, clientError{errors.New("set on to true or false")}
	}
	return fanRequest{device: in.Device, on: *in.On, speed: in.Speed}, nil
}

// decodeParams reads a JSON object, or query parameters when the body is empty.
// Shortcuts can either post JSON or put the same fields in the URL.
// Sending both is rejected so a typo in one place cannot be silently ignored.
func decodeParams(w http.ResponseWriter, r *http.Request, dst any, fromQuery func(url.Values) error) error {
	body, err := readBody(w, r)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return fromQuery(r.URL.Query())
	}
	if r.URL.RawQuery != "" {
		return clientError{errors.New("send a JSON body or query parameters, not both")}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return clientError{fmt.Errorf("invalid JSON body: %w", err)}
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return clientError{errors.New("invalid JSON body: extra data")}
	}
	return nil
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	// A shortcut sends a few numbers. Anything larger is not a command.
	return io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
}

func fillHeatQuery(in *heatJSON, q url.Values) error {
	for key, values := range q {
		if len(values) != 1 {
			return clientError{fmt.Errorf("set %s once", key)}
		}
		v := values[0]
		switch key {
		case "device":
			in.Device = v
		case "on":
			on, err := parseAPIBool(v)
			if err != nil {
				return clientError{err}
			}
			in.On = &on
		case "celsius":
			f, err := parseQueryFloat(v, "celsius")
			if err != nil {
				return clientError{err}
			}
			in.Celsius = &f
		case "fahrenheit":
			f, err := parseQueryFloat(v, "fahrenheit")
			if err != nil {
				return clientError{err}
			}
			in.Fahrenheit = &f
		default:
			return clientError{fmt.Errorf("unknown parameter %q", key)}
		}
	}
	return nil
}

func fillFanQuery(in *fanJSON, q url.Values) error {
	for key, values := range q {
		if len(values) != 1 {
			return clientError{fmt.Errorf("set %s once", key)}
		}
		v := values[0]
		switch key {
		case "device":
			in.Device = v
		case "on":
			on, err := parseAPIBool(v)
			if err != nil {
				return clientError{err}
			}
			in.On = &on
		case "speed":
			n, err := parseSpeed(v)
			if err != nil {
				return clientError{err}
			}
			in.Speed = n
		default:
			return clientError{fmt.Errorf("unknown parameter %q", key)}
		}
	}
	return nil
}

func queryDevice(q url.Values) (string, error) {
	device := ""
	for key, values := range q {
		if key != "device" {
			return "", clientError{fmt.Errorf("unknown parameter %q", key)}
		}
		if len(values) != 1 {
			return "", clientError{fmt.Errorf("set %s once", key)}
		}
		device = values[0]
	}
	return device, nil
}

func parseAPIBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "true", "on":
		return true, nil
	case "false", "off":
		return false, nil
	default:
		return false, fmt.Errorf("want true or false, not %q", s)
	}
}

func parseQueryFloat(s, name string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q", name, s)
	}
	return v, nil
}

func writeCall(w http.ResponseWriter, text string, err error) {
	if err == nil {
		writeJSON(w, http.StatusOK, apiResult{Output: text})
		return
	}
	status := http.StatusBadGateway
	msg := err.Error()
	var tooBig *http.MaxBytesError
	var ce clientError
	switch {
	case errors.As(err, &tooBig):
		status = http.StatusRequestEntityTooLarge
		msg = "request body is too large"
	case errors.As(err, &ce):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, apiResult{Output: text, Error: msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		http.Error(w, "encode response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}
