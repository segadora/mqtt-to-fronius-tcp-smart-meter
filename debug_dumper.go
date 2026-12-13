package main

import (
	"log"
	"time"
)

// StartDebugDumper periodically logs the current value (or "no data
// yet") behind each of the meter's configured MQTT topics - so you can
// see exactly what data is actually being held and used, without
// needing a separate debug endpoint.
func StartDebugDumper(m *Meter, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			dumpMeterState(m)
		}
	}()
}

func dumpMeterState(m *Meter) {
	cfg := m.Config
	log.Printf("--- meter state: unit=%d name=%q phase_mode=%s ---", cfg.UnitID, cfg.Name, cfg.PhaseMode)

	for _, src := range cfg.namedSources() {
		if src.Source.Topic == "" {
			continue
		}
		if v, ok := m.Store.Get(src.Source); ok {
			log.Printf("  %-14s topic=%s value=%.3f", src.Name, src.Source.Topic, v)
		} else {
			log.Printf("  %-14s topic=%s value=<no data received yet>", src.Name, src.Source.Topic)
		}
	}
}
