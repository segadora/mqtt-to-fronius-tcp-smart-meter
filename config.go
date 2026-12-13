package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"
)

// ValueSource describes where one numeric value comes from: an MQTT
// topic, an optional dotted path into a JSON payload (leave empty for
// a plain numeric payload), and an optional multiplier to convert
// whatever unit the topic publishes in into the SunSpec base unit
// (V, A, W, or Wh).
type ValueSource struct {
	Topic      string  `yaml:"topic"`
	JSONKey    string  `yaml:"json_key,omitempty"`
	Multiplier float64 `yaml:"multiplier,omitempty"`
}

func (v *ValueSource) normalize() {
	if v.Multiplier == 0 {
		v.Multiplier = 1.0
	}
}

type MQTTConfig struct {
	Broker   string `yaml:"broker"`
	ClientID string `yaml:"client_id"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type ServerConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

// MeterConfig is the single virtual SunSpec meter this program serves.
// For phase_mode "single_phase", only the *L1 fields are used - leave
// L2/L3 empty. For "three_phase", all three phases are required.
type MeterConfig struct {
	Name      string  `yaml:"name"`
	UnitID    uint8   `yaml:"unit_id"`
	PhaseMode string  `yaml:"phase_mode"` // "single_phase" or "three_phase"
	Frequency float64 `yaml:"frequency"`

	VoltageL1 ValueSource `yaml:"voltage_l1"`
	VoltageL2 ValueSource `yaml:"voltage_l2,omitempty"`
	VoltageL3 ValueSource `yaml:"voltage_l3,omitempty"`

	CurrentL1 ValueSource `yaml:"current_l1"`
	CurrentL2 ValueSource `yaml:"current_l2,omitempty"`
	CurrentL3 ValueSource `yaml:"current_l3,omitempty"`

	PowerL1 ValueSource `yaml:"power_l1"`
	PowerL2 ValueSource `yaml:"power_l2,omitempty"`
	PowerL3 ValueSource `yaml:"power_l3,omitempty"`

	EnergyExport *ValueSource `yaml:"energy_export,omitempty"`
	EnergyImport *ValueSource `yaml:"energy_import,omitempty"`
}

// displayName is the meter's name, or a generic one when it wasn't
// configured - used in log lines and validation errors.
func (m *MeterConfig) displayName() string {
	if m.Name == "" {
		return "meter"
	}
	return m.Name
}

// namedSource is one ValueSource together with the name it's
// configured under (e.g. "voltage_l1"). Collecting them this way keeps
// the subscribe and debug-dump code from each having to list every
// field by hand.
type namedSource struct {
	Name   string
	Source ValueSource
}

// namedSources returns every configured value source on the meter, in
// a stable order. Sources with no topic are included - callers can
// skip them, or report them as unconfigured.
func (m *MeterConfig) namedSources() []namedSource {
	sources := []namedSource{
		{"voltage_l1", m.VoltageL1},
		{"voltage_l2", m.VoltageL2},
		{"voltage_l3", m.VoltageL3},
		{"current_l1", m.CurrentL1},
		{"current_l2", m.CurrentL2},
		{"current_l3", m.CurrentL3},
		{"power_l1", m.PowerL1},
		{"power_l2", m.PowerL2},
		{"power_l3", m.PowerL3},
	}
	if m.EnergyExport != nil {
		sources = append(sources, namedSource{"energy_export", *m.EnergyExport})
	}
	if m.EnergyImport != nil {
		sources = append(sources, namedSource{"energy_import", *m.EnergyImport})
	}
	return sources
}

type Config struct {
	MQTT   MQTTConfig   `yaml:"mqtt"`
	Server ServerConfig `yaml:"server"`
	Meter  MeterConfig  `yaml:"meter"`
}

// legacyConfig only exists so a config file still using the old
// multi-meter `meters:` list gets a helpful error instead of silently
// starting with an empty meter.
type legacyConfig struct {
	Meters []MeterConfig `yaml:"meters"`
}

// LoadConfig builds the config from the YAML file at path (if there is
// one) overlaid with environment variables (see envconfig.go), then
// applies defaults (server host/port, unit ID 1, phase_mode
// three_phase, frequency 50Hz, multiplier 1.0) and validates the
// result.
//
// A missing config file is NOT an error: a container configured purely
// from its Docker Compose environment has no file to mount. Anything
// else that goes wrong reading the file still is.
func LoadConfig(path string) (*Config, error) {
	var cfg Config

	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				return nil, fmt.Errorf("parsing config file: %w", err)
			}
			var legacy legacyConfig
			if err := yaml.Unmarshal(data, &legacy); err == nil && len(legacy.Meters) > 0 {
				return nil, fmt.Errorf("config file %s uses the old multi-meter 'meters:' list, but only one meter is supported now - replace it with a single 'meter:' entry", path)
			}
		case errors.Is(err, fs.ErrNotExist):
			// Env-only configuration - carry on with an empty config.
		default:
			return nil, fmt.Errorf("reading config file: %w", err)
		}
	}

	if err := applyEnv(&cfg); err != nil {
		return nil, err
	}

	cfg.applyDefaults()

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Server.Port == 0 {
		c.Server.Port = 502
	}
	if c.Server.Host == "" {
		c.Server.Host = "0.0.0.0"
	}
	if c.MQTT.ClientID == "" {
		c.MQTT.ClientID = "mqtt-to-fronius-tcp-smart-meter"
	}

	m := &c.Meter
	if m.UnitID == 0 {
		m.UnitID = 1
	}
	if m.PhaseMode == "" {
		m.PhaseMode = "three_phase"
	}
	if m.Frequency == 0 {
		m.Frequency = 50
	}
	for _, s := range []*ValueSource{
		&m.VoltageL1, &m.VoltageL2, &m.VoltageL3,
		&m.CurrentL1, &m.CurrentL2, &m.CurrentL3,
		&m.PowerL1, &m.PowerL2, &m.PowerL3,
	} {
		s.normalize()
	}
	if m.EnergyExport != nil {
		m.EnergyExport.normalize()
	}
	if m.EnergyImport != nil {
		m.EnergyImport.normalize()
	}
}

// Validate checks the config is internally consistent. It deliberately
// does NOT check that MQTT topics actually exist or publish anything -
// that's discovered at runtime.
func (c *Config) Validate() error {
	if c.MQTT.Broker == "" {
		return fmt.Errorf("mqtt.broker (or the MQTT_BROKER env var) is required, e.g. tcp://homeassistant.local:1883")
	}

	m := &c.Meter
	name := m.displayName()

	if m.UnitID < 1 || m.UnitID > 247 {
		return fmt.Errorf("meter %q: unit_id must be between 1 and 247, got %d", name, m.UnitID)
	}
	if m.PhaseMode != "single_phase" && m.PhaseMode != "three_phase" {
		return fmt.Errorf("meter %q: phase_mode must be 'single_phase' or 'three_phase', got %q", name, m.PhaseMode)
	}

	// Instantaneous voltage/current/power are NOT required, and don't
	// need to be all-or-nothing either - plenty of real devices only
	// expose a subset (e.g. a heat pump reporting power draw but no
	// voltage/current at all). Any field left unconfigured just reports
	// a real 0 instead of "not implemented" (see zeroIfNil in
	// meter.go). What we DO require is that at least one real data
	// source is configured at all, energy or instantaneous - otherwise
	// the meter would report nothing but zeros for no reason.
	hasInstantaneous := m.VoltageL1.Topic != "" || m.CurrentL1.Topic != "" || m.PowerL1.Topic != ""
	hasEnergy := m.EnergyExport != nil || m.EnergyImport != nil
	if !hasInstantaneous && !hasEnergy {
		return fmt.Errorf("meter %q: needs at least one data source configured - voltage_l1/current_l1/power_l1, energy_export, or energy_import", name)
	}

	if m.PhaseMode == "three_phase" && hasInstantaneous {
		if m.VoltageL2.Topic == "" || m.VoltageL3.Topic == "" ||
			m.CurrentL2.Topic == "" || m.CurrentL3.Topic == "" ||
			m.PowerL2.Topic == "" || m.PowerL3.Topic == "" {
			return fmt.Errorf("meter %q: phase_mode is three_phase, so L2 and L3 voltage/current/power topics are all required too", name)
		}
	}
	return nil
}
