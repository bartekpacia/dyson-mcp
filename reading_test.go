package main

import (
	"strings"
	"testing"
	"time"
)

// statePayload and envPayload follow 527 CURRENT-STATE and
// ENVIRONMENTAL-CURRENT-SENSOR-DATA messages captured from this fan family
// (product types 527 and 527E). The serial is not part of the payload.
const statePayload = `{"msg":"CURRENT-STATE","time":"2023-07-05T03:21:07.000Z","mode-reason":"LAPP","state-reason":"MODE","rssi":"-40","channel":"11","fqhp":"90808","fghp":"53408","product-state":{"fpwr":"ON","auto":"ON","oscs":"ON","oson":"ON","nmod":"OFF","rhtm":"ON","fnst":"FAN","ercd":"NONE","wacd":"NONE","nmdv":"0004","fnsp":"AUTO","bril":"0002","corf":"ON","cflr":"INV","hflr":"0056","cflt":"SCOF","hflt":"GCOM","sltm":"OFF","osal":"0180","osau":"0180","ancp":"0090","hmod":"OFF","hmax":"2942","tilt":"OK","hsta":"OFF","psta":"CLNG","fdir":"ON","dial":"OFF"},"scheduler":{"srsc":"0000000000000000","dstv":"0001","tzid":"0001"}}`

const envPayload = `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","time":"2023-07-05T03:21:07.000Z","data":{"tact":"2979","hact":"0049","pm25":"0001","pm10":"0000","va10":"0016","noxl":"0002","p25r":"0001","p10r":"0002","hcho":"0017","hchr":"0043","sltm":"OFF"}}`

func TestFormatReading527(t *testing.T) {
	text := readingOf(t, statePayload, envPayload)
	const want = "" +
		"purifier ABC-US-EXAMPLE01\n" +
		"heat: off, target 21.1°C (69.9°F)\n" +
		"fan: on, FAN, speed AUTO\n" +
		"rotation: on, moving, 180° to 180°, now 90°\n" +
		"room: 24.8°C (76.6°F)\n" +
		"humidity: 49%\n" +
		"air:\n" +
		"  PM2.5: 1 µg/m³ (good)\n" +
		"  PM2.5 high-res: 1 µg/m³ (good)\n" +
		"  PM10: 0 µg/m³ (good)\n" +
		"  PM10 high-res: 2 µg/m³ (good)\n" +
		"  VOC: 1.6 (index, good)\n" +
		"  NO2: 0.2 (index, good)\n" +
		"  formaldehyde: 0.043 mg/m³ (43 µg/m³, good)\n" +
		"  formaldehyde index: 17\n" +
		"device:\n" +
		"  auto: on\n" +
		"  night mode: off\n" +
		"  night mode speed: 4\n" +
		"  continuous monitoring: on\n" +
		"  airflow: front\n" +
		"  heater element: off\n" +
		"  HEPA filter: 56%, GCOM (combined HEPA and carbon)\n" +
		"  carbon filter: not available (INV), SCOF (selective catalytic oxidation)\n" +
		"  sleep timer: off\n" +
		"  error: none\n" +
		"  warning: none\n" +
		"  tilt: ok\n" +
		"  purifier: CLNG\n" +
		"  display: Celsius\n" +
		"  brightness: 2\n" +
		"  set by: MyDyson app (LAPP)\n" +
		"  wifi: -40 dBm, channel 11\n"
	head, raw, ok := strings.Cut(text, "raw:\n")
	if !ok {
		t.Fatalf("no raw section:\n%s", text)
	}
	if head != want {
		t.Fatalf("reading =\n%s\nwant\n%s", head, want)
	}
	for _, line := range []string{
		"product-state.hmod=OFF",
		"product-state.dial=OFF",
		"product-state.hflr=0056",
		"data.tact=2979",
		"data.hchr=0043",
		"data.va10=0016",
		"rssi=-40",
		"scheduler.srsc=0000000000000000",
		"scheduler.tzid=0001",
		`"msg":"CURRENT-STATE"`,
		`"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA"`,
	} {
		if !strings.Contains(raw, line) {
			t.Errorf("raw dump missing %s\n%s", line, raw)
		}
	}
}

