package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urfave/cli/v3"
)

// minTokenLen is the shortest accepted token.
// It is the length of crypto/rand.Text, which carries 128 bits of randomness.
const minTokenLen = 26

// serveMCP serves an MCP endpoint that controls the fan.
// It returns when ctx is canceled (interrupt or SIGTERM).
func serveMCP(ctx context.Context, cmd *cli.Command) error {
	token := cmd.String("token")
	if len(token) < minTokenLen {
		return fmt.Errorf("set a token of at least %d characters with --token or DYSON_TOKEN, e.g. DYSON_TOKEN=%s",
			minTokenLen, rand.Text())
	}
	path := cmd.String("path")
	if path == "" || !strings.HasPrefix(path, "/") || strings.Contains(path, "?") {
		return fmt.Errorf("invalid path %q (want an absolute path like /mcp)", path)
	}
	if path == "/v1" || strings.HasPrefix(path, "/v1/") {
		return fmt.Errorf("path %q clashes with the HTTP API at /v1/", path)
	}
	cat, err := loadCatalog(cmd.String("devices"))
	if err != nil {
		return err
	}

	server := newMCPServer(cat, cmd.Bool("dry-run"), cmd.Duration("timeout"))
	var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true, // old clients and the 2026-07-28 transport
		JSONResponse:               true,
		DisableLocalhostProtection: true, // a reverse proxy forwards a public Host
	})

	mux := http.NewServeMux()
	mux.Handle(path, requireBearer(token, handler))
	mux.Handle("/v1/", requireBearer(token, newAPI(cat, cmd.Bool("dry-run"), cmd.Duration("timeout"))))
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ln, err := net.Listen("tcp", cmd.String("listen"))
	if err != nil {
		return err
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	fmt.Fprintf(cmd.Root().Writer, "listening on http://%s%s\n", ln.Addr(), path)
	fmt.Fprintf(cmd.Root().Writer, "api on http://%s/v1/\n", ln.Addr())
	if host, _, err := net.SplitHostPort(ln.Addr().String()); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
			fmt.Fprintf(cmd.Root().Writer, "the phone cannot use %s; put this computer's LAN address in the shortcut\n", host)
		}
	}

	select {
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(shut); err != nil {
			return err
		}
		<-errc
		return nil
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func requireBearer(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="dyson"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type deviceInput struct {
	Device string `json:"device,omitempty" jsonschema:"device name or serial. Omit when only one device is configured. Use \"all\" for every device."`
}

type heatInput struct {
	Device     string   `json:"device,omitempty" jsonschema:"device name or serial. Omit when only one device is configured."`
	On         *bool    `json:"on" jsonschema:"true turns the heater on (and the fan, if it was off). false turns the heater off and leaves the fan as it is."`
	Celsius    *float64 `json:"celsius,omitempty" jsonschema:"target in °C, from 1 to 37. Omit to keep the current target."`
	Fahrenheit *float64 `json:"fahrenheit,omitempty" jsonschema:"target in °F. Omit to keep the current target. Do not send both celsius and fahrenheit."`
}

type fanInput struct {
	Device string `json:"device,omitempty" jsonschema:"device name or serial. Omit when only one device is configured."`
	On     *bool  `json:"on" jsonschema:"true turns the fan on. false turns the fan off and the heater off."`
	Speed  *int   `json:"speed,omitempty" jsonschema:"speed from 1 to 10, used when turning the fan on."`
}

type rotationInput struct {
	Device string `json:"device,omitempty" jsonschema:"device name or serial. Omit when only one device is configured."`
	On     *bool  `json:"on" jsonschema:"true turns oscillation on. false turns it off. Heat and fan power stay as they are."`
	Low    *int   `json:"low,omitempty" jsonschema:"lower oscillation angle in degrees, from 0 to 355. Omit to leave the current angle."`
	High   *int   `json:"high,omitempty" jsonschema:"upper oscillation angle in degrees, from 0 to 355. Omit to leave the current angle."`
}

type mcpTools struct {
	cat     catalog
	dry     bool
	timeout time.Duration
}

func newMCPServer(cat catalog, dry bool, timeout time.Duration) *mcp.Server {
	t := &mcpTools{cat: cat, dry: dry, timeout: timeout}
	server := mcp.NewServer(&mcp.Implementation{Name: "dyson-mcp", Version: "0"}, &mcp.ServerOptions{
		Instructions: fmt.Sprintf(
			"Controls a Dyson purifier heater over MQTT on the local network. Devices: %s. "+
				"Heat targets are 1°C to 37°C; fahrenheit is accepted too. "+
				"get_status reads heat, fan, oscillation, room temperature, humidity, air quality "+
				"(PM2.5, PM10, VOC, NO2, and formaldehyde when the fan sends it), filter life, "+
				"errors, and a raw dump of every MQTT field. "+
				"Temperatures are decoded from deci-kelvin. PM is µg/m³. VOC and NO2 are a 0–10 index. "+
				"Formaldehyde is mg/m³ when hchr is present. PM, VOC, NO2, and formaldehyde use the Dyson app bands. "+
				"set_rotation turns oscillation on or off and can set the lower and upper angles in degrees (0 to 355). "+
				"It leaves heat and fan power unchanged. "+
				"Omit device when only one is configured. "+
				"list_devices does not touch the fan. The other tools talk to it on the LAN.",
			cat.names(),
		),
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_devices",
		Description: "List configured fans. Does not connect or show the MQTT password.",
	}, t.listDevices)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_status",
		Description: "Read the fan's full state and air quality: heat, fan, oscillation and angles, temperatures, humidity, PM2.5, PM10, VOC, NO2, formaldehyde when reported, filter life, sleep timer, errors, and every other MQTT field. Includes a raw dump. Values are decoded (units, and OFF/INIT sentinels).",
	}, t.getStatus)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "set_heat",
		Description: "Turn the heater on or off, and optionally set the target temperature.",
	}, t.setHeat)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "set_fan",
		Description: "Turn the fan on or off, and optionally set its speed from 1 to 10. Off also turns the heater off.",
	}, t.setFan)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "set_rotation",
		Description: "Turn oscillation on or off, and optionally set the lower and upper angles in degrees (0 to 355). Does not change heat or fan power.",
	}, t.setRotation)
	return server
}

