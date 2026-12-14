package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Environmental and state values for a 527 (HP1 / Purifier Hot+Cool and the
// same-generation Hot+Cool fans). Field names and scales are from the fan's
// MQTT messages, the Dyson app's sensor bounds, and captures compared with
// the MyDyson app and the fan's own display:
//
//   - tact, hmax: deci-kelvin (K×10). OFF and INIT are not temperatures.
//   - hact: relative humidity, percent.
//   - pm25, pm10, p25r, p10r: µg/m³. pm25/pm10 are the figures the app shows
//     (the app caps them at 149). p25r/p10r are the high-resolution readings
//     (up to 999).
//   - va10, noxl: a 0–10 index with the decimal removed, so 0016 is 1.6.
//     vact and pact are the older 0–9 indexes and are not divided.
//   - hchr: formaldehyde in thousandths of mg/m³ (hchr/1000 is the LCD value,
//     and the integer is also µg/m³). hcho is a separate 0–99 index.
//   - co2r, when a fan sends it: ppm.
//
// Quality words use the Dyson app cuts (good, Medium, Bad, very Bad,
// extremely Bad, worrying), renamed here to good, moderate, poor, very poor,
// extremely poor, and severe. VOC and NO2 share the app's 0–10 index cuts.
// CO2 uses indoor comfort bands, not a Dyson scale. The README lists the numbers.

const msgUsage = "ENVIRONMENTAL-AND-USAGE-DATA"

// observation is everything collected from the fan for one read or command.
// state and env are the current scalar values. meta is the envelope
// (rssi, channel, mode-reason, and so on). raw is each MQTT payload, unchanged.
type observation struct {
	state map[string]string
	env   map[string]string
	meta  map[string]string
	raw   []string
}

func (o *observation) add(payload []byte) error {
	payload = bytesTrim(payload)
	var root map[string]json.RawMessage
	if err := json.Unmarshal(payload, &root); err != nil || len(root) == 0 {
		return fmt.Errorf("fan message has no state")
	}
	if o.state == nil {
		o.state = map[string]string{}
		o.env = map[string]string{}
		o.meta = map[string]string{}
	}
	msg, _ := fieldValue(root["msg"])
	for key, raw := range root {
		switch key {
		case "product-state":
			mergeObject(o.state, raw)
		case "data":
			// Hourly usage histograms reuse "data" and must not replace the
			// live sensor reading.
			if msg == msgUsage {
				continue
			}
			mergeObject(o.env, raw)
		default:
			if v, ok := fieldValue(raw); ok {
				o.meta[key] = v
			}
		}
	}
	o.raw = append(o.raw, string(payload))
	return nil
}

func bytesTrim(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func mergeObject(dst map[string]string, raw json.RawMessage) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return
	}
	takeFields(dst, obj)
}

func (o observation) merged() map[string]string {
	m := make(map[string]string, len(o.state)+len(o.env))
	for k, v := range o.state {
		m[k] = v
	}
	for k, v := range o.env {
		m[k] = v
	}
	return m
}

func formatReading(name, serial string, o observation) string {
	f := o.merged()
	var b strings.Builder
	b.WriteString(formatStatus(name, serial, f))
	writeAir(&b, f)
	writeDevice(&b, f, o.meta)
	writeRaw(&b, o)
	return b.String()
}

func writeAir(b *strings.Builder, f map[string]string) {
	var lines []string
	if s, ok := formatPM(f, "pm25", "PM2.5", pm25Band); ok {
		lines = append(lines, s)
	}
	if s, ok := formatPM(f, "p25r", "PM2.5 high-res", pm25Band); ok {
		lines = append(lines, s)
	}
	if s, ok := formatPM(f, "pm10", "PM10", pm10Band); ok {
		lines = append(lines, s)
	}
	if s, ok := formatPM(f, "p10r", "PM10 high-res", pm10Band); ok {
		lines = append(lines, s)
	}
	if s, ok := formatDust(f["pact"]); ok {
		lines = append(lines, s)
	}
	if s, ok := formatAppIndex(f, "va10", "VOC"); ok {
		lines = append(lines, s)
	}
	if s, ok := formatGen1Index(f, "vact", "VOC"); ok {
		lines = append(lines, s)
	}
	if s, ok := formatAppIndex(f, "noxl", "NO2"); ok {
		lines = append(lines, s)
	}
	if s, ok := formatFormaldehyde(f["hchr"]); ok {
		lines = append(lines, s)
	}
	if s, ok := formatFormaldehydeIndex(f["hcho"]); ok {
		lines = append(lines, s)
	}
	if s, ok := formatCO2(f); ok {
		lines = append(lines, s)
	}
	writeSection(b, "air", lines)
}

