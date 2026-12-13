package main

import (
	"strings"
	"testing"
)

// baseConfig wraps a `meter:` block in the minimal surrounding config.
func baseConfig(meterYAML string) string {
	return "mqtt:\n  broker: \"tcp://broker:1883\"\n" + meterYAML
}

func TestLoadConfigFromFile(t *testing.T) {
	clearConfigEnv(t)

	path := writeTempConfig(t, `
mqtt:
  broker: "tcp://broker:1883"
  client_id: "my-client"
  username: "user"
  password: "pass"

server:
  host: "127.0.0.1"
  port: 1502

meter:
  name: "Workshop"
  unit_id: 7
  phase_mode: single_phase
  frequency: 60
  voltage_l1:
    topic: "shop/voltage"
  power_l1:
    topic: "shop/power"
    json_key: "power"
    multiplier: 0.001
  energy_import:
    topic: "shop/energy"
`)

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if cfg.MQTT.Broker != "tcp://broker:1883" || cfg.MQTT.ClientID != "my-client" ||
		cfg.MQTT.Username != "user" || cfg.MQTT.Password != "pass" {
		t.Errorf("unexpected MQTT config: %+v", cfg.MQTT)
	}
	if cfg.Server.Host != "127.0.0.1" || cfg.Server.Port != 1502 {
		t.Errorf("unexpected server config: %+v", cfg.Server)
	}

	m := cfg.Meter
	if m.Name != "Workshop" || m.UnitID != 7 || m.PhaseMode != "single_phase" || m.Frequency != 60 {
		t.Errorf("unexpected meter config: %+v", m)
	}
	if m.VoltageL1.Topic != "shop/voltage" || m.VoltageL1.Multiplier != 1 {
		t.Errorf("unexpected voltage_l1: %+v", m.VoltageL1)
	}
	if m.PowerL1.JSONKey != "power" || m.PowerL1.Multiplier != 0.001 {
		t.Errorf("unexpected power_l1: %+v", m.PowerL1)
	}
	if m.EnergyImport == nil || m.EnergyImport.Topic != "shop/energy" || m.EnergyImport.Multiplier != 1 {
		t.Errorf("unexpected energy_import: %+v", m.EnergyImport)
	}
	if m.EnergyExport != nil {
		t.Errorf("energy_export should stay nil when not configured, got %+v", m.EnergyExport)
	}
	// Unconfigured phases still get the default multiplier.
	if m.VoltageL2.Multiplier != 1 || m.PowerL3.Multiplier != 1 {
		t.Errorf("unconfigured sources should default multiplier to 1: L2=%+v L3=%+v", m.VoltageL2, m.PowerL3)
	}
}

func TestLoadConfigAppliesDefaults(t *testing.T) {
	clearConfigEnv(t)

	// Energy-only so the default phase_mode (three_phase) is valid
	// without L2/L3 topics.
	path := writeTempConfig(t, baseConfig(`
meter:
  energy_import:
    topic: "energy"
`))

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if cfg.Server.Host != "0.0.0.0" {
		t.Errorf("server.host = %q, want 0.0.0.0", cfg.Server.Host)
	}
	if cfg.Server.Port != 502 {
		t.Errorf("server.port = %d, want 502", cfg.Server.Port)
	}
	if cfg.MQTT.ClientID != "mqtt-to-fronius-tcp-smart-meter" {
		t.Errorf("mqtt.client_id = %q, want the default", cfg.MQTT.ClientID)
	}
	if cfg.Meter.UnitID != 1 {
		t.Errorf("meter.unit_id = %d, want default 1", cfg.Meter.UnitID)
	}
	if cfg.Meter.PhaseMode != "three_phase" {
		t.Errorf("meter.phase_mode = %q, want three_phase", cfg.Meter.PhaseMode)
	}
	if cfg.Meter.Frequency != 50 {
		t.Errorf("meter.frequency = %v, want 50", cfg.Meter.Frequency)
	}
}