func TestAirQualityWithoutFormaldehyde(t *testing.T) {
	// HP04-style sensor message: the same 527 fields, without hcho or hchr.
	text := readingOf(t, `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","time":"2024-07-15T12:24:58.000Z","data":{"tact":"2963","hact":"0054","pm25":"0003","pm10":"0001","va10":"0004","noxl":"0004","p25r":"0003","p10r":"0003","sltm":"OFF"}}`)
	if strings.Contains(text, "formaldehyde") {
		t.Fatalf("invented formaldehyde:\n%s", text)
	}
	for _, line := range []string{
		"room: 23.2°C (73.7°F)",
		"humidity: 54%",
		"  PM2.5: 3 µg/m³ (good)",
		"  PM2.5 high-res: 3 µg/m³ (good)",
		"  PM10: 1 µg/m³ (good)",
		"  PM10 high-res: 3 µg/m³ (good)",
		"  VOC: 0.4 (index, good)",
		"  NO2: 0.4 (index, good)",
		"  sleep timer: off",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("missing %q\n%s", line, text)
		}
	}
}

func TestPoorAirAndSentinels(t *testing.T) {
	text := readingOf(t, `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"tact":"OFF","hact":"INIT","pm25":"0080","pm10":"0080","p25r":"0251","p10r":"FAIL","va10":"0085","noxl":"0092","hcho":"NONE","hchr":"0500","co2r":"0800","pact":"0004","vact":"0007","sltm":"0120"}}`)
	for _, line := range []string{
		"room: not reporting (OFF)",
		"humidity: initializing (INIT)",
		"  PM2.5: 80 µg/m³ (very poor)",
		"  PM2.5 high-res: 251 µg/m³ (severe)",
		"  PM10: 80 µg/m³ (poor)",
		"  PM10 high-res: fault (FAIL)",
		"  dust: 4 (0–9)",
		"  VOC: 8.5 (index, poor)",
		"  VOC: 7 (0–9 index, poor)",
		"  NO2: 9.2 (index, very poor)",
		"  formaldehyde: 0.500 mg/m³ (500 µg/m³, very poor)",
		"  formaldehyde index: none (NONE)",
		"  CO2: 800 ppm (moderate)",
		"  sleep timer: 120 min",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("missing %q\n%s", line, text)
		}
	}
}

func TestStateChangeUsesCurrentValue(t *testing.T) {
	payload := `{"msg":"STATE-CHANGE","product-state":{"hmod":["OFF","HEAT"],"fpwr":"ON","hmax":"2965","fnsp":"0005","oson":"ON","oscs":"IDLE","osal":"0045","osau":"0270","ancp":"CUST","ercd":"11E1","fdir":"OFF","corf":"OFF","hsta":"HEAT","nmod":"ON","rhtm":"OFF"}}`
	text := readingOf(t, payload)
	for _, line := range []string{
		"heat: on, target 23.4°C (74.0°F)",
		"fan: on, speed 5",
		"rotation: on, idle, 45° to 270°, now custom",
		"  night mode: on",
		"  continuous monitoring: off",
		"  airflow: back",
		"  heater element: heating",
		"  error: 11E1 (oscillation disabled; press the oscillation button on the remote)",
		"  display: Fahrenheit",
		`["OFF","HEAT"]`,
	} {
		if !strings.Contains(text, line) {
			t.Errorf("missing %q\n%s", line, text)
		}
	}
	if strings.Contains(text, "product-state.hmod=OFF") {
		t.Fatalf("kept the previous heat mode:\n%s", text)
	}
	if !strings.Contains(text, "product-state.hmod=HEAT") {
		t.Fatalf("dropped the current heat mode:\n%s", text)
	}
}

func TestUsageDataDoesNotReplaceSensors(t *testing.T) {
	text := readingOf(t,
		`{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"tact":"2979","hact":"0049","pm25":"0001"}}`,
		`{"msg":"ENVIRONMENTAL-AND-USAGE-DATA","data":{"tact":"0000","pal0":"0010","volm":"0002"}}`,
	)
	if !strings.Contains(text, "room: 24.8°C (76.6°F)") {
		t.Fatalf("usage data replaced the room temperature:\n%s", text)
	}
	if strings.Contains(text, "PM2.5: 0 ") {
		t.Fatalf("usage data replaced PM2.5:\n%s", text)
	}
	for _, line := range []string{"data.pal0=0010", "data.volm=0002", `"msg":"ENVIRONMENTAL-AND-USAGE-DATA"`} {
		if !strings.Contains(text, line) {
			t.Errorf("usage payload hidden, missing %s\n%s", line, text)
		}
	}
}