func (t *mcpTools) listDevices(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
	return textResult(formatDevices(t.cat)), nil, nil
}

func (t *mcpTools) getStatus(ctx context.Context, _ *mcp.CallToolRequest, in deviceInput) (*mcp.CallToolResult, any, error) {
	return toolOutcome(runStatus(ctx, t.cat, t.dry, t.timeout, in.Device))
}

func (t *mcpTools) setHeat(ctx context.Context, _ *mcp.CallToolRequest, in heatInput) (*mcp.CallToolResult, any, error) {
	if in.On == nil {
		return nil, nil, fmt.Errorf("set on to true or false")
	}
	return toolOutcome(runHeat(ctx, t.cat, t.dry, t.timeout, heatRequest{
		device:     in.Device,
		on:         *in.On,
		celsius:    in.Celsius,
		fahrenheit: in.Fahrenheit,
	}))
}

func (t *mcpTools) setFan(ctx context.Context, _ *mcp.CallToolRequest, in fanInput) (*mcp.CallToolResult, any, error) {
	if in.On == nil {
		return nil, nil, fmt.Errorf("set on to true or false")
	}
	return toolOutcome(runFan(ctx, t.cat, t.dry, t.timeout, fanRequest{
		device: in.Device,
		on:     *in.On,
		speed:  in.Speed,
	}))
}

func (t *mcpTools) setRotation(ctx context.Context, _ *mcp.CallToolRequest, in rotationInput) (*mcp.CallToolResult, any, error) {
	if in.On == nil {
		return nil, nil, fmt.Errorf("set on to true or false")
	}
	return toolOutcome(runRotation(ctx, t.cat, t.dry, t.timeout, rotationRequest{
		device: in.Device,
		on:     *in.On,
		low:    in.Low,
		high:   in.High,
	}))
}

func toolOutcome(text string, err error) (*mcp.CallToolResult, any, error) {
	if err != nil && text == "" {
		return nil, nil, err
	}
	res := textResult(text)
	if err != nil {
		res.IsError = true
		res.Content = append(res.Content, &mcp.TextContent{Text: err.Error() + "\n"})
	}
	return res, nil, nil
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func formatDevices(cat catalog) string {
	var b strings.Builder
	for _, d := range cat.devices {
		host := d.host
		if host == "" {
			host = "-"
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", d.name, d.serial, d.topic, host)
	}
	return b.String()
}
