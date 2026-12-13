package main

import (
	"log"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// collectTopics gathers every unique MQTT topic referenced by the
// meter's config, along with the full set of distinct json_keys
// anything pulls from it. One topic can back several different fields
// with different json_keys - e.g. Zigbee2MQTT publishes one combined
// JSON message per device, and voltage/current/power/energy might all
// come from that same topic with different json_keys each. We
// subscribe once per topic, and on every message try every json_key
// registered for it (see StartMQTT).
func collectTopics(cfg *Config) map[string]map[string]bool {
	topics := make(map[string]map[string]bool)
	for _, src := range cfg.Meter.namedSources() {
		if src.Source.Topic == "" {
			continue
		}
		if topics[src.Source.Topic] == nil {
			topics[src.Source.Topic] = make(map[string]bool)
		}
		topics[src.Source.Topic][src.Source.JSONKey] = true
	}
	return topics
}

// StartMQTT connects to the broker and subscribes to every topic the
// config references, feeding parsed values into store. Reconnects
// automatically (and re-subscribes on every reconnect) if the
// connection drops. When debug is true, every received message is
// also logged with its raw payload and parsed value.
func StartMQTT(cfg MQTTConfig, topics map[string]map[string]bool, store *ValueStore, debug bool) (mqtt.Client, error) {
	opts := mqtt.NewClientOptions()
	opts.AddBroker(cfg.Broker)
	opts.SetClientID(cfg.ClientID)
	if cfg.Username != "" {
		opts.SetUsername(cfg.Username)
	}
	if cfg.Password != "" {
		opts.SetPassword(cfg.Password)
	}
	opts.SetAutoReconnect(true)
	opts.SetConnectRetry(true)
	opts.SetConnectRetryInterval(5 * time.Second)

	opts.OnConnect = func(c mqtt.Client) {
		log.Printf("Connected to MQTT broker, subscribing to %d topic(s)", len(topics))
		for topic, jsonKeys := range topics {
			t := topic
			keys := jsonKeys
			handler := func(_ mqtt.Client, msg mqtt.Message) {
				for jsonKey := range keys {
					value, err := extractValue(msg.Payload(), jsonKey)
					if err != nil {
						if debug {
							log.Printf("Ignoring message on %s (json_key=%q): %v", t, jsonKey, err)
						}
						continue
					}
					store.set(t, jsonKey, value)
					if debug {
						log.Printf("MQTT received: topic=%s json_key=%q raw=%q parsed=%.3f", t, jsonKey, msg.Payload(), value)
					}
				}
			}
			token := c.Subscribe(t, 0, handler)
			token.Wait()
			if err := token.Error(); err != nil {
				log.Printf("Failed to subscribe to %s: %v", t, err)
			}
		}
	}
	opts.OnConnectionLost = func(_ mqtt.Client, err error) {
		log.Printf("MQTT connection lost: %v (will auto-reconnect)", err)
	}
	opts.OnReconnecting = func(_ mqtt.Client, _ *mqtt.ClientOptions) {
		log.Printf("Reconnecting to MQTT broker...")
	}

	client := mqtt.NewClient(opts)
	token := client.Connect()
	token.Wait()
	if err := token.Error(); err != nil {
		return nil, err
	}
	return client, nil
}
