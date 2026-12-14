package main_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAPI(t *testing.T) {
	devices := writeDevices(t, `{
		"office": {
			"serial": "ABC-US-EXAMPLE02",
			"topic": "527M",
			"host": "192.168.1.51",
			"password": "secret-password"
		},
		"purifier": {
			"serial": "ABC-US-EXAMPLE01",
			"topic": "527M",
			"host": "192.168.1.50",
			"password": "secret-password"
		}
	}`)
	mcpURL := startMCP(t, devices, nil,
		"--dry-run", "--devices", devices, "mcp", "--listen", "127.0.0.1:0", "--token", token)
	base := strings.TrimSuffix(mcpURL, "/mcp")

	t.Run("missing token", func(t *testing.T) {
		status, www, body := apiDo(t, http.MethodGet, base+"/v1/devices", "", nil)
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401 (%s)", status, body)
		}
		if !strings.HasPrefix(www, "Bearer") {
			t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", www)
		}
	})
	t.Run("unknown path is still unauthorized without a token", func(t *testing.T) {
		status, _, _ := apiDo(t, http.MethodGet, base+"/v1/nope", "", nil)
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
	})
	t.Run("wrong token", func(t *testing.T) {
		status, _, _ := apiDo(t, http.MethodGet, base+"/v1/devices", "nope", nil)
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
	})
	t.Run("scheme is case-insensitive", func(t *testing.T) {
		req := apiRequest(t, http.MethodGet, base+"/v1/devices", nil)
		req.Header.Set("Authorization", "bearer "+token)
		status, _, _ := apiRoundTrip(t, req)
		if status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
	})

	t.Run("devices hide the password", func(t *testing.T) {
		status, body := apiJSON(t, http.MethodGet, base+"/v1/devices", nil)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		if strings.Contains(body, "secret-password") {
			t.Fatalf("password leaked: %s", body)
		}
		var got struct {
			Devices []struct {
				Name, Serial, Topic, Host, Password string
			}
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Devices) != 2 || got.Devices[0].Name != "office" || got.Devices[1].Name != "purifier" {
			t.Fatalf("devices = %+v", got.Devices)
		}
		if got.Devices[1].Host != "192.168.1.50" || got.Devices[1].Serial != "ABC-US-EXAMPLE01" {
			t.Fatalf("purifier = %+v", got.Devices[1])
		}
	})

	t.Run("heat at 74F", func(t *testing.T) {
		status, body := apiJSON(t, http.MethodPost, base+"/v1/heat", map[string]any{
			"device": "purifier", "on": true, "fahrenheit": 74,
		})
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "ON",
			"hmod": "HEAT",
			"hmax": "2965",
		})
	})
	t.Run("heat off by query", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/heat?on=off&device=purifier", "")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"hmod": "OFF",
		})
	})
	t.Run("fan speed by query", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/fan?on=true&speed=5&device=office", "")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "office", "527M/ABC-US-EXAMPLE02/command", map[string]string{
			"fpwr": "ON",
			"fnst": "FAN",
			"fnsp": "0005",
		})
	})
	t.Run("rotation on", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/rotation?on=true&device=purifier", "")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"oson": "ON",
		})
	})
	t.Run("fan off clears heat", func(t *testing.T) {
		status, body := apiJSON(t, http.MethodPost, base+"/v1/fan", map[string]any{"device": "purifier", "on": false})
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "OFF",
			"hmod": "OFF",
		})
	})
	t.Run("status requests state and sensors", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodGet, base+"/v1/status?device=purifier", "")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertStatusRequests(t, apiOutput(t, body))
	})
	t.Run("rotation angles", func(t *testing.T) {
		status, body := apiJSON(t, http.MethodPost, base+"/v1/rotation", map[string]any{
			"device": "purifier", "on": true, "low": 5, "high": 355,
		})
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"oson": "ON",
			"osal": "0005",
			"osau": "0355",
		})
	})

	assert400 := func(t *testing.T, method, url string, body any, want string) {
		t.Helper()
		status, text := apiJSON(t, method, url, body)
		if status != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (%s)", status, text)
		}
		var got struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatalf("json: %v\n%s", err, text)
		}
		if !strings.Contains(got.Error, want) {
			t.Fatalf("error = %q, want it to contain %q", got.Error, want)
		}
	}
	t.Run("missing on", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/heat", map[string]any{"device": "purifier"}, "set on to true or false")
	})
	t.Run("unknown device", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/heat", map[string]any{"on": true, "device": "kitchen"}, `unknown device "kitchen"`)
	})
	t.Run("device required when several are configured", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/fan", map[string]any{"on": true}, "name the device")
	})
	t.Run("temperature too low", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/heat", map[string]any{"on": true, "device": "purifier", "celsius": 0}, "outside 1°C to 37°C")
	})
	t.Run("both temperature units", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/heat", map[string]any{
			"on": true, "device": "purifier", "celsius": 20, "fahrenheit": 70,
		}, "not both")
	})
	t.Run("unknown JSON field", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/heat", map[string]any{"on": true, "device": "purifier", "farenheit": 74}, "unknown parameter")
	})
	t.Run("heat at 74F by query", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/heat?on=true&fahrenheit=74&device=purifier", "")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "ON",
			"hmod": "HEAT",
			"hmax": "2965",
		})
	})
	t.Run("Shortcuts text values", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/heat", `{"device":"purifier","on":"true","fahrenheit":"74"}`)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", status, body)
		}
		if strings.Contains(body, "heatJSON") {
			t.Fatalf("internal name in body: %s", body)
		}
		assertCommand(t, apiOutput(t, body), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "ON",
			"hmod": "HEAT",
			"hmax": "2965",
		})
	})
	t.Run("NaN is not a temperature", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/heat?on=true&fahrenheit=NaN&device=purifier", "")
		if status != http.StatusBadRequest || !strings.Contains(body, "outside 1°C to 37°C") {
			t.Fatalf("status = %d, body = %s", status, body)
		}
		if strings.Contains(body, "2732") || strings.Contains(body, "hmax") {
			t.Fatalf("NaN produced a command: %s", body)
		}
	})
	t.Run("query and body together", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/heat?on=true", map[string]any{"on": false, "device": "purifier"}, "not both")
	})
	t.Run("unknown query parameter", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/fan?on=true&device=purifier&fast=1", "")
		if status != http.StatusBadRequest || !strings.Contains(body, "unknown parameter") {
			t.Fatalf("status = %d, body = %s", status, body)
		}
	})
	t.Run("speed while off", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/fan", map[string]any{"on": false, "device": "purifier", "speed": 3}, "speed needs the fan on")
	})
	t.Run("angle out of range", func(t *testing.T) {
		assert400(t, http.MethodPost, base+"/v1/rotation", map[string]any{"on": true, "device": "purifier", "high": 400}, "0 to 355")
	})
	t.Run("GET does not change the fan", func(t *testing.T) {
		status, _, _ := apiDo(t, http.MethodGet, base+"/v1/heat?on=true&device=purifier", token, nil)
		if status != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want 405", status)
		}
	})
	t.Run("unknown endpoint", func(t *testing.T) {
		status, _, _ := apiDo(t, http.MethodGet, base+"/v1/nope", token, nil)
		if status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", status)
		}
	})
	t.Run("body too large", func(t *testing.T) {
		status, body := apiRaw(t, http.MethodPost, base+"/v1/heat", strings.Repeat("x", 5000))
		if status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413 (%s)", status, body)
		}
		if !strings.Contains(body, "too large") {
			t.Fatalf("body = %s", body)
		}
	})
}

