package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestValueStoreGet(t *testing.T) {
	store := NewValueStore()

	// Nothing received yet.
	if v, ok := store.Get(ValueSource{Topic: "t"}); ok || v != 0 {
		t.Errorf("Get on empty store = (%v, %v), want (0, false)", v, ok)
	}
	if p := store.GetPtr(ValueSource{Topic: "t"}); p != nil {
		t.Errorf("GetPtr on empty store = %v, want nil", *p)
	}

	// Unconfigured source.
	if _, ok := store.Get(ValueSource{}); ok {
		t.Error("Get with no topic should report no data")
	}

	store.set("t", "", 10)
	store.set("t", "power", 20)

	if v, ok := store.Get(ValueSource{Topic: "t", Multiplier: 1}); !ok || v != 10 {
		t.Errorf("Get(plain) = (%v, %v), want (10, true)", v, ok)
	}
	// json_key distinguishes values that share a topic.
	src := ValueSource{Topic: "t", JSONKey: "power", Multiplier: 2}
	if v, ok := store.Get(src); !ok || v != 40 {
		t.Errorf("Get(json_key, multiplier) = (%v, %v), want (40, true)", v, ok)
	}
	if p := store.GetPtr(ValueSource{Topic: "t", JSONKey: "nope"}); p != nil {
		t.Errorf("GetPtr for unknown json_key = %v, want nil", *p)
	}
}

func TestValueStoreSetAppliesMultiplierOnlyOnRead(t *testing.T) {
	store := NewValueStore()
	store.set("t", "", 3)

	// The stored value stays raw; the multiplier is applied per source.
	if v, _ := store.Get(ValueSource{Topic: "t", Multiplier: 1000}); v != 3000 {
		t.Errorf("Get with multiplier = %v, want 3000", v)
	}
	if v, _ := store.Get(ValueSource{Topic: "t", Multiplier: 1}); v != 3 {
		t.Errorf("raw value = %v, want 3", v)
	}
}

func TestValueStoreGetRate(t *testing.T) {
	store := NewValueStore()
	store.set("energy", "", 1000)
	setRateSamples(store, "energy", "", 1000, 1200, 2*time.Hour)

	rate, ok := store.GetRate(ValueSource{Topic: "energy", Multiplier: 1})
	if !ok {
		t.Fatal("GetRate reported no data for a stable sample pair")
	}
	if math.Abs(rate-100) > 1e-9 {
		t.Errorf("GetRate = %v Wh/h, want 100", rate)
	}

	// The multiplier applies to the delta, so kWh -> W needs 1000.
	rate, ok = store.GetRate(ValueSource{Topic: "energy", Multiplier: 1000})
	if !ok || math.Abs(rate-100000) > 1e-9 {
		t.Errorf("GetRate with multiplier = (%v, %v), want (100000, true)", rate, ok)
	}
}

func TestValueStoreGetRateNeedsEnoughTime(t *testing.T) {
	store := NewValueStore()
	store.set("energy", "", 1000)
	setRateSamples(store, "energy", "", 1000, 1100, minRateInterval/2)

	if rate, ok := store.GetRate(ValueSource{Topic: "energy", Multiplier: 1}); ok {
		t.Errorf("GetRate = (%v, true) for samples closer than minRateInterval, want no data", rate)
	}
}

func TestValueStoreGetRateIgnoresCounterResets(t *testing.T) {
	store := NewValueStore()
	store.set("energy", "", 1000)
	setRateSamples(store, "energy", "", 1200, 1000, time.Hour)

	if rate, ok := store.GetRate(ValueSource{Topic: "energy", Multiplier: 1}); ok {
		t.Errorf("GetRate = (%v, true) for a decreasing counter, want no data", rate)
	}
}

func TestValueStoreGetRateMissing(t *testing.T) {
	store := NewValueStore()
	if _, ok := store.GetRate(ValueSource{Topic: "never-seen"}); ok {
		t.Error("GetRate should report no data for an unseen topic")
	}
	if _, ok := store.GetRate(ValueSource{}); ok {
		t.Error("GetRate should report no data for an unconfigured source")
	}
}

