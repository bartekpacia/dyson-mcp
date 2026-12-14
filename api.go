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
	mux.HandleFunc("POST /v1/rotation", h.rotation)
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
	m, err := queryParams(r.URL.Query())
	if err == nil {
		err = allowOnly(m, "device")
	}
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runStatus(r.Context(), h.cat, h.dry, h.timeout, m["device"])
	writeCall(w, text, err)
}

func (h *apiHandler) heat(w http.ResponseWriter, r *http.Request) {
	m, err := readParams(w, r)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	in, err := heatFrom(m)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runHeat(r.Context(), h.cat, h.dry, h.timeout, in)
	writeCall(w, text, err)
}

func (h *apiHandler) fan(w http.ResponseWriter, r *http.Request) {
	m, err := readParams(w, r)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	in, err := fanFrom(m)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runFan(r.Context(), h.cat, h.dry, h.timeout, in)
	writeCall(w, text, err)
}

func (h *apiHandler) rotation(w http.ResponseWriter, r *http.Request) {
	m, err := readParams(w, r)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	in, err := rotationFrom(m)
	if err != nil {
		writeCall(w, "", err)
		return
	}
	text, err := runRotation(r.Context(), h.cat, h.dry, h.timeout, in)
	writeCall(w, text, err)
}

// readParams reads a JSON object, or query parameters when the body is empty.
// Both become strings, so a Shortcuts variable can be text ("74", "on")
// or a real JSON number or boolean.
// Sending both is rejected so a typo in one place cannot be silently ignored.
func readParams(w http.ResponseWriter, r *http.Request) (map[string]string, error) {
	body, err := readBody(w, r)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return queryParams(r.URL.Query())
	}
	if r.URL.RawQuery != "" {
		return nil, clientError{errors.New("send a JSON body or query parameters, not both")}
	}
	return jsonParams(body)
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	// A shortcut sends a few numbers. Anything larger is not a command.
	return io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
}

func queryParams(q url.Values) (map[string]string, error) {
	m := make(map[string]string, len(q))
	for key, values := range q {
		if len(values) != 1 {
			return nil, clientError{fmt.Errorf("set %s once", key)}
		}
		m[key] = values[0]
	}
	return m, nil
}

func jsonParams(body []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil || raw == nil {
		return nil, clientError{errors.New("invalid JSON body")}
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, clientError{errors.New("invalid JSON body")}
	}
	m := make(map[string]string, len(raw))
	for key, value := range raw {
		if value == nil {
			continue
		}
		switch v := value.(type) {
		case string:
			m[key] = v
		case bool:
			m[key] = strconv.FormatBool(v)
		case json.Number:
			m[key] = v.String()
		default:
			return nil, clientError{fmt.Errorf("%s must be a string, number, or boolean", key)}
		}
	}
	return m, nil
}

func heatFrom(m map[string]string) (heatRequest, error) {
	if err := allowOnly(m, "device", "on", "celsius", "fahrenheit"); err != nil {
		return heatRequest{}, err
	}
	on, ok, err := fieldBool(m, "on")
	if err != nil {
		return heatRequest{}, err
	}
	if !ok {
		return heatRequest{}, clientError{errors.New("set on to true or false")}
	}
	celsius, err := fieldFloat(m, "celsius")
	if err != nil {
		return heatRequest{}, err
	}
	fahrenheit, err := fieldFloat(m, "fahrenheit")
	if err != nil {
		return heatRequest{}, err
	}
	return heatRequest{device: m["device"], on: on, celsius: celsius, fahrenheit: fahrenheit}, nil
}

func fanFrom(m map[string]string) (fanRequest, error) {
	if err := allowOnly(m, "device", "on", "speed"); err != nil {
		return fanRequest{}, err
	}
	on, ok, err := fieldBool(m, "on")
	if err != nil {
		return fanRequest{}, err
	}
	if !ok {
		return fanRequest{}, clientError{errors.New("set on to true or false")}
	}
	speed, err := fieldSpeed(m)
	if err != nil {
		return fanRequest{}, err
	}
	return fanRequest{device: m["device"], on: on, speed: speed}, nil
}

func rotationFrom(m map[string]string) (rotationRequest, error) {
	if err := allowOnly(m, "device", "on", "low", "high"); err != nil {
		return rotationRequest{}, err
	}
	on, ok, err := fieldBool(m, "on")
	if err != nil {
		return rotationRequest{}, err
	}
	if !ok {
		return rotationRequest{}, clientError{errors.New("set on to true or false")}
	}
	low, err := fieldInt(m, "low")
	if err != nil {
		return rotationRequest{}, err
	}
	high, err := fieldInt(m, "high")
	if err != nil {
		return rotationRequest{}, err
	}
	return rotationRequest{device: m["device"], on: on, low: low, high: high}, nil
}

func allowOnly(m map[string]string, keys ...string) error {
	ok := make(map[string]bool, len(keys))
	for _, key := range keys {
		ok[key] = true
	}
	for key := range m {
		if !ok[key] {
			return clientError{fmt.Errorf("unknown parameter %q", key)}
		}
	}
	return nil
}

func fieldBool(m map[string]string, key string) (bool, bool, error) {
	s, ok := m[key]
	if !ok {
		return false, false, nil
	}
	v, err := parseAPIBool(s)
	if err != nil {
		return false, false, clientError{err}
	}
	return v, true, nil
}

func fieldFloat(m map[string]string, key string) (*float64, error) {
	s, ok := m[key]
	if !ok {
		return nil, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, clientError{fmt.Errorf("invalid %s %q", key, s)}
	}
	return &v, nil
}

func fieldInt(m map[string]string, key string) (*int, error) {
	s, ok := m[key]
	if !ok {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil, clientError{fmt.Errorf("invalid %s %q", key, s)}
	}
	return &n, nil
}

func fieldSpeed(m map[string]string) (*int, error) {
	s, ok := m["speed"]
	if !ok {
		return nil, nil
	}
	n, err := parseSpeed(s)
	if err != nil {
		return nil, clientError{err}
	}
	return n, nil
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
