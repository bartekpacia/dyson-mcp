// Command dyson-mcp controls a Dyson purifier heater over local MQTT.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/urfave/cli/v3"
)

func main() {
	cmd := &cli.Command{
		Name:  "dyson-mcp",
		Usage: "control a Dyson purifier heater on the local network",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "devices",
				Usage: "JSON file of fans (name to serial, topic, host, mqtt password)",
				Value: defaultDevicesPath(),
			},
			&cli.BoolFlag{
				Name:  "dry-run",
				Usage: "print the MQTT message instead of sending it",
			},
			&cli.DurationFlag{
				Name:  "timeout",
				Usage: "give up waiting for the fan after this long",
				Value: 20 * time.Second,
			},
		},
		Commands: []*cli.Command{
			{
				Name:   "list",
				Usage:  "list configured fans",
				Action: listDevices,
			},
			{
				Name:  "status",
				Usage: "read heat, fan, air quality, and the rest of the fan state",
				Flags: []cli.Flag{deviceFlag()},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					cat, err := loadCatalog(cmd.String("devices"))
					if err != nil {
						return err
					}
					text, err := runStatus(ctx, cat, cmd.Bool("dry-run"), cmd.Duration("timeout"), cmd.String("device"))
					fmt.Fprint(cmd.Root().Writer, text)
					return err
				},
			},
			{
				Name:  "heat",
				Usage: "turn the heater on or off",
				Arguments: []cli.Argument{
					&cli.StringArg{Name: "state", UsageText: "on|off", Required: true},
				},
				Flags: []cli.Flag{
					deviceFlag(),
					&cli.StringFlag{Name: "celsius", Usage: "target in °C, from 1 to 37"},
					&cli.StringFlag{Name: "fahrenheit", Usage: "target in °F"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					on, err := parseOnOff(cmd.StringArg("state"))
					if err != nil {
						return err
					}
					celsius, err := parseOptionalFloat(cmd.String("celsius"), "celsius")
					if err != nil {
						return err
					}
					fahrenheit, err := parseOptionalFloat(cmd.String("fahrenheit"), "fahrenheit")
					if err != nil {
						return err
					}
					cat, err := loadCatalog(cmd.String("devices"))
					if err != nil {
						return err
					}
					text, err := runHeat(ctx, cat, cmd.Bool("dry-run"), cmd.Duration("timeout"), heatRequest{
						device:     cmd.String("device"),
						on:         on,
						celsius:    celsius,
						fahrenheit: fahrenheit,
					})
					fmt.Fprint(cmd.Root().Writer, text)
					return err
				},
			},
			{
				Name:  "fan",
				Usage: "turn the fan on or off",
				Arguments: []cli.Argument{
					&cli.StringArg{Name: "state", UsageText: "on|off", Required: true},
				},
				Flags: []cli.Flag{
					deviceFlag(),
					&cli.StringFlag{Name: "speed", Usage: "1 to 10, used with on"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					on, err := parseOnOff(cmd.StringArg("state"))
					if err != nil {
						return err
					}
					speed, err := parseSpeed(cmd.String("speed"))
					if err != nil {
						return err
					}
					cat, err := loadCatalog(cmd.String("devices"))
					if err != nil {
						return err
					}
					text, err := runFan(ctx, cat, cmd.Bool("dry-run"), cmd.Duration("timeout"), fanRequest{
						device: cmd.String("device"),
						on:     on,
						speed:  speed,
					})
					fmt.Fprint(cmd.Root().Writer, text)
					return err
				},
			},
			{
				Name:  "rotation",
				Usage: "turn oscillation on or off",
				Arguments: []cli.Argument{
					&cli.StringArg{Name: "state", UsageText: "on|off", Required: true},
				},
				Flags: []cli.Flag{
					deviceFlag(),
					&cli.StringFlag{Name: "low", Usage: "lower angle in degrees, 0 to 355"},
					&cli.StringFlag{Name: "high", Usage: "upper angle in degrees, 0 to 355"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					on, err := parseOnOff(cmd.StringArg("state"))
					if err != nil {
						return err
					}
					low, err := parseOptionalAngle(cmd.String("low"), "low")
					if err != nil {
						return err
					}
					high, err := parseOptionalAngle(cmd.String("high"), "high")
					if err != nil {
						return err
					}
					cat, err := loadCatalog(cmd.String("devices"))
					if err != nil {
						return err
					}
					text, err := runRotation(ctx, cat, cmd.Bool("dry-run"), cmd.Duration("timeout"), rotationRequest{
						device: cmd.String("device"),
						on:     on,
						low:    low,
						high:   high,
					})
					fmt.Fprint(cmd.Root().Writer, text)
					return err
				},
			},
			{
				Name:  "import",
				Usage: "write devices.json from `opendyson devices`",
				Description: "Requires a completed `opendyson login`. Copies the local MQTT serial,\n" +
					"topic, address, and password. Does not copy the MyDyson API token or cloud credentials.",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "opendyson",
						Usage: "opendyson binary",
						Value: "opendyson",
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					text, err := importFromOpendyson(ctx, cmd.String("opendyson"), cmd.String("devices"), cmd.Bool("dry-run"), cmd.Root().ErrWriter)
					fmt.Fprint(cmd.Root().Writer, text)
					return err
				},
			},
			{
				Name:  "mcp",
				Usage: "serve MCP and a JSON API that control the fan",
				Description: "Listens for MCP clients at http://LISTEN/PATH, default http://127.0.0.1:8081/mcp.\n" +
					"The same port serves a JSON API under /v1/ for the Shortcuts app.\n" +
					"Every request needs the header \"Authorization: Bearer TOKEN\";\n" +
					"set the token with --token or DYSON_TOKEN.\n\n" +
					"The default listen address is only this computer.\n" +
					"An iPhone cannot open 127.0.0.1. To use Shortcuts on the LAN,\n" +
					"pass --listen 0.0.0.0:8081 and use this computer's LAN address in the shortcut.\n\n" +
					"The process has to be on the same network as the fan.\n" +
					"Put a TLS reverse proxy in front of it before exposing it on the internet;\n" +
					"over plain HTTP the token would travel in the clear.",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "listen",
						Usage: "address to listen on",
						Value: "127.0.0.1:8081",
					},
					&cli.StringFlag{
						Name:  "path",
						Usage: "URL path of the MCP endpoint",
						Value: "/mcp",
					},
					&cli.StringFlag{
						Name:    "token",
						Usage:   "secret that clients send as \"Authorization: Bearer TOKEN\" (at least 26 characters)",
						Sources: cli.EnvVars("DYSON_TOKEN"),
					},
				},
				Action: serveMCP,
			},
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := cmd.Run(ctx, os.Args)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dyson-mcp:", err)
		os.Exit(1)
	}
}

func listDevices(_ context.Context, cmd *cli.Command) error {
	cat, err := loadCatalog(cmd.String("devices"))
	if err != nil {
		return err
	}
	fmt.Fprint(cmd.Root().Writer, formatDevices(cat))
	return nil
}

func deviceFlag() *cli.StringFlag {
	return &cli.StringFlag{
		Name:  "device",
		Usage: "device name or serial; omit when only one is configured",
	}
}

func parseOnOff(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("want on or off, not %q", s)
	}
}

func parseOptionalFloat(s, name string) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid %s %q", name, s)
	}
	return &v, nil
}

func parseOptionalAngle(s, name string) (*int, error) {
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 355 {
		return nil, fmt.Errorf("invalid %s %q (want 0 to 355 degrees)", name, s)
	}
	return &n, nil
}

func parseSpeed(s string) (*int, error) {
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 10 {
		return nil, fmt.Errorf("invalid speed %q (want 1 to 10)", s)
	}
	return &n, nil
}
