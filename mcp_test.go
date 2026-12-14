package main_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// token is long enough to be accepted (at least 26 characters).
const token = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dyson-mcp-test")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "dyson-mcp")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		os.Stderr.WriteString("build: " + err.Error() + "\n" + string(out))
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

var bin string

func TestMCP(t *testing.T) {
	devices := writeDevices(t, `{
		"purifier": {
			"serial": "ABC-US-EXAMPLE01",
			"topic": "527M",
			"host": "192.168.1.50",
			"password": "secret-password"
		}
	}`)
	url := startMCP(t, devices, []string{"DYSON_TOKEN=from-env-0123456789abcdefghij"},
		"--dry-run", "--devices", devices, "mcp", "--listen", "127.0.0.1:0", "--token", token)

	t.Run("missing token", func(t *testing.T) {
		status, www := mcpStatus(t, url, "")
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
		if !strings.HasPrefix(www, "Bearer") {
			t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", www)
		}
	})
	t.Run("wrong token", func(t *testing.T) {
		if status, _ := mcpStatus(t, url, "Bearer nope"); status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
	})
	t.Run("right token with the wrong scheme", func(t *testing.T) {
		if status, _ := mcpStatus(t, url, "Basic "+token); status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
	})
	t.Run("scheme is case-insensitive", func(t *testing.T) {
		if status, _ := mcpStatus(t, url, "bearer "+token); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
	})
	t.Run("flag overrides environment", func(t *testing.T) {
		if status, _ := mcpStatus(t, url, "Bearer from-env-0123456789abcdefghij"); status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401 (the flag should win over the environment)", status)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session := connectMCP(t, ctx, url, token)

	lt, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range lt.Tools {
		got[tool.Name] = true
	}
	for _, name := range []string{"list_devices", "get_status", "set_heat", "set_fan", "set_rotation"} {
		if !got[name] {
			t.Errorf("missing tool %s (have %v)", name, got)
		}
	}

	t.Run("list devices hides the password", func(t *testing.T) {
		text := callTool(t, ctx, session, "list_devices", nil)
		if text != "purifier ABC-US-EXAMPLE01 527M 192.168.1.50\n" {
			t.Errorf("result = %q", text)
		}
		if strings.Contains(text, "secret-password") {
			t.Errorf("password leaked: %s", text)
		}
	})
	t.Run("heat at 74F", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_heat", map[string]any{"on": true, "fahrenheit": 74})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "ON",
			"hmod": "HEAT",
			"hmax": "2965",
		})
		if strings.Contains(text, "secret-password") {
			t.Errorf("password leaked: %s", text)
		}
	})
	t.Run("heat off", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_heat", map[string]any{"on": false})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"hmod": "OFF",
		})
	})
	t.Run("fan speed", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_fan", map[string]any{"on": true, "speed": 5})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "ON",
			"fnst": "FAN",
			"fnsp": "0005",
		})
	})
	t.Run("fan off clears heat", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_fan", map[string]any{"on": false})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"fpwr": "OFF",
			"hmod": "OFF",
		})
	})
	t.Run("rotation on leaves heat and fan", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_rotation", map[string]any{"on": true})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"oson": "ON",
		})
	})
	t.Run("rotation off", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_rotation", map[string]any{"on": false})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"oson": "OFF",
		})
	})
	t.Run("rotation angles", func(t *testing.T) {
		text := callTool(t, ctx, session, "set_rotation", map[string]any{"on": true, "low": 45, "high": 180})
		assertCommand(t, text, "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
			"oson": "ON",
			"osal": "0045",
			"osau": "0180",
		})
	})
	t.Run("status requests state and sensors", func(t *testing.T) {
		text := callTool(t, ctx, session, "get_status", map[string]any{})
		assertStatusRequests(t, text)
	})

	assertToolError := func(t *testing.T, name string, args map[string]any, want string) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("got success %q, want a tool error containing %q", toolText(res), want)
		}
		if !strings.Contains(toolText(res), want) {
			t.Errorf("tool error %q, want it to contain %q", toolText(res), want)
		}
	}
	t.Run("unknown device", func(t *testing.T) {
		assertToolError(t, "set_heat", map[string]any{"on": true, "device": "kitchen"}, `unknown device "kitchen"`)
	})
	t.Run("temperature too low", func(t *testing.T) {
		assertToolError(t, "set_heat", map[string]any{"on": true, "celsius": 0}, "outside 1°C to 37°C")
	})
	t.Run("both temperature units", func(t *testing.T) {
		assertToolError(t, "set_heat", map[string]any{"on": true, "celsius": 20, "fahrenheit": 70}, "not both")
	})
	t.Run("speed while off", func(t *testing.T) {
		assertToolError(t, "set_fan", map[string]any{"on": false, "speed": 3}, "speed needs the fan on")
	})
	t.Run("angle out of range", func(t *testing.T) {
		assertToolError(t, "set_rotation", map[string]any{"on": true, "low": 356}, "0 to 355")
	})

	t.Run("public host behind a reverse proxy", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "dyson.example"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "list_devices") {
			t.Fatalf("body = %s, want it to list tools", body)
		}
	})
}

