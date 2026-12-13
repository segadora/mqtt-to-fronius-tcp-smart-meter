package main

import "fmt"

// Meter ties one MeterConfig to the shared ValueStore and knows how to
// produce its current SunSpec register image on demand. Registers are
// computed fresh on every call - there's no caching or periodic
// refresh loop, so reads are always exactly as current as the MQTT
// messages we've received.
type Meter struct {
	Config MeterConfig
	Store  *ValueStore
}

// computeMeterValues reads the current MQTT-backed values for this
// meter and derives the SunSpec point map, returning (values, modelID).
//
// This ALWAYS returns model 213 (three-phase), even for phase_mode
// "single_phase" meters. Every real, verified-working reference
// implementation we've found (both a Python/pymodbus script and a
// Rust/tokio-modbus one) hardcodes model 213 unconditionally - one of
// them even divides its total power by 3 across fake L1/L2/L3 readings
// rather than ever sending model 211, single-phase's own "proper"
// model ID. Since Fronius doesn't do generic SunSpec model discovery
// (see sunspec.go's module docstring), it's very plausible its
// firmware only recognizes 213 specifically and silently rejects
// anything else - which would exactly explain a clean, error-free
// register handshake that never progresses to actual data polling.
//
// For phase_mode "single_phase", L2/L3 sources are simply unconfigured
// (their ValueSource.Topic is empty), so GetPtr naturally returns nil
// for them - sumPtr/avgPtr already skip nils when computing totals (so
// totals correctly equal the single real reading, not a diluted
// average or a tripled sum), while zeroIfNil reports a real 0 (not
// "not implemented") for the individual B/C per-phase fields, matching
// what both references do for their own fill-in phases.
func (m *Meter) computeMeterValues() (map[string]*float64, uint16) {
	cfg := m.Config
	hz := cfg.Frequency

	va := m.Store.GetPtr(cfg.VoltageL1)
	vb := m.Store.GetPtr(cfg.VoltageL2)
	vc := m.Store.GetPtr(cfg.VoltageL3)

	ia := m.Store.GetPtr(cfg.CurrentL1)
	ib := m.Store.GetPtr(cfg.CurrentL2)
	ic := m.Store.GetPtr(cfg.CurrentL3)

	wa := m.Store.GetPtr(cfg.PowerL1)
	wb := m.Store.GetPtr(cfg.PowerL2)
	wc := m.Store.GetPtr(cfg.PowerL3)

	// If power_l1 isn't configured at all (an energy-only device, e.g.
	// one that only reports a lifetime Wh counter), derive an
	// instantaneous power estimate from that counter's rate of change
	// instead of just reporting 0. Only for L1 - this covers the
	// common case (a single-phase energy-only device) without trying
	// to guess a per-phase split for a genuinely unconfigured L2/L3.
	if cfg.PowerL1.Topic == "" {
		wa = m.derivedPowerFromEnergy()
	}

	vab := lineToLine(va, vb)
	vbc := lineToLine(vb, vc)
	vca := lineToLine(vc, va)

	values := map[string]*float64{
		"A": zeroIfNil(sumPtr(ia, ib, ic)), "AphA": zeroIfNil(ia), "AphB": zeroIfNil(ib), "AphC": zeroIfNil(ic),
		"PhV": zeroIfNil(avgPtr(va, vb, vc)), "PhVphA": zeroIfNil(va), "PhVphB": zeroIfNil(vb), "PhVphC": zeroIfNil(vc),
		"PPV": zeroIfNil(avgPtr(vab, vbc, vca)), "PPVphAB": zeroIfNil(vab), "PPVphBC": zeroIfNil(vbc), "PPVphCA": zeroIfNil(vca),
		"Hz": ptrOf(hz),
		"W":  zeroIfNil(sumPtr(wa, wb, wc)), "WphA": zeroIfNil(wa), "WphB": zeroIfNil(wb), "WphC": zeroIfNil(wc),
		// VAR (reactive power) is spec-optional and we don't have a
		// real measurement for it, but a verified-working reference
		// implementation (Ralim/fronius_meter_emulation) explicitly
		// sends a value here too (reusing its watts figure as a
		// placeholder) rather than leaving it "not implemented".
		// Mirroring that in case Fronius expects a real value
		// regardless of what the spec marks optional.
		"VAR": zeroIfNil(sumPtr(wa, wb, wc)),
	}
	m.addEnergy(values)
	return values, model213ID
}

