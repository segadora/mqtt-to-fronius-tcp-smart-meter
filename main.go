// Command mqtt-to-fronius-tcp-smart-meter runs a Modbus TCP server that
// exposes values pulled from MQTT as a SunSpec-compliant virtual power
// meter (model 213, three phase) - so a Fronius inverter (or any other
// SunSpec Modbus TCP client) can read it as a third-party meter.
//
// Usage:
//
//	mqtt-to-fronius-tcp-smart-meter -config config.yaml
package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// version is the release version, injected at build time with
// -ldflags "-X main.version=..." (see .goreleaser.yaml and the
// Dockerfile). It stays "dev" for local builds.
var version = "dev"

func main() {
	configPath := flag.String("config", "config.yaml", "path to YAML config file")
	flag.Parse()

	debugEnabled := os.Getenv("DEBUG") == "true"

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config from %s: %v", *configPath, err)
	}

	store := NewValueStore()
	topics := collectTopics(cfg)

	mqttClient, err := StartMQTT(cfg.MQTT, topics, store, debugEnabled)
	if err != nil {
		log.Fatalf("Failed to connect to MQTT broker %s: %v", cfg.MQTT.Broker, err)
	}
	defer mqttClient.Disconnect(250)

	meter := &Meter{Config: cfg.Meter, Store: store}
	log.Printf("mqtt-to-fronius-tcp-smart-meter %s: meter %q unit_id=%d phase_mode=%s",
		version, cfg.Meter.displayName(), cfg.Meter.UnitID, cfg.Meter.PhaseMode)

	server := NewModbusServer(meter, debugEnabled)
	if err := server.Start(cfg.Server.Host, cfg.Server.Port); err != nil {
		log.Fatalf("Failed to start Modbus TCP server on %s:%d: %v", cfg.Server.Host, cfg.Server.Port, err)
	}
	defer func() {
		if err := server.Stop(); err != nil {
			log.Printf("Stopping Modbus TCP server: %v", err)
		}
	}()

	// Periodically log what the meter currently holds (raw MQTT-backed
	// values per topic) - see debug_dumper.go. Every MQTT message
	// itself is also logged as it arrives (see mqtt.go). Both are
	// gated behind DEBUG=true, since they're fairly verbose.
	if debugEnabled {
		log.Printf("DEBUG=true: verbose MQTT/meter-state logging enabled")
		StartDebugDumper(meter, 15*time.Second)
	}

	log.Printf("mqtt-to-fronius-tcp-smart-meter running. Press Ctrl+C to stop.")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Printf("Shutting down...")
}
