package main

import "testing"

func TestCollectTopics(t *testing.T) {
	cfg := &Config{
		Meter: MeterConfig{
			VoltageL1: ValueSource{Topic: "zigbee2mqtt/plug", JSONKey: "voltage"},
			CurrentL1: ValueSource{Topic: "zigbee2mqtt/plug", JSONKey: "current"},
			PowerL1:   ValueSource{Topic: "zigbee2mqtt/plug", JSONKey: "power"},
			EnergyImport: &ValueSource{
				Topic: "zigbee2mqtt/plug", JSONKey: "energy",
			},
			// Unconfigured phases have no topic and must be skipped.
			VoltageL2: ValueSource{Topic: "", JSONKey: "ignored"},
		},
	}

	topics := collectTopics(cfg)

	if len(topics) != 1 {
		t.Fatalf("got %d topics, want 1: %v", len(topics), topics)
	}
	keys, ok := topics["zigbee2mqtt/plug"]
	if !ok {
		t.Fatalf("missing topic zigbee2mqtt/plug in %v", topics)
	}
	for _, key := range []string{"voltage", "current", "power", "energy"} {
		if !keys[key] {
			t.Errorf("missing json_key %q in %v", key, keys)
		}
	}
	if len(keys) != 4 {
		t.Errorf("got %d json_keys, want 4: %v", len(keys), keys)
	}
	if keys["ignored"] {
		t.Errorf("empty-topic source should not have contributed a json_key: %v", keys)
	}
}

func TestCollectTopicsMultipleTopics(t *testing.T) {
	cfg := &Config{
		Meter: MeterConfig{
			VoltageL1: ValueSource{Topic: "a"},
			PowerL1:   ValueSource{Topic: "b", JSONKey: "power"},
		},
	}

	topics := collectTopics(cfg)

	if len(topics) != 2 {
		t.Fatalf("got %d topics, want 2: %v", len(topics), topics)
	}
	if !topics["a"][""] {
		t.Errorf("plain-number source should register an empty json_key: %v", topics["a"])
	}
	if !topics["b"]["power"] {
		t.Errorf("json source should register its json_key: %v", topics["b"])
	}
}

func TestCollectTopicsEmpty(t *testing.T) {
	if topics := collectTopics(&Config{}); len(topics) != 0 {
		t.Errorf("collectTopics on an empty config = %v, want no topics", topics)
	}
}