func writeDevice(b *strings.Builder, f, meta map[string]string) {
	var lines []string
	if raw, ok := f["auto"]; ok {
		lines = append(lines, onOffLine("auto", raw))
	}
	if raw, ok := f["nmod"]; ok {
		lines = append(lines, onOffLine("night mode", raw))
	}
	if raw, ok := f["nmdv"]; ok {
		lines = append(lines, numberLine("night mode speed", raw))
	}
	if raw, ok := f["rhtm"]; ok {
		lines = append(lines, onOffLine("continuous monitoring", raw))
	}
	if raw, ok := f["fdir"]; ok {
		lines = append(lines, airflowLine(raw))
	}
	if raw, ok := f["ffoc"]; ok {
		lines = append(lines, onOffLine("focus", raw))
	}
	if raw, ok := f["fmod"]; ok {
		lines = append(lines, "fan mode: "+raw)
	}
	if raw, ok := f["hsta"]; ok {
		lines = append(lines, "heater element: "+heatElement(raw))
	}
	if s, ok := formatFilter("HEPA filter", f, "hflr", "hflt"); ok {
		lines = append(lines, s)
	}
	if s, ok := formatFilter("carbon filter", f, "cflr", "cflt"); ok {
		lines = append(lines, s)
	}
	if raw, ok := f["filf"]; ok {
		lines = append(lines, filterHours(raw))
	}
	if raw, ok := f["sltm"]; ok {
		lines = append(lines, "sleep timer: "+sleepTimer(raw))
	}
	if raw, ok := f["ercd"]; ok {
		lines = append(lines, "error: "+errorText(raw))
	}
	if raw, ok := f["wacd"]; ok {
		lines = append(lines, "warning: "+warningText(raw))
	}
	if raw, ok := f["tilt"]; ok {
		lines = append(lines, "tilt: "+tiltText(raw))
	}
	if raw, ok := f["psta"]; ok {
		lines = append(lines, "purifier: "+purifierText(raw))
	}
	if raw, ok := f["corf"]; ok {
		lines = append(lines, "display: "+displayUnit(raw))
	}
	if raw, ok := f["bril"]; ok {
		lines = append(lines, numberLine("brightness", raw))
	}
	if raw, ok := f["qtar"]; ok {
		lines = append(lines, numberLine("quality target", raw))
	}
	if meta != nil {
		if raw, ok := meta["mode-reason"]; ok {
			lines = append(lines, "set by: "+formatModeReason(raw))
		}
		if s, ok := wifiLine(meta); ok {
			lines = append(lines, s)
		}
	}
	writeSection(b, "device", lines)
}

func writeSection(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	b.WriteString(title)
	b.WriteString(":\n")
	for _, line := range lines {
		b.WriteString("  ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
}

func writeRaw(b *strings.Builder, o observation) {
	if len(o.raw) == 0 {
		return
	}
	flat := map[string]string{}
	for _, payload := range o.raw {
		flattenInto(flat, payload)
	}
	keys := make([]string, 0, len(flat))
	for key := range flat {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	b.WriteString("raw:\n")
	for _, key := range keys {
		fmt.Fprintf(b, "  %s=%s\n", key, flat[key])
	}
	for _, payload := range o.raw {
		b.WriteString("  ")
		b.WriteString(compactJSON(payload))
		b.WriteByte('\n')
	}
}

func flattenInto(dst map[string]string, payload string) {
	var root map[string]json.RawMessage
	if json.Unmarshal([]byte(payload), &root) != nil {
		return
	}
	for key, raw := range root {
		flattenValue(dst, key, raw)
	}
}

func flattenValue(dst map[string]string, path string, raw json.RawMessage) {
	if v, ok := fieldValue(raw); ok {
		dst[path] = v
		return
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		if len(obj) == 0 {
			dst[path] = "{}"
			return
		}
		for key, child := range obj {
			flattenValue(dst, path+"."+key, child)
		}
		return
	}
	dst[path] = strings.TrimSpace(string(raw))
}

func compactJSON(payload string) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(payload)); err != nil {
		return payload
	}
	return buf.String()
}

func formatPM(f map[string]string, key, label string, band func(int) string) (string, bool) {
	raw, ok := f[key]
	if !ok {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return label + ": " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return label + ": " + raw, true
	}
	return fmt.Sprintf("%s: %d µg/m³ (%s)", label, n, band(n)), true
}

func formatDust(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return "dust: " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return "dust: " + raw, true
	}
	return fmt.Sprintf("dust: %d (0–9)", n), true
}

func formatAppIndex(f map[string]string, key, label string) (string, bool) {
	raw, ok := f[key]
	if !ok {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return label + ": " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return label + ": " + raw, true
	}
	return fmt.Sprintf("%s: %s (index, %s)", label, formatTenths(n), indexBand(n)), true
}