func TestExtractValuePlainNumber(t *testing.T) {
	tests := []struct {
		payload string
		want    float64
	}{
		{"230.5", 230.5},
		{"  -12  ", -12},
		{"0", 0},
		{"1e3", 1000},
	}
	for _, tc := range tests {
		got, err := extractValue([]byte(tc.payload), "")
		if err != nil {
			t.Errorf("extractValue(%q): %v", tc.payload, err)
			continue
		}
		if got != tc.want {
			t.Errorf("extractValue(%q) = %v, want %v", tc.payload, got, tc.want)
		}
	}
}

func TestExtractValuePlainNumberErrors(t *testing.T) {
	for _, payload := range []string{"", "abc", `{"power":1}`} {
		if _, err := extractValue([]byte(payload), ""); err == nil {
			t.Errorf("extractValue(%q) should have failed", payload)
		}
	}
}

func TestExtractValueJSON(t *testing.T) {
	payload := []byte(`{"voltage":230.5,"power":"1234","nested":{"energy":42},"text":"nope"}`)

	tests := []struct {
		jsonKey string
		want    float64
	}{
		{"voltage", 230.5},
		{"power", 1234}, // numeric strings are accepted
		{"nested.energy", 42},
	}
	for _, tc := range tests {
		got, err := extractValue(payload, tc.jsonKey)
		if err != nil {
			t.Errorf("extractValue(%q): %v", tc.jsonKey, err)
			continue
		}
		if got != tc.want {
			t.Errorf("extractValue(%q) = %v, want %v", tc.jsonKey, got, tc.want)
		}
	}
}

func TestExtractValueJSONErrors(t *testing.T) {
	tests := []struct {
		payload []byte
		jsonKey string
		wantSub string
	}{
		{[]byte("not json"), "power", "not valid JSON"},
		{[]byte(`{"power":1}`), "missing", "key \"missing\" not found"},
		{[]byte(`{"power":1}`), "power.deep", "is not an object"},
		{[]byte(`{"power":"lots"}`), "power", "is not numeric"},
		{[]byte(`{"power":true}`), "power", "value is not numeric"},
		{[]byte(`[1,2]`), "power", "not an object"},
	}
	for _, tc := range tests {
		_, err := extractValue(tc.payload, tc.jsonKey)
		if err == nil {
			t.Errorf("extractValue(%s, %q) should have failed", tc.payload, tc.jsonKey)
			continue
		}
		if !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("extractValue(%s, %q) error = %q, want it to contain %q", tc.payload, tc.jsonKey, err, tc.wantSub)
		}
	}
}

func TestPtrHelpers(t *testing.T) {
	if got := zeroIfNil(nil); got == nil || *got != 0 {
		t.Errorf("zeroIfNil(nil) = %v, want 0", got)
	}
	if got := zeroIfNil(ptrOf(5)); got == nil || *got != 5 {
		t.Errorf("zeroIfNil(5) = %v, want 5", got)
	}

	if got := sumPtr(nil, nil); got != nil {
		t.Errorf("sumPtr(all nil) = %v, want nil", *got)
	}
	if got := sumPtr(ptrOf(1), nil, ptrOf(2)); got == nil || *got != 3 {
		t.Errorf("sumPtr(1, nil, 2) = %v, want 3", got)
	}

	if got := avgPtr(nil, nil); got != nil {
		t.Errorf("avgPtr(all nil) = %v, want nil", *got)
	}
	if got := avgPtr(ptrOf(2), nil, ptrOf(4)); got == nil || *got != 3 {
		t.Errorf("avgPtr(2, nil, 4) = %v, want 3", got)
	}

	if got := lineToLine(nil, nil); got != nil {
		t.Errorf("lineToLine(nil, nil) = %v, want nil", *got)
	}
	if got := lineToLine(ptrOf(230), ptrOf(230)); got == nil || math.Abs(*got-230*sqrt3) > 1e-9 {
		t.Errorf("lineToLine(230, 230) = %v, want %v", got, 230*sqrt3)
	}
}
