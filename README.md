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
fan off turns heat off. Rotation changes oscillation only: on or off, and
optionally the lower and upper angles in degrees.

```
dyson-mcp rotation on --low 45 --high 180
```

## MCP

`dyson-mcp mcp` listens on `127.0.0.1:8081/mcp`. Every request needs
`Authorization: Bearer TOKEN` (`--token` or `DYSON_TOKEN`, at least 26
characters). Tools: `list_devices`, `get_status`, `set_heat`, `set_fan`,
`set_rotation`.
`get_status` asks the fan for `REQUEST-CURRENT-STATE` and
`REQUEST-PRODUCT-ENVIRONMENT-CURRENT-SENSOR-DATA`, then prints the reading
described below. `set_rotation` takes optional `low` and `high` angles,
whole degrees from 0 to 355. Omit an angle to leave it.
The same process serves the JSON API below.

```
DYSON_TOKEN=… dyson-mcp mcp
```

`--dry-run` prints the MQTT message and does not connect. Put TLS in front
before exposing the server. The token travels in the clear over plain HTTP.

## Readings

`get_status`, `dyson-mcp status`, and `GET /v1/status` print the same text.
The first lines are heat, fan, rotation, room temperature, and humidity.
Air quality, the rest of the device state, and a raw dump follow. A field
the fan did not send is left out. Formaldehyde is one of those: an HP1
(527M) sends `hcho` and `hchr` only when that unit has the sensor.

Values come from the 527 `CURRENT-STATE` / `STATE-CHANGE` `product-state`
and from `ENVIRONMENTAL-CURRENT-SENSOR-DATA` `data`. A `[previous, current]`
pair uses the current value. `OFF`, `INIT`, `FAIL`, `NONE`, and `INV` are
sentinels, not numbers. The raw section lists every key (the latest value)
and then each MQTT message on one line, so nothing in those messages is
dropped. `ENVIRONMENTAL-AND-USAGE-DATA` is kept in the raw dump and is not
allowed to replace the live sensors.

| Reading | Key | Value |
| --- | --- | --- |
| Room and heat target | `tact`, `hmax` | Deci-kelvin (K×10). 2965 is 23.4°C (74.0°F). |
| Humidity | `hact` | Percent. |
| PM2.5, PM10 | `pm25`, `pm10` | µg/m³, the figure the MyDyson app shows. The app's range tops out at 149. |
| PM2.5, PM10 high-res | `p25r`, `p10r` | µg/m³, the wider-range reading (up to 999). |
| VOC, NO2 | `va10`, `noxl` | Index 0–10. The fan omits the decimal: 0016 is 1.6. |
| Older dust and VOC | `pact`, `vact` | Index 0–9, already a whole number. Not divided. |
| Formaldehyde | `hchr` | mg/m³ on the fan's display, which is `hchr`/1000. The integer is also µg/m³: 0043 is 0.043 mg/m³ (43 µg/m³). |
| Formaldehyde index | `hcho` | 0–99 index from the same message. Not a concentration. |
| CO2 | `co2r` | ppm, when a fan sends it. The HP1 does not. |
| Fan | `fpwr`, `fnst`, `fnsp`, `auto` | Power, state (`FAN`), speed `0001`–`0010` or `AUTO`, and auto mode. |
| Night mode | `nmod`, `nmdv` | On or off, and the night-mode speed the fan reports (`0004` is 4). |
| Oscillation | `oson`, `oscs`, `osal`, `osau`, `ancp` | On or off; moving, stopped, or idle; lower angle, upper angle, and current angle in degrees. `CUST` is a custom angle. |
| Airflow | `fdir` | `ON` is front, `OFF` is back. |
| Focus | `ffoc` | `ON` or `OFF`, as sent. |
| Heat | `hmod`, `hsta`, `hmax` | Mode `HEAT` or `OFF`, whether the element is heating, and the target. |
| HEPA and carbon filters | `hflr`, `cflr`, `hflt`, `cflt` | Life in percent. `INV` means the fan is not reporting a life, which is normal for the catalytic filter. Types: `GCOM` combined HEPA and carbon, `GHEP` HEPA, `CARF` carbon, `SCOF` selective catalytic oxidation. |
| Older filter life | `filf` | Hours. The percent is that number divided by 4300 h, Dyson's estimated life for this filter. |
| Monitoring | `rhtm` | Continuous monitoring: sensors keep reporting while the fan is idle. |
| Sleep timer | `sltm` | Minutes still to run, or off. |
| Error and warning | `ercd`, `wacd` | `NONE` is none. `11E1` means oscillation was disabled; press the oscillation button on the remote. Other codes are printed as sent. |
| Tilt | `tilt` | `OK`, or the code the fan sent. |
| Purifier state | `psta` | Printed as sent. `OFF` is off and `INIT` is initializing. A running 527 sends `CLNG` during ordinary use. |
| Display | `corf`, `bril` | `corf` `ON` is Celsius on the fan's own screen, `OFF` is Fahrenheit. `bril` is the brightness level. |
| Who changed it | `mode-reason` | `LAPP` MyDyson app, `PRC` remote, `LSCH` schedule, `PUI` the buttons on the fan. |
| Wi-Fi | `rssi`, `channel` | Signal in dBm, and the channel. |

Angles passed to `set_rotation` are sent as `osal` and `osau`, zero-padded,
same as the fan reports them. 0 to 355 is accepted. The fan's usual range
is 5 to 355. The two numbers are sent as given.

Quality words use the Dyson app's cuts. "Moderate" is the app's Medium,
"poor" is Bad, "very poor" is very Bad, "extremely poor" is extremely Bad,
and "severe" is the app's top band, worrying. VOC and NO2 use the app's
0–10 index cuts on the raw value, before the decimal is put back. Sources
for the scales and the cuts: the Dyson app's sensor bounds, comparison of
MQTT values with the MyDyson app and the fan display (ha-dyson issues 4 and
140), and the app cuts recorded in ioBroker.dysonairpurifier and the PH05
tables in hass-dyson.

| Reading | Good | Moderate | Poor | Very poor | Extremely poor | Severe |
| --- | --- | --- | --- | --- | --- | --- |
| PM2.5 µg/m³ | 0–35 | 36–53 | 54–70 | 71–150 | 151–250 | 251 and above |
| PM10 µg/m³ | 0–50 | 51–75 | 76–100 | 101–350 | 351–420 | 421 and above |
| VOC and NO2, raw `va10` / `noxl` | 0–39 (index below 4) | 40–69 | 70–89 | 90 and above | | |
| Formaldehyde mg/m³ | below 0.100 | 0.100–0.299 | 0.300–0.499 | 0.500 and above | | |

The older 0–9 VOC index (`vact`) uses the same spoken cuts on the whole
number: 0–3 good, 4–6 moderate, 7–8 poor, 9 very poor. Dust (`pact`) is
shown as the 0–9 number without a band. CO2, when present, uses indoor
comfort bands rather than a Dyson scale: 0–440 ppm good, 441–940 moderate,
941–1240 poor, 1241–1540 very poor, 1541–3050 extremely poor, and above
that severe.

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
POST /v1/rotation?on=true&low=45&high=180
```

`device` is the name or the serial.
Omit it when only one fan is configured.
`on` is true, false, on, or off.
A JSON body replaces the query.
A Shortcuts variable is text, so numbers and `on` may be strings:
`{"on": "true", "fahrenheit": "74"}`.
Do not send both a body and a query.
Heat targets remain 1°C to 37°C.
Rotation angles are whole degrees from 0 to 355.
`GET /v1/status` is the same reading as `get_status`, including air quality
and the raw field dump.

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
