package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Every config value can also be supplied as an environment variable,
// so a container can be configured entirely from its Docker Compose
// service definition with no YAML file mounted at all. Where both a
// file and an env var set the same value, the env var wins - so a
// shared config.yaml can be checked in and the per-deployment bits
// (broker credentials, topics, unit ID) overridden per container.
//
// A Fronius inverter addresses a meter by IP address, and there is
// exactly one meter per instance, so the env form mirrors the config
// file's single `meter:` block with flat names and no list.
//
//	MQTT_BROKER            tcp://192.168.1.10:1883
//	MQTT_CLIENT_ID         sunspec-mqtt-bridge
//	MQTT_USERNAME          mqttuser1
//	MQTT_PASSWORD          mqttuser1
//	SERVER_HOST            0.0.0.0
//	SERVER_PORT            502
//	METER_NAME             Network Plug
//	METER_UNIT_ID          3
//	METER_PHASE_MODE       single_phase | three_phase
//	METER_FREQUENCY        50
//
// and, for each value source, a _TOPIC / _JSON_KEY / _MULTIPLIER trio:
//
//	VOLTAGE_L1_TOPIC       zigbee2mqtt/network_power_plug
//	VOLTAGE_L1_JSON_KEY    voltage
//	VOLTAGE_L1_MULTIPLIER  1
//
// with the same for VOLTAGE_L2/L3, CURRENT_L1/L2/L3, POWER_L1/L2/L3,
// ENERGY_IMPORT and ENERGY_EXPORT.

// valueSourceFields maps each env var prefix to the always-present
// (possibly empty) value source it fills in.
func valueSourceFields(m *MeterConfig) map[string]*ValueSource {
	return map[string]*ValueSource{
		"VOLTAGE_L1": &m.VoltageL1,
		"VOLTAGE_L2": &m.VoltageL2,
		"VOLTAGE_L3": &m.VoltageL3,
		"CURRENT_L1": &m.CurrentL1,
		"CURRENT_L2": &m.CurrentL2,
		"CURRENT_L3": &m.CurrentL3,
		"POWER_L1":   &m.PowerL1,
		"POWER_L2":   &m.PowerL2,
		"POWER_L3":   &m.PowerL3,
	}
}

// energySourceFields are the optional value sources, which stay nil
// (meaning "not configured") unless something actually sets them.
func energySourceFields(m *MeterConfig) map[string]**ValueSource {
	return map[string]**ValueSource{
		"ENERGY_IMPORT": &m.EnergyImport,
		"ENERGY_EXPORT": &m.EnergyExport,
	}
}

// applyEnv overlays environment variables onto cfg. Values not present
// in the environment are left exactly as the YAML file (or its
// absence) left them.
func applyEnv(cfg *Config) error {
	envString(&cfg.MQTT.Broker, "MQTT_BROKER")
	envString(&cfg.MQTT.ClientID, "MQTT_CLIENT_ID")
	envString(&cfg.MQTT.Username, "MQTT_USERNAME")
	envString(&cfg.MQTT.Password, "MQTT_PASSWORD")

	envString(&cfg.Server.Host, "SERVER_HOST")
	if err := envInt(&cfg.Server.Port, "SERVER_PORT"); err != nil {
		return err
	}

	return applyMeterEnv(&cfg.Meter)
}

func applyMeterEnv(m *MeterConfig) error {
	envString(&m.Name, "METER_NAME")
	envString(&m.PhaseMode, "METER_PHASE_MODE")
	if err := envUint8(&m.UnitID, "METER_UNIT_ID"); err != nil {
		return err
	}
	if err := envFloat(&m.Frequency, "METER_FREQUENCY"); err != nil {
		return err
	}

	for prefix, field := range valueSourceFields(m) {
		if err := envValueSource(field, prefix); err != nil {
			return err
		}
	}
	for prefix, field := range energySourceFields(m) {
		if !envAnySet(valueSourceKeys(prefix)...) {
			continue
		}
		if *field == nil {
			*field = &ValueSource{}
		}
		if err := envValueSource(*field, prefix); err != nil {
			return err
		}
	}
	return nil
}

func valueSourceKeys(prefix string) []string {
	return []string{prefix + "_TOPIC", prefix + "_JSON_KEY", prefix + "_MULTIPLIER"}
}

func envValueSource(dst *ValueSource, prefix string) error {
	envString(&dst.Topic, prefix+"_TOPIC")
	envString(&dst.JSONKey, prefix+"_JSON_KEY")
	return envFloat(&dst.Multiplier, prefix+"_MULTIPLIER")
}

// envLookup treats an env var set to the empty string the same as one
// that isn't set at all - Compose's `FOO:` with no value, or an unset
// variable interpolated into `FOO: ${BAR}`, both land here and mean
// "not configured", never "configured as empty".
func envLookup(key string) (string, bool) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	return v, true
}

func envAnySet(keys ...string) bool {
	for _, k := range keys {
		if _, ok := envLookup(k); ok {
			return true
		}
	}
	return false
}

func envString(dst *string, key string) {
	if v, ok := envLookup(key); ok {
		*dst = v
	}
}

func envInt(dst *int, key string) error {
	v, ok := envLookup(key)
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("%s must be a whole number, got %q", key, v)
	}
	*dst = n
	return nil
}

func envUint8(dst *uint8, key string) error {
	v, ok := envLookup(key)
	if !ok {
		return nil
	}
	n, err := strconv.ParseUint(v, 10, 8)
	if err != nil {
		return fmt.Errorf("%s must be a whole number between 0 and 255, got %q", key, v)
	}
	*dst = uint8(n)
	return nil
}

func envFloat(dst *float64, key string) error {
	v, ok := envLookup(key)
	if !ok {
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fmt.Errorf("%s must be a number, got %q", key, v)
	}
	*dst = f
	return nil
}