func TestMCPRequiresToken(t *testing.T) {
	for name, args := range map[string][]string{
		"missing": {"mcp", "--listen", "127.0.0.1:0"},
		"short":   {"mcp", "--listen", "127.0.0.1:0", "--token", "short"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(bin, args...)
			cmd.Env = withoutEnv(os.Environ(), "DYSON_TOKEN")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err == nil {
				t.Fatal("mcp started without a valid token")
			}
			if !strings.Contains(stderr.String(), "at least 26 characters with --token or DYSON_TOKEN") {
				t.Errorf("stderr = %q, want it to explain the token", stderr.String())
			}
		})
	}
}

func TestImportDryRun(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "opendyson")
	scriptBody := "#!/bin/sh\ncat <<'EOF'\n" +
		"Available devices:\n" +
		"- basedevice:\n" +
		"    name: Living room\n" +
		"    serial: ABC-US-EXAMPLE01\n" +
		"  mqtt:\n" +
		"    password: secret-password\n" +
		"    root_topic: 527M\n" +
		"    address: 192.168.1.50\n" +
		"  iot:\n" +
		"    token_signature: should-not-be-saved\n" +
		"\n" +
		"This is sensitive information.\n" +
		"EOF\n"
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "devices.json")
	cmd := exec.Command(bin, "--dry-run", "--devices", outPath, "import", "--opendyson", script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("import: %v\n%s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "not written") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote %s", outPath)
	}
	if strings.Contains(stdout.String(), "should-not-be-saved") {
		t.Fatalf("cloud credential in output:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), `"password": "secret-password"`) || !strings.Contains(stdout.String(), `"topic": "527M"`) {
		t.Fatalf("stdout = %s", stdout.String())
	}
}

func TestCLIDryRun(t *testing.T) {
	devices := writeDevices(t, `{
		"purifier": {"serial": "ABC-US-EXAMPLE01", "topic": "527M", "password": "secret-password"}
	}`)
	cmd := exec.Command(bin, "--dry-run", "--devices", devices, "heat", "on", "--fahrenheit", "74")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("heat: %v\n%s", err, out)
	}
	assertCommand(t, string(out), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
		"fpwr": "ON",
		"hmod": "HEAT",
		"hmax": "2965",
	})

	cmd = exec.Command(bin, "--dry-run", "--devices", devices, "rotation", "on", "--low", "45", "--high", "180")
	out, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rotation: %v\n%s", err, out)
	}
	assertCommand(t, string(out), "purifier", "527M/ABC-US-EXAMPLE01/command", map[string]string{
		"oson": "ON",
		"osal": "0045",
		"osau": "0180",
	})

	cmd = exec.Command(bin, "--dry-run", "--devices", devices, "rotation", "on", "--low", "400")
	out, err = cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "0 to 355") {
		t.Fatalf("angle 400: err=%v out=%s", err, out)
	}

	cmd = exec.Command(bin, "--devices", devices, "list")
	out, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if string(out) != "purifier ABC-US-EXAMPLE01 527M -\n" {
		t.Fatalf("list = %q", out)
	}
	if strings.Contains(string(out), "secret-password") {
		t.Fatal("password leaked")
	}
}