func TestLoadConfigFromEnvOnly(t *testing.T) {
	clearConfigEnv(t)

	t.Setenv("MQTT_BROKER", "tcp://env-broker:1883")
	t.Setenv("MQTT_CLIENT_ID", "env-client")
	t.Setenv("MQTT_USERNAME", "env-user")
	t.Setenv("MQTT_PASSWORD", "env-pass")
	t.Setenv("SERVER_HOST", "10.0.0.5")
	t.Setenv("SERVER_PORT", "15020")
	t.Setenv("METER_NAME", "Env Meter")
	t.Setenv("METER_UNIT_ID", "9")
	t.Setenv("METER_PHASE_MODE", "single_phase")
	t.Setenv("METER_FREQUENCY", "60")
	t.Setenv("POWER_L1_TOPIC", "env/power")
	t.Setenv("POWER_L1_JSON_KEY", "power")
	t.Setenv("POWER_L1_MULTIPLIER", "0.001")
	t.Setenv("ENERGY_IMPORT_TOPIC", "env/energy")
	t.Setenv("ENERGY_IMPORT_MULTIPLIER", "1000")

	// A missing config file is fine when everything comes from env.
	cfg, err := LoadConfig("/nonexistent/definitely-not-a-config.yaml")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if cfg.MQTT.Broker != "tcp://env-broker:1883" || cfg.MQTT.ClientID != "env-client" ||
		cfg.MQTT.Username != "env-user" || cfg.MQTT.Password != "env-pass" {
		t.Errorf("unexpected MQTT config: %+v", cfg.MQTT)
	}
	if cfg.Server.Host != "10.0.0.5" || cfg.Server.Port != 15020 {
		t.Errorf("unexpected server config: %+v", cfg.Server)
	}

	m := cfg.Meter
	if m.Name != "Env Meter" || m.UnitID != 9 || m.PhaseMode != "single_phase" || m.Frequency != 60 {
		t.Errorf("unexpected meter config: %+v", m)
	}
	if m.PowerL1.Topic != "env/power" || m.PowerL1.JSONKey != "power" || m.PowerL1.Multiplier != 0.001 {
		t.Errorf("unexpected power_l1: %+v", m.PowerL1)
	}
	if m.EnergyImport == nil || m.EnergyImport.Topic != "env/energy" || m.EnergyImport.Multiplier != 1000 {
		t.Errorf("unexpected energy_import: %+v", m.EnergyImport)
	}
}

func TestLoadConfigEnvOverridesFile(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("MQTT_BROKER", "tcp://env-broker:1883")
	t.Setenv("SERVER_PORT", "1502")
	t.Setenv("METER_UNIT_ID", "4")
	t.Setenv("VOLTAGE_L1_TOPIC", "env/voltage")
	t.Setenv("ENERGY_EXPORT_TOPIC", "env/export")

	path := writeTempConfig(t, `
mqtt:
  broker: "tcp://file-broker:1883"
meter:
  name: "From File"
  unit_id: 2
  phase_mode: single_phase
  voltage_l1:
    topic: "file/voltage"
  power_l1:
    topic: "file/power"
`)

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if cfg.MQTT.Broker != "tcp://env-broker:1883" {
		t.Errorf("broker = %q, want the env value to win", cfg.MQTT.Broker)
	}
	if cfg.Server.Port != 1502 {
		t.Errorf("server.port = %d, want 1502", cfg.Server.Port)
	}
	if cfg.Meter.UnitID != 4 {
		t.Errorf("unit_id = %d, want 4", cfg.Meter.UnitID)
	}
	if cfg.Meter.VoltageL1.Topic != "env/voltage" {
		t.Errorf("voltage_l1.topic = %q, want env value", cfg.Meter.VoltageL1.Topic)
	}
	// Values not mentioned in the env survive from the file.
	if cfg.Meter.Name != "From File" || cfg.Meter.PowerL1.Topic != "file/power" {
		t.Errorf("file values should survive: %+v", cfg.Meter)
	}
	if cfg.Meter.EnergyExport == nil || cfg.Meter.EnergyExport.Topic != "env/export" {
		t.Errorf("energy_export = %+v, want env/export", cfg.Meter.EnergyExport)
	}
}

func TestLoadConfigEmptyEnvVarsCountAsUnset(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("MQTT_BROKER", "tcp://file-broker:1883")

	path := writeTempConfig(t, `
mqtt:
  broker: "tcp://file-broker:1883"
meter:
  energy_import:
    topic: "energy"
`)
	// clearConfigEnv already sets SERVER_PORT etc. to "" - they must
	// not be applied or fail parsing.
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Server.Port != 502 || cfg.Meter.UnitID != 1 {
		t.Errorf("empty env vars should be ignored, got server=%+v meter=%+v", cfg.Server, cfg.Meter)
	}
}

func TestLoadConfigRejectsLegacyMetersList(t *testing.T) {
	clearConfigEnv(t)

	path := writeTempConfig(t, `
mqtt:
  broker: "tcp://broker:1883"
meters:
  - name: "Old Style"
    unit_id: 1
    phase_mode: single_phase
    power_l1:
      topic: "power"
`)

	_, err := LoadConfig(path)
	if err == nil {
		t.Fatal("LoadConfig should reject the old meters: list")
	}
	if !strings.Contains(err.Error(), "only one meter is supported") {
		t.Errorf("error %q should explain that only one meter is supported", err)
	}
}

