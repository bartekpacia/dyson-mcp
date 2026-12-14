package main

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
)

func TestTargetHmax(t *testing.T) {
	f := 74.0
	got, err := targetHmax(nil, &f)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2965" {
		t.Fatalf("74°F -> %s, want 2965 (23.4°C)", got)
	}
	c := 23.4
	got, err = targetHmax(&c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2966" {
		t.Fatalf("23.4°C -> %s, want 2966", got)
	}
	if _, err := targetHmax(&c, &f); err == nil {
		t.Fatal("both units were accepted")
	}
	low := 0.0
	if _, err := targetHmax(&low, nil); err == nil {
		t.Fatal("0°C was accepted")
	}
	nan := math.NaN()
	if _, err := targetHmax(&nan, nil); err == nil || !strings.Contains(err.Error(), "outside 1°C to 37°C") {
		t.Fatalf("NaN error = %v", err)
	}
	inf := math.Inf(1)
	if _, err := targetHmax(nil, &inf); err == nil {
		t.Fatal("+Inf was accepted")
	}
	got, err = targetHmax(nil, nil)
	if err != nil || got != "" {
		t.Fatalf("no target = %q, %v", got, err)
	}
}

func TestFormatDeciKelvin(t *testing.T) {
	got, err := formatDeciKelvin("2965")
	if err != nil {
		t.Fatal(err)
	}
	if got != "23.4°C (74.0°F)" {
		t.Fatalf("2965 = %s, want 23.4°C (74.0°F)", got)
	}
	got, err = formatDeciKelvin("2915")
	if err != nil {
		t.Fatal(err)
	}
	if got != "18.4°C (65.0°F)" {
		t.Fatalf("2915 = %s, want 18.4°C (65.0°F)", got)
	}
}

func TestMarshalCommandTime(t *testing.T) {
	at := time.Date(2026, 12, 9, 18, 0, 0, int(123*time.Millisecond), time.UTC)
	b, err := marshalCommand(msgSet, heatCommand(true, "2965"), at)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	want := `{"msg":"STATE-SET","time":"2026-12-09T18:00:00.123Z","mode-reason":"LAPP","data":{"fpwr":"ON","hmod":"HEAT","hmax":"2965"}}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	b, err = marshalCommand(msgSet, rotationCommand(true, nil, nil), at)
	if err != nil {
		t.Fatal(err)
	}
	want = `{"msg":"STATE-SET","time":"2026-12-09T18:00:00.123Z","mode-reason":"LAPP","data":{"oson":"ON"}}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	low, high := 45, 180
	b, err = marshalCommand(msgSet, rotationCommand(true, &low, &high), at)
	if err != nil {
		t.Fatal(err)
	}
	want = `{"msg":"STATE-SET","time":"2026-12-09T18:00:00.123Z","mode-reason":"LAPP","data":{"oson":"ON","osal":"0045","osau":"0180"}}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	b, err = marshalCommand(msgSet, rotationCommand(false, nil, nil), at)
	if err != nil {
		t.Fatal(err)
	}
	want = `{"msg":"STATE-SET","time":"2026-12-09T18:00:00.123Z","mode-reason":"LAPP","data":{"oson":"OFF"}}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func TestParseState(t *testing.T) {
	fields, err := parseState([]byte(`{"msg":"STATE-CHANGE","product-state":{"hmod":["OFF","HEAT"],"hmax":"2965","fpwr":"ON","fnsp":"0005"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if fields["hmod"] != "HEAT" || fields["hmax"] != "2965" || fields["fnsp"] != "0005" {
		t.Fatalf("fields = %v", fields)
	}
	env, err := parseState([]byte(`{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"tact":"2915","hact":"0055"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := formatStatus("purifier", "ABC-US-EXAMPLE01", env)
	if !strings.Contains(got, "room: 18.4°C (65.0°F)") || !strings.Contains(got, "humidity: 55%") {
		t.Fatalf("status = %q", got)
	}
}

func TestCollectStateWaitsForSensor(t *testing.T) {
	ch := make(chan []byte, 2)
	ch <- []byte(`{"product-state":{"hmod":"HEAT","fpwr":"ON","hmax":"2965","fnst":"FAN","fnsp":"0005"}}`)
	go func() {
		time.Sleep(30 * time.Millisecond)
		ch <- []byte(`{"data":{"tact":"2915","hact":"0055"}}`)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	obs, err := collectState(ctx, ch, statusComplete, hasHeatAndFan, 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	fields := obs.merged()
	if fields["tact"] != "2915" || fields["hact"] != "0055" || fields["hmod"] != "HEAT" {
		t.Fatalf("fields = %v", fields)
	}
}

func TestConfirmReadyAngles(t *testing.T) {
	low, high := 45, 180
	ready := confirmReady(rotationCommand(true, &low, &high))
	if !ready(map[string]string{"oson": "ON", "osal": "0045", "osau": "0180"}) {
		t.Fatal("padded angles were rejected")
	}
	if ready(map[string]string{"oson": "ON", "osal": "0045", "osau": "0090"}) {
		t.Fatal("wrong upper angle was accepted")
	}
	if ready(map[string]string{"oson": "OFF", "osal": "0045", "osau": "0180"}) {
		t.Fatal("oscillation off was accepted")
	}
}

func TestCheckAngle(t *testing.T) {
	if err := checkAngle(nil, "low"); err != nil {
		t.Fatal(err)
	}
	n := 355
	if err := checkAngle(&n, "high"); err != nil {
		t.Fatal(err)
	}
	n = 0
	if err := checkAngle(&n, "low"); err != nil {
		t.Fatal(err)
	}
	n = 356
	if err := checkAngle(&n, "low"); err == nil || !strings.Contains(err.Error(), "0 to 355") {
		t.Fatalf("err = %v", err)
	}
	n = -1
	if err := checkAngle(&n, "high"); err == nil {
		t.Fatal("negative angle was accepted")
	}
}

func TestCollectStateReturnsStateWhenSensorIsQuiet(t *testing.T) {
	ch := make(chan []byte, 1)
	ch <- []byte(`{"product-state":{"hmod":"OFF","fpwr":"OFF"}}`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	obs, err := collectState(ctx, ch, statusComplete, hasHeatAndFan, 40*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 30*time.Millisecond {
		t.Fatal("returned before the settle window")
	}
	if _, ok := obs.merged()["tact"]; ok {
		t.Fatal("invented a sensor value")
	}
	if obs.merged()["hmod"] != "OFF" || obs.merged()["fpwr"] != "OFF" {
		t.Fatalf("fields = %v", obs.merged())
	}
}

func TestCommandTopic(t *testing.T) {
	dev := device{name: "purifier", serial: "ABC-US-EXAMPLE01", topic: "527M", password: "secret"}
	if got, want := dev.commandTopic(), "527M/ABC-US-EXAMPLE01/command"; got != want {
		t.Fatalf("topic = %s, want %s", got, want)
	}
}

func TestTalkNeedsHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := talk(ctx, device{name: "purifier", serial: "ABC", topic: "527M", password: "secret"}, [][]byte{[]byte("{}")}, nil, nil, 0)
	if err == nil || !strings.Contains(err.Error(), "no host") {
		t.Fatalf("err = %v", err)
	}
}

func TestTemperatureEnds(t *testing.T) {
	one := 1.0
	got, err := targetHmax(&one, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2742" {
		t.Fatalf("1°C -> %s, want 2742", got)
	}
	top := 37.0
	got, err = targetHmax(&top, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "3102" {
		t.Fatalf("37°C -> %s, want 3102", got)
	}
}