// derivedPowerFromEnergy estimates instantaneous power (W) from the
// rate of change between the last two readings of whichever energy
// counter is configured, for meters with no direct power_l1 source.
// Positive = consumption (derived from energy_import), negative =
// export (derived from energy_export, sign-flipped) - matching
// SunSpec's W convention either way. Returns nil if neither energy
// source is configured, or if there isn't yet a stable enough pair of
// samples to compute a rate from (see ValueStore.GetRate).
func (m *Meter) derivedPowerFromEnergy() *float64 {
	if m.Config.EnergyImport != nil {
		if rate, ok := m.Store.GetRate(*m.Config.EnergyImport); ok {
			return &rate
		}
	}
	if m.Config.EnergyExport != nil {
		if rate, ok := m.Store.GetRate(*m.Config.EnergyExport); ok {
			negated := -rate
			return &negated
		}
	}
	return nil
}

// addEnergy sets TotWhExp/TotWhImp - these are mandatory SunSpec
// points (must be a real value, never "not implemented"), so default
// to 0 rather than nil when no energy topic is configured or nothing
// has been received yet.
func (m *Meter) addEnergy(values map[string]*float64) {
	zero := 0.0
	values["TotWhExp"] = &zero
	values["TotWhImp"] = &zero
	if m.Config.EnergyExport != nil {
		if v := m.Store.GetPtr(*m.Config.EnergyExport); v != nil {
			values["TotWhExp"] = v
		}
	}
	if m.Config.EnergyImport != nil {
		if v := m.Store.GetPtr(*m.Config.EnergyImport); v != nil {
			values["TotWhImp"] = v
		}
	}
}

// zeroIfNil is used for the *mandatory* SunSpec points (A, PhV, W and
// their per-phase variants), which must contain a real value. If the
// backing MQTT topic hasn't published anything yet, we report 0
// rather than "not implemented" so the block stays spec-valid.
// Genuinely optional points (VA, VAR, PF, etc.) are left nil instead.
func zeroIfNil(v *float64) *float64 {
	if v == nil {
		return ptrOf(0.0)
	}
	return v
}

// CurrentRegisters computes and returns this meter's full, current
// SunSpec register image (see BuildRegisterMap for the layout).
//
// The Common block reports itself as "Fronius" / "Smart Meter 63A" -
// matching the real Fronius Smart Meter's own identity strings, not
// this project's own name. Fronius's own firmware reads this entire
// block (see the request log for register 40004, quantity 66) as part
// of its detection sequence, and - since it doesn't do generic SunSpec
// discovery to begin with - quite plausibly checks that a device
// claims to actually BE a Fronius Smart Meter before fully trusting
// it, not just that the bytes parse correctly. This matches what the
// verified community reference implementation (see sunspec.go's
// module docstring) uses for exactly this reason.
func (m *Meter) CurrentRegisters() []uint16 {
	values, modelID := m.computeMeterValues()
	serial := fmt.Sprintf("%08d", m.Config.UnitID)
	name := m.Config.Name
	if name == "" {
		name = "SunSpec Meter"
	}
	// Opt is 8 registers, and now holds 1 character per register (see
	// encodeStringPerReg in sunspec.go) - so 8 characters, not 32.
	if len(name) > 8 {
		name = name[:8]
	}
	return BuildRegisterMap(
		"Fronius",
		"Smart Meter 63A",
		name,
		"1.0",
		serial,
		uint16(m.Config.UnitID),
		modelID,
		values,
	)
}

// ReadHoldingRegisters returns `quantity` registers starting at
// `address` (an absolute SunSpec address, e.g. 40000+), zero-filling
// anything outside the meter's actual data - so probes at addresses
// outside the SunSpec block (which real Fronius firmware is known to
// make) get a harmless answer instead of an error.
func (m *Meter) ReadHoldingRegisters(address uint16, quantity uint16) []uint16 {
	regs := m.CurrentRegisters()
	start := int(address) - BaseAddress
	result := make([]uint16, quantity)
	for i := range result {
		idx := start + i
		if idx >= 0 && idx < len(regs) {
			result[i] = regs[idx]
		}
		// else: leave as zero - out-of-range reads are harmless zeros,
		// never a Modbus exception.
	}
	return result
}
