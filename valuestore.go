package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// minRateInterval is the minimum time span required between two
// samples before we'll compute a rate (e.g. power derived from an
// energy counter) from them. Too short a span makes the derived rate
// noisy/spiky, since most energy counters only report at limited
// precision (e.g. 0.01 kWh steps) - a full step within a couple of
// seconds would look like an enormous, wrong power spike. 30s is a
// reasonable middle ground between stability and responsiveness.
const minRateInterval = 30 * time.Second

type sample struct {
	value float64
	at    time.Time
}

// rateState tracks what's needed to compute a stable rate of change
// for one (topic, json_key) key: `anchor` is a reference sample at
// least minRateInterval old, `last` is the most recently received
// sample. The anchor only rotates forward once enough time has
// elapsed since it was set - see ValueStore.set.
type rateState struct {
	anchor  sample
	last    sample
	hasLast bool
}

// ValueStore holds the most recently seen value for each (MQTT topic,
// json_key) pair we care about. Keyed on the pair, not just the topic,
// because one topic can back several different fields with different
// json_keys - e.g. Zigbee2MQTT publishes one combined JSON message per
// device, and voltage/current/power/energy might all come from that
// same topic with different json_keys picking out each field.
//
// Safe for concurrent use: MQTT delivers messages on its own
// goroutine(s), while the Modbus server reads values on whichever
// goroutine is handling a client request.
type ValueStore struct {
	mu     sync.RWMutex
	values map[string]float64
	rates  map[string]rateState
}

func NewValueStore() *ValueStore {
	return &ValueStore{
		values: make(map[string]float64),
		rates:  make(map[string]rateState),
	}
}

// storeKey builds the compound (topic, json_key) key. json_key is
// often empty (plain numeric payload), which is still a valid,
// distinct key from any non-empty json_key on the same topic.
func storeKey(topic, jsonKey string) string {
	return topic + "\x00" + jsonKey
}

func (s *ValueStore) set(topic, jsonKey string, value float64) {
	key := storeKey(topic, jsonKey)
	now := time.Now()
	newSample := sample{value: value, at: now}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value

	rs := s.rates[key]
	if !rs.hasLast {
		rs.anchor = newSample
		rs.last = newSample
		rs.hasLast = true
	} else {
		if rs.last.at.Sub(rs.anchor.at) >= minRateInterval {
			rs.anchor = rs.last
		}
		rs.last = newSample
	}
	s.rates[key] = rs
}

// GetRate computes an instantaneous rate of change (per hour - so Wh
// readings turn directly into W) from the tracked anchor/last sample
// pair for a ValueSource, already applying its Multiplier to the
// delta. Returns (0, false) if we don't have a stable-enough pair yet
// (either too few samples, or not enough time elapsed since the
// anchor), or if the value went backwards (e.g. a counter reset) -
// we'd rather report "no data" than a nonsense negative spike.
func (s *ValueStore) GetRate(src ValueSource) (float64, bool) {
	if src.Topic == "" {
		return 0, false
	}
	key := storeKey(src.Topic, src.JSONKey)

	s.mu.RLock()
	defer s.mu.RUnlock()
	rs, ok := s.rates[key]
	if !ok {
		return 0, false
	}
	elapsed := rs.last.at.Sub(rs.anchor.at)
	if elapsed < minRateInterval {
		return 0, false
	}
	delta := (rs.last.value - rs.anchor.value) * src.Multiplier
	if delta < 0 {
		return 0, false
	}
	hours := elapsed.Hours()
	if hours <= 0 {
		return 0, false
	}
	return delta / hours, true
}

// Get returns the latest value for a ValueSource (already multiplied),
// or (0, false) if nothing has been received for that (topic,
// json_key) pair yet.
func (s *ValueStore) Get(src ValueSource) (float64, bool) {
	if src.Topic == "" {
		return 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.values[storeKey(src.Topic, src.JSONKey)]
	if !ok {
		return 0, false
	}
	return v * src.Multiplier, true
}

// GetPtr is a convenience wrapper returning nil (rather than a zero
// value) when the topic hasn't published anything yet, matching
// SunSpec's "not implemented" semantics.
func (s *ValueStore) GetPtr(src ValueSource) *float64 {
	v, ok := s.Get(src)
	if !ok {
		return nil
	}
	return &v
}

// extractValue parses one MQTT payload into a float64. If jsonKey is
// empty, the payload is treated as a plain numeric string. Otherwise
// the payload is parsed as JSON and jsonKey (dot-separated, e.g.
// "attributes.value") is used to find the number.
func extractValue(payload []byte, jsonKey string) (float64, error) {
	text := strings.TrimSpace(string(payload))
	if jsonKey == "" {
		v, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, fmt.Errorf("payload %q is not a plain number: %w", text, err)
		}
		return v, nil
	}

	var data interface{}
	if err := json.Unmarshal(payload, &data); err != nil {
		return 0, fmt.Errorf("payload is not valid JSON: %w", err)
	}

	cur := data
	keys := strings.Split(jsonKey, ".")
	for i, k := range keys {
		m, ok := cur.(map[string]interface{})
		if !ok {
			where := strings.Join(keys[:i], ".")
			if where == "" {
				where = "payload"
			}
			return 0, fmt.Errorf("json_key %q: %s is not an object", jsonKey, where)
		}
		next, ok := m[k]
		if !ok {
			return 0, fmt.Errorf("json_key %q: key %q not found", jsonKey, k)
		}
		cur = next
	}

	switch v := cur.(type) {
	case float64:
		return v, nil
	case string:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, fmt.Errorf("json_key %q: value %q is not numeric", jsonKey, v)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("json_key %q: value is not numeric", jsonKey)
	}
}

// --- small nil-safe helpers for combining optional readings ---------

func ptrOf(v float64) *float64 { return &v }

// sumPtr adds together whichever of the given values are non-nil.
// Returns nil if all of them are nil.
func sumPtr(vals ...*float64) *float64 {
	total := 0.0
	any := false
	for _, v := range vals {
		if v != nil {
			total += *v
			any = true
		}
	}
	if !any {
		return nil
	}
	return &total
}

// avgPtr averages whichever of the given values are non-nil.
// Returns nil if all of them are nil.
func avgPtr(vals ...*float64) *float64 {
	total := 0.0
	count := 0
	for _, v := range vals {
		if v != nil {
			total += *v
			count++
		}
	}
	if count == 0 {
		return nil
	}
	result := total / float64(count)
	return &result
}

const sqrt3 = 1.7320508075688772

// lineToLine approximates line-to-line voltage from two line-to-neutral
// readings, assuming a balanced wye system (L-L = L-N * sqrt(3)).
func lineToLine(a, b *float64) *float64 {
	m := avgPtr(a, b)
	if m == nil {
		return nil
	}
	result := *m * sqrt3
	return &result
}