func formatGen1Index(f map[string]string, key, label string) (string, bool) {
	raw, ok := f[key]
	if !ok {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return label + ": " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return label + ": " + raw, true
	}
	return fmt.Sprintf("%s: %d (0–9 index, %s)", label, n, smallIndexBand(n)), true
}

func formatFormaldehyde(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return "formaldehyde: " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return "formaldehyde: " + raw, true
	}
	ug := n
	if n < 0 {
		ug = -n
	}
	return fmt.Sprintf("formaldehyde: %d.%03d mg/m³ (%d µg/m³, %s)", n/1000, ug%1000, n, hchoBand(n)), true
}

func formatFormaldehydeIndex(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return "formaldehyde index: " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return "formaldehyde index: " + raw, true
	}
	return fmt.Sprintf("formaldehyde index: %d", n), true
}

func formatCO2(f map[string]string) (string, bool) {
	raw, ok := f["co2r"]
	if !ok {
		raw, ok = f["co2"]
	}
	if !ok {
		return "", false
	}
	if s, ok := sentinelLabel(raw); ok {
		return "CO2: " + s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return "CO2: " + raw, true
	}
	return fmt.Sprintf("CO2: %d ppm (%s)", n, co2Band(n)), true
}

func formatFilter(title string, f map[string]string, lifeKey, typeKey string) (string, bool) {
	life, hasLife := f[lifeKey]
	kind, hasKind := f[typeKey]
	if !hasLife && !hasKind {
		return "", false
	}
	var parts []string
	if hasLife {
		if s, ok := sentinelLabel(life); ok {
			parts = append(parts, s)
		} else if n, ok := atoiOK(life); ok {
			parts = append(parts, fmt.Sprintf("%d%%", n))
		} else {
			parts = append(parts, life)
		}
	}
	if hasKind {
		parts = append(parts, filterTypeName(kind))
	}
	return title + ": " + strings.Join(parts, ", "), true
}

func filterTypeName(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "GCOM":
		return "GCOM (combined HEPA and carbon)"
	case "GHEP":
		return "GHEP (HEPA)"
	case "CARF":
		return "CARF (carbon)"
	case "SCOF":
		return "SCOF (selective catalytic oxidation)"
	case "NONE":
		return "none"
	default:
		return code
	}
}

// filterHours reads filf, the older single-filter life in hours.
// 4300 h is Dyson's estimated life for that filter.
func filterHours(raw string) string {
	if s, ok := sentinelLabel(raw); ok {
		return "filter: " + s
	}
	n, ok := atoiOK(raw)
	if !ok {
		return "filter: " + raw
	}
	return fmt.Sprintf("filter: %d h (%d%% of 4300 h)", n, n*100/4300)
}

func sleepTimer(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OFF":
		return "off"
	case "ON":
		return "on"
	}
	if s, ok := sentinelLabel(raw); ok {
		return s
	}
	n, ok := atoiOK(raw)
	if !ok {
		return raw
	}
	return fmt.Sprintf("%d min", n)
}

func errorText(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "NONE":
		return "none"
	case "11E1":
		return "11E1 (oscillation disabled; press the oscillation button on the remote)"
	default:
		return strings.TrimSpace(raw)
	}
}

func warningText(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "NONE") {
		return "none"
	}
	return strings.TrimSpace(raw)
}

func tiltText(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OK":
		return "ok"
	case "FAIL":
		return "fault (FAIL)"
	default:
		if s, ok := sentinelLabel(raw); ok {
			return s
		}
		return strings.TrimSpace(raw)
	}
}

func purifierText(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OFF":
		return "off"
	case "INIT":
		return "initializing (INIT)"
	case "INV":
		return "not available (INV)"
	case "FAIL":
		return "fault (FAIL)"
	default:
		// CLNG is what a running 527 sends during ordinary use. The letters
		// are not a documented Dyson status name, so the code is shown as sent.
		return strings.TrimSpace(raw)
	}
}

func displayUnit(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ON":
		return "Celsius"
	case "OFF":
		return "Fahrenheit"
	default:
		return strings.TrimSpace(raw)
	}
}

func heatElement(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OFF":
		return "off"
	case "IDLE":
		return "idle"
	case "HEAT", "ACTIVE":
		return "heating"
	case "ON":
		return "on"
	default:
		return strings.TrimSpace(raw)
	}
}

func airflowLine(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ON":
		return "airflow: front"
	case "OFF":
		return "airflow: back"
	default:
		return "airflow: " + strings.TrimSpace(raw)
	}
}

func onOffLine(label, raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ON":
		return label + ": on"
	case "OFF":
		return label + ": off"
	default:
		if s, ok := sentinelLabel(raw); ok {
			return label + ": " + s
		}
		return label + ": " + strings.TrimSpace(raw)
	}
}