func TestQualityBands(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"pm25 35", pm25Band(35), "good"},
		{"pm25 36", pm25Band(36), "moderate"},
		{"pm25 53", pm25Band(53), "moderate"},
		{"pm25 54", pm25Band(54), "poor"},
		{"pm25 70", pm25Band(70), "poor"},
		{"pm25 71", pm25Band(71), "very poor"},
		{"pm25 150", pm25Band(150), "very poor"},
		{"pm25 151", pm25Band(151), "extremely poor"},
		{"pm25 250", pm25Band(250), "extremely poor"},
		{"pm25 251", pm25Band(251), "severe"},
		{"pm10 50", pm10Band(50), "good"},
		{"pm10 51", pm10Band(51), "moderate"},
		{"pm10 75", pm10Band(75), "moderate"},
		{"pm10 76", pm10Band(76), "poor"},
		{"pm10 100", pm10Band(100), "poor"},
		{"pm10 101", pm10Band(101), "very poor"},
		{"pm10 350", pm10Band(350), "very poor"},
		{"pm10 351", pm10Band(351), "extremely poor"},
		{"pm10 420", pm10Band(420), "extremely poor"},
		{"pm10 421", pm10Band(421), "severe"},
		{"index 39", indexBand(39), "good"},
		{"index 40", indexBand(40), "moderate"},
		{"index 69", indexBand(69), "moderate"},
		{"index 70", indexBand(70), "poor"},
		{"index 89", indexBand(89), "poor"},
		{"index 90", indexBand(90), "very poor"},
		{"gen1 3", smallIndexBand(3), "good"},
		{"gen1 4", smallIndexBand(4), "moderate"},
		{"gen1 6", smallIndexBand(6), "moderate"},
		{"gen1 7", smallIndexBand(7), "poor"},
		{"gen1 8", smallIndexBand(8), "poor"},
		{"gen1 9", smallIndexBand(9), "very poor"},
		{"hcho 99", hchoBand(99), "good"},
		{"hcho 100", hchoBand(100), "moderate"},
		{"hcho 299", hchoBand(299), "moderate"},
		{"hcho 300", hchoBand(300), "poor"},
		{"hcho 499", hchoBand(499), "poor"},
		{"hcho 500", hchoBand(500), "very poor"},
		{"co2 440", co2Band(440), "good"},
		{"co2 441", co2Band(441), "moderate"},
		{"co2 940", co2Band(940), "moderate"},
		{"co2 941", co2Band(941), "poor"},
		{"co2 3051", co2Band(3051), "severe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("%s = %s, want %s", tc.name, tc.got, tc.want)
			}
		})
	}
}

func TestRotationAngleZero(t *testing.T) {
	at := time.Date(2026, 12, 9, 18, 0, 0, int(123*time.Millisecond), time.UTC)
	zero := 0
	b, err := marshalCommand(msgSet, rotationCommand(false, &zero, nil), at)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"msg":"STATE-SET","time":"2026-12-09T18:00:00.123Z","mode-reason":"LAPP","data":{"oson":"OFF","osal":"0000"}}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func TestFilterHours(t *testing.T) {
	text := readingOf(t, `{"product-state":{"fpwr":"OFF","hmod":"OFF","filf":"1467","hflr":"INV"}}`)
	if !strings.Contains(text, "filter: 1467 h (34% of 4300 h)") {
		t.Fatalf("filter hours:\n%s", text)
	}
	if !strings.Contains(text, "HEPA filter: not available (INV)") {
		t.Fatalf("hepa:\n%s", text)
	}
}

func readingOf(t *testing.T, payloads ...string) string {
	t.Helper()
	var obs observation
	for _, payload := range payloads {
		if err := obs.add([]byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	return formatReading("purifier", "ABC-US-EXAMPLE01", obs)
}