func TestAPIPathClash(t *testing.T) {
	cmd := exec.Command(bin, "mcp", "--listen", "127.0.0.1:0", "--token", token, "--path", "/v1/mcp")
	cmd.Env = withoutEnv(os.Environ(), "DYSON_TOKEN")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		t.Fatal("mcp started with a path under /v1/")
	}
	if !strings.Contains(stderr.String(), "clashes with the HTTP API") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func apiJSON(t *testing.T, method, url string, body any) (int, string) {
	t.Helper()
	status, _, text := apiDo(t, method, url, token, body)
	return status, text
}

func apiRaw(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := apiRequest(t, method, url, r)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	status, _, text := apiRoundTrip(t, req)
	return status, text
}

func apiDo(t *testing.T, method, url, token string, body any) (int, string, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req := apiRequest(t, method, url, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return apiRoundTrip(t, req)
}

func apiRequest(t *testing.T, method, url string, body io.Reader) *http.Request {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func apiRoundTrip(t *testing.T, req *http.Request) (int, string, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("WWW-Authenticate"), string(b)
}

func apiOutput(t *testing.T, body string) string {
	t.Helper()
	var got struct {
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, body)
	}
	if got.Error != "" {
		t.Fatalf("error: %s", got.Error)
	}
	return got.Output
}
