package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// clearConfigEnv blanks every environment variable LoadConfig reads,
// so a developer's own shell (or CI) can't leak into a test.
// t.Setenv restores the previous values when the test ends.
func clearConfigEnv(t *testing.T) {
	t.Helper()

	keys := []string{
		"MQTT_BROKER", "MQTT_CLIENT_ID", "MQTT_USERNAME", "MQTT_PASSWORD",
		"SERVER_HOST", "SERVER_PORT",
		"METER_NAME", "METER_UNIT_ID", "METER_PHASE_MODE", "METER_FREQUENCY",
	}
	var m MeterConfig
	for prefix := range valueSourceFields(&m) {
		keys = append(keys, valueSourceKeys(prefix)...)
	}
	for prefix := range energySourceFields(&m) {
		keys = append(keys, valueSourceKeys(prefix)...)
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}
}

// writeTempConfig writes content to a config.yaml inside a fresh temp
// directory and returns its path.
func writeTempConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing test config: %v", err)
	}
	return path
}

// setRateSamples overrides the rate-tracking samples for one
// (topic, json_key) key, so tests can simulate readings that arrived
// far enough apart to satisfy minRateInterval.
func setRateSamples(store *ValueStore, topic, jsonKey string, anchor, last float64, elapsed time.Duration) {
	now := time.Now()
	key := storeKey(topic, jsonKey)

	store.mu.Lock()
	defer store.mu.Unlock()
	store.values[key] = last
	store.rates[key] = rateState{
		anchor:  sample{value: anchor, at: now.Add(-elapsed)},
		last:    sample{value: last, at: now},
		hasLast: true,
	}
}