func TestLoadConfigValidationErrors(t *testing.T) {
	clearConfigEnv(t)

	tests := []struct {
		name    string
		config  string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "missing broker",
			config:  "meter:\n  power_l1:\n    topic: power\n",
			wantErr: "mqtt.broker",
		},
		{
			name: "no data source",
			config: baseConfig(`
meter:
  name: "Empty"
`),
			wantErr: "needs at least one data source",
		},
		{
			name: "unit id out of range",
			config: baseConfig(`
meter:
  unit_id: 248
  power_l1:
    topic: power
`),
			wantErr: "unit_id must be between 1 and 247",
		},
		{
			name: "invalid phase mode",
			config: baseConfig(`
meter:
  phase_mode: two_phase
  power_l1:
    topic: power
`),
			wantErr: "phase_mode must be",
		},
		{
			name: "three phase missing L2 and L3",
			config: baseConfig(`
meter:
  phase_mode: three_phase
  voltage_l1:
    topic: v1
  current_l1:
    topic: i1
  power_l1:
    topic: p1
`),
			wantErr: "L2 and L3",
		},
		{
			name: "server port not a number",
			config: baseConfig(`
meter:
  energy_import:
    topic: energy
`),
			env:     map[string]string{"SERVER_PORT": "http"},
			wantErr: "SERVER_PORT must be a whole number",
		},
		{
			name: "meter unit id out of uint8 range",
			config: baseConfig(`
meter:
  energy_import:
    topic: energy
`),
			env:     map[string]string{"METER_UNIT_ID": "300"},
			wantErr: "METER_UNIT_ID must be a whole number between 0 and 255",
		},
		{
			name: "meter frequency not a number",
			config: baseConfig(`
meter:
  energy_import:
    topic: energy
`),
			env:     map[string]string{"METER_FREQUENCY": "fifty"},
			wantErr: "METER_FREQUENCY must be a number",
		},
		{
			name: "multiplier not a number",
			config: baseConfig(`
meter:
  energy_import:
    topic: energy
`),
			env:     map[string]string{"ENERGY_IMPORT_MULTIPLIER": "lots"},
			wantErr: "ENERGY_IMPORT_MULTIPLIER must be a number",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			path := writeTempConfig(t, tc.config)

			_, err := LoadConfig(path)
			if err == nil {
				t.Fatalf("LoadConfig should have failed with %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadConfigThreePhaseEnergyOnlyIsValid(t *testing.T) {
	clearConfigEnv(t)

	// No instantaneous readings at all, so the three-phase requirement
	// for L2/L3 doesn't apply.
	path := writeTempConfig(t, baseConfig(`
meter:
  phase_mode: three_phase
  energy_import:
    topic: energy_import
  energy_export:
    topic: energy_export
`))

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Meter.EnergyExport == nil || cfg.Meter.EnergyImport == nil {
		t.Fatalf("both energy sources should be configured: %+v", cfg.Meter)
	}
}

// TestExampleConfigsLoad keeps the checked-in example configs valid as
// the schema evolves.
func TestExampleConfigsLoad(t *testing.T) {
	clearConfigEnv(t)

	for _, path := range []string{"config.example.yaml", "config.zigbee2mqtt-plug.yaml"} {
		t.Run(path, func(t *testing.T) {
			cfg, err := LoadConfig(path)
			if err != nil {
				t.Fatalf("LoadConfig(%s): %v", path, err)
			}
			if cfg.Meter.UnitID == 0 || cfg.Meter.Name == "" {
				t.Errorf("%s: meter should have a name and unit ID: %+v", path, cfg.Meter)
			}
		})
	}
}

func TestNamedSources(t *testing.T) {
	var m MeterConfig
	names := func() []string {
		var out []string
		for _, s := range m.namedSources() {
			out = append(out, s.Name)
		}
		return out
	}

	want := []string{
		"voltage_l1", "voltage_l2", "voltage_l3",
		"current_l1", "current_l2", "current_l3",
		"power_l1", "power_l2", "power_l3",
	}
	got := names()
	if len(got) != len(want) {
		t.Fatalf("namedSources = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("namedSources = %v, want %v", got, want)
		}
	}

	m.EnergyImport = &ValueSource{Topic: "import"}
	m.EnergyExport = &ValueSource{Topic: "export"}
	got = names()
	if len(got) != len(want)+2 || got[9] != "energy_export" || got[10] != "energy_import" {
		t.Fatalf("namedSources with energy = %v, want energy_export and energy_import appended", got)
	}
}