func writeDevices(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "devices.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func startMCP(t *testing.T, devices string, extraEnv []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(withoutEnv(os.Environ(), "DYSON_TOKEN"), extraEnv...)
	cmd.Dir = filepath.Dir(devices)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})

	buf := make([]byte, 256)
	n, err := stdout.Read(buf)
	line := string(buf[:n])
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if err != nil || !strings.HasPrefix(line, "listening on ") {
		t.Fatalf("server did not start (%v): %q", err, line)
	}
	return strings.TrimPrefix(line, "listening on ")
}

func connectMCP(t *testing.T, ctx context.Context, url, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: &http.Client{Transport: bearerTransport{base: http.DefaultTransport, token: token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func mcpStatus(t *testing.T, url, authorization string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("WWW-Authenticate")
}

func callTool(t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %s", toolText(res))
	}
	return toolText(res)
}

func toolText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

func assertCommand(t *testing.T, text, name, topic string, data map[string]string) {
	t.Helper()
	msg, got := commandParts(t, text)
	head, _, _ := strings.Cut(strings.TrimSuffix(text, "\n"), " {")
	if !strings.HasPrefix(head, name+" ") || !strings.HasSuffix(head, " "+topic) {
		t.Fatalf("line = %q, want name %s and topic %s", text, name, topic)
	}
	if msg["msg"] != "STATE-SET" || msg["mode-reason"] != "LAPP" {
		t.Fatalf("message = %v", msg)
	}
	if msg["time"] == "" {
		t.Fatal("missing time")
	}
	for k, want := range data {
		if got[k] != want {
			t.Errorf("data[%s] = %q, want %q (data %v)", k, got[k], want, got)
		}
	}
	for k, v := range got {
		if _, ok := data[k]; !ok && v != "" {
			t.Errorf("unexpected data[%s] = %q", k, v)
		}
	}
}

func assertStatusRequests(t *testing.T, text string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("status lines = %d, want 2\n%s", len(lines), text)
	}
	msg, data := commandParts(t, lines[0])
	if msg["msg"] != "REQUEST-CURRENT-STATE" || msg["mode-reason"] != "LAPP" || len(data) != 0 {
		t.Fatalf("state request = %v data %v", msg, data)
	}
	msg, data = commandParts(t, lines[1])
	if msg["msg"] != "REQUEST-PRODUCT-ENVIRONMENT-CURRENT-SENSOR-DATA" || msg["mode-reason"] != "LAPP" || len(data) != 0 {
		t.Fatalf("environment request = %v data %v", msg, data)
	}
}

func commandParts(t *testing.T, text string) (map[string]string, map[string]string) {
	t.Helper()
	i := strings.Index(text, "{")
	if i < 0 {
		t.Fatalf("no JSON in %q", text)
	}
	var msg struct {
		Msg        string            `json:"msg"`
		Time       string            `json:"time"`
		ModeReason string            `json:"mode-reason"`
		Data       map[string]string `json:"data"`
	}
	if err := json.Unmarshal([]byte(text[i:]), &msg); err != nil {
		t.Fatalf("json: %v\n%s", err, text)
	}
	return map[string]string{
		"msg":         msg.Msg,
		"time":        msg.Time,
		"mode-reason": msg.ModeReason,
	}, msg.Data
}

func withoutEnv(env []string, keys ...string) []string {
	skip := make(map[string]bool, len(keys))
	for _, k := range keys {
		skip[k] = true
	}
	out := make([]string, 0, len(env))
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		if !skip[k] {
			out = append(out, e)
		}
	}
	return out
}
