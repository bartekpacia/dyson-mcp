# dyson-mcp

Control a Dyson Purifier Hot+Cool over MQTT on the local network.

```
go build -o dyson-mcp .
opendyson login
dyson-mcp import
dyson-mcp status
dyson-mcp heat on --fahrenheit 74
dyson-mcp fan on --speed 5
dyson-mcp rotation on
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
fan off turns heat off. Rotation only changes oscillation.

## MCP

`dyson-mcp mcp` listens on `127.0.0.1:8081/mcp`. Every request needs
`Authorization: Bearer TOKEN` (`--token` or `DYSON_TOKEN`, at least 26
characters). Tools: `list_devices`, `get_status`, `set_heat`, `set_fan`,
`set_rotation`.
The same process serves the JSON API below.

```
DYSON_TOKEN=… dyson-mcp mcp
```

`--dry-run` prints the MQTT message and does not connect. Put TLS in front
before exposing the server. The token travels in the clear over plain HTTP.

## HTTP API

Shortcuts cannot speak MCP, so the same server answers a few JSON routes.
The bearer token is the same header.

`127.0.0.1` is only this computer.
An iPhone cannot open it.
Listen on the LAN and put this computer's address in the shortcut:

```
dyson-mcp mcp --listen 0.0.0.0:8081 --token '…'
```

`0.0.0.0` listens on every interface.
To listen only on the home network, bind that address instead,
for example `--listen 192.168.1.20:8081`.
macOS may ask to allow incoming connections.
iOS asks for local network permission on the first request.

```
GET  /v1/devices
GET  /v1/status?device=purifier
POST /v1/heat?on=true&fahrenheit=74
POST /v1/fan?on=true&speed=5
POST /v1/fan?on=off
POST /v1/rotation?on=true
```

`device` is the name or the serial.
Omit it when only one fan is configured.
`on` is true, false, on, or off.
A JSON body replaces the query.
A Shortcuts variable is text, so numbers and `on` may be strings:
`{"on": "true", "fahrenheit": "74"}`.
Do not send both a body and a query.
Heat targets remain 1°C to 37°C.

The call waits until the fan confirms, which can take a few seconds.
Success is `{"output": "…"}`.
A bad command is HTTP 400 and `{"error": "…"}`.
If the fan does not answer, the status is 502.

In Shortcuts, add Get Contents of URL.
Method POST.
Header `Authorization`, value `Bearer YOUR_TOKEN`.
The token is stored in the shortcut.
If Shortcuts syncs through iCloud, the token is copied with it.
This server does not encrypt the token.
On home Wi-Fi, WPA2 or WPA3 still encrypts it between the phone and the access point.
The access point can read it, and so can anyone who can reach the port from the internet.
Put TLS in front before publishing the port.

The phone can open these URLs only while it can reach the computer
(home Wi-Fi, or a tunnel you run yourself).
The Home app will not list this API.
Home discovers accessories with HomeKit, over its own encrypted pairing,
and this server speaks HTTP.
The controls Home could show are the heater and the fan.
A bridge would advertise those, and then Home, Siri, and Shortcuts could use them.
Away from home that needs a HomePod or an Apple TV as the hub.
This server does not speak HomeKit.
