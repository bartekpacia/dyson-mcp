# dyson-mcp

Control a Dyson Purifier Hot+Cool over MQTT on the local network.

```
go build -o dyson-mcp .
opendyson login
dyson-mcp import
dyson-mcp status
dyson-mcp heat on --fahrenheit 74
dyson-mcp fan on --speed 5
```

`import` reads `opendyson devices` and writes `devices.json` (mode 0600).
It keeps the serial, topic, and local MQTT password. It does not copy the
MyDyson token or the cloud credentials. The address comes from
`<serial>.lan` when the fan is on the network. `devices.json` is gitignored.

The server dials that address on port 1883. It does not search for the fan
again. Re-run `import` if the fan gets a new address.

`/etc/dyson-devices.json` is used when that file exists. `--devices` selects
another file.

Heat targets are 1°C to 37°C. Turning heat on turns the fan on. Turning the
fan off turns heat off.

## MCP

`dyson-mcp mcp` listens on `127.0.0.1:8081/mcp`. Every request needs
`Authorization: Bearer TOKEN` (`--token` or `DYSON_TOKEN`, at least 26
characters). Tools: `list_devices`, `get_status`, `set_heat`, `set_fan`.

```
DYSON_TOKEN=… dyson-mcp mcp
```

`--dry-run` prints the MQTT message and does not connect. Put TLS in front
before exposing the server. The token travels in the clear over plain HTTP.