func numberLine(label, raw string) string {
	if n, ok := atoiOK(raw); ok {
		return fmt.Sprintf("%s: %d", label, n)
	}
	return label + ": " + strings.TrimSpace(raw)
}

func formatModeReason(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "LAPP":
		return "MyDyson app (LAPP)"
	case "PRC":
		return "remote (PRC)"
	case "LSCH":
		return "schedule (LSCH)"
	case "PUI":
		return "device buttons (PUI)"
	default:
		return strings.TrimSpace(raw)
	}
}

func wifiLine(meta map[string]string) (string, bool) {
	rssi, hasRSSI := meta["rssi"]
	channel, hasChannel := meta["channel"]
	if !hasRSSI && !hasChannel {
		return "", false
	}
	var parts []string
	if hasRSSI {
		rssi = strings.TrimSpace(rssi)
		if _, err := strconv.Atoi(rssi); err == nil {
			rssi += " dBm"
		}
		parts = append(parts, rssi)
	}
	if hasChannel {
		parts = append(parts, "channel "+strings.TrimSpace(channel))
	}
	return "wifi: " + strings.Join(parts, ", "), true
}

func rotationExtra(f map[string]string, turnedOn bool) string {
	var parts []string
	if turnedOn {
		switch strings.ToUpper(strings.TrimSpace(f["oscs"])) {
		case "ON":
			parts = append(parts, "moving")
		case "OFF":
			parts = append(parts, "stopped")
		case "IDLE":
			parts = append(parts, "idle")
		}
	}
	if span := angleSpan(f["osal"], f["osau"]); span != "" {
		parts = append(parts, span)
	}
	if now, ok := formatAngle(f["ancp"]); ok {
		parts = append(parts, "now "+now)
	}
	return strings.Join(parts, ", ")
}

func angleSpan(low, high string) string {
	l, lok := formatAngle(low)
	h, hok := formatAngle(high)
	switch {
	case lok && hok:
		return l + " to " + h
	case lok:
		return "from " + l
	case hok:
		return "to " + h
	default:
		return ""
	}
}

func formatAngle(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.EqualFold(raw, "CUST") {
		return "custom", true
	}
	if s, ok := sentinelLabel(raw); ok {
		return s, true
	}
	n, ok := atoiOK(raw)
	if !ok {
		return raw, true
	}
	return fmt.Sprintf("%d°", n), true
}

func sentinelLabel(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OFF":
		return "not reporting (OFF)", true
	case "INIT":
		return "initializing (INIT)", true
	case "NONE":
		return "none (NONE)", true
	case "INV":
		return "not available (INV)", true
	case "FAIL":
		return "fault (FAIL)", true
	default:
		return "", false
	}
}

func atoiOK(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	return n, err == nil
}

// pm25Band is the Dyson app's PM2.5 scale, in µg/m³.
func pm25Band(v int) string {
	switch {
	case v <= 35:
		return "good"
	case v <= 53:
		return "moderate"
	case v <= 70:
		return "poor"
	case v <= 150:
		return "very poor"
	case v <= 250:
		return "extremely poor"
	default:
		return "severe"
	}
}

// pm10Band is the Dyson app's PM10 scale, in µg/m³.
func pm10Band(v int) string {
	switch {
	case v <= 50:
		return "good"
	case v <= 75:
		return "moderate"
	case v <= 100:
		return "poor"
	case v <= 350:
		return "very poor"
	case v <= 420:
		return "extremely poor"
	default:
		return "severe"
	}
}

// indexBand is the Dyson app's VOC and NO2 scale on the raw 0–99 value
// (the displayed index is that value divided by 10).
func indexBand(v int) string {
	switch {
	case v < 40:
		return "good"
	case v < 70:
		return "moderate"
	case v < 90:
		return "poor"
	default:
		return "very poor"
	}
}

// smallIndexBand is the same app scale on a gen1 0–9 index.
func smallIndexBand(v int) string {
	switch {
	case v <= 3:
		return "good"
	case v <= 6:
		return "moderate"
	case v <= 8:
		return "poor"
	default:
		return "very poor"
	}
}

// hchoBand is the Dyson app's formaldehyde scale. v is hchr, and hchr/1000 is mg/m³.
func hchoBand(v int) string {
	switch {
	case v < 100:
		return "good"
	case v < 300:
		return "moderate"
	case v < 500:
		return "poor"
	default:
		return "very poor"
	}
}

// co2Band is an indoor comfort scale in ppm, not a Dyson app band.
func co2Band(v int) string {
	switch {
	case v <= 440:
		return "good"
	case v <= 940:
		return "moderate"
	case v <= 1240:
		return "poor"
	case v <= 1540:
		return "very poor"
	case v <= 3050:
		return "extremely poor"
	default:
		return "severe"
	}
}
