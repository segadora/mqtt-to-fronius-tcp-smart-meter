package main

import "math"

// SunSpec register encoding.
//
// Implements the same layout as the (now-retired) Python/Home Assistant
// version of this project, verified register-by-register against a
// real, working Fronius Smart Meter emulator:
//
//   - The "SunS" marker
//   - Model 1  (Common block)
//   - Model 211/213 (ac_meter, float) - single-phase and three-phase
//   - The end-of-models marker (0xFFFF, 0x0000)
//
// IMPORTANT Fronius-specific deviation: Fronius inverters don't do
// generic SunSpec model discovery - they expect fixed register offsets
// matching their own Smart Meter product, which has a **65-register**
// Common block (no trailing "Pad" register), one short of the SunSpec
// spec's nominal 66. This shifts the meter model to start at register
// 40069 rather than 40070. This was reverse-engineered from several
// independent, verified-working community projects and cross-checked
// field-by-field.
//
// Meter model 211 (single phase) and 213 (three phase, wye) share the
// exact same 124-register point layout; only the model ID and which
// points are populated with real data (vs. "not implemented") differ.

const (
	sunSHi = 0x5375 // "Su"
	sunSLo = 0x6E53 // "nS"

	model1ID     = 1
	model1Length = 65 // Fronius: no trailing Pad register (spec nominally has 66)

	model211ID       = 211 // single phase (AN or AB)
	model213ID       = 213 // wye-connect three phase (ABCN)
	meterModelLength = 124

	// BaseAddress is where the SunSpec block starts. SunSpec allows
	// 0, 40000, or 50000 - 40000 is the conventional choice and what
	// real Fronius meters use.
	BaseAddress = 40000

	notImplementedFloat32 = 0x7FC00000
)

// TotalRegisterCount is the size of one meter's full register image:
// SunS(2) + Model1 header(2)+body(65) + meter header(2)+body(124) + end(2).
const TotalRegisterCount = 2 + (2 + model1Length) + (2 + meterModelLength) + 2 // = 197

type meterPoint struct {
	name   string
	offset int
}

// meterPoints are the point offsets for model 211/212/213/214, taken
// verbatim from the official SunSpec Alliance model definition:
// https://github.com/sunspec/models/blob/master/smdx/smdx_00213.xml
var meterPoints = []meterPoint{
	{"A", 0}, {"AphA", 2}, {"AphB", 4}, {"AphC", 6},
	{"PhV", 8}, {"PhVphA", 10}, {"PhVphB", 12}, {"PhVphC", 14},
	{"PPV", 16}, {"PPVphAB", 18}, {"PPVphBC", 20}, {"PPVphCA", 22},
	{"Hz", 24},
	{"W", 26}, {"WphA", 28}, {"WphB", 30}, {"WphC", 32},
	{"VA", 34}, {"VAphA", 36}, {"VAphB", 38}, {"VAphC", 40},
	{"VAR", 42}, {"VARphA", 44}, {"VARphB", 46}, {"VARphC", 48},
	{"PF", 50}, {"PFphA", 52}, {"PFphB", 54}, {"PFphC", 56},
	{"TotWhExp", 58}, {"TotWhExpPhA", 60}, {"TotWhExpPhB", 62}, {"TotWhExpPhC", 64},
	{"TotWhImp", 66}, {"TotWhImpPhA", 68}, {"TotWhImpPhB", 70}, {"TotWhImpPhC", 72},
	{"TotVAhExp", 74}, {"TotVAhExpPhA", 76}, {"TotVAhExpPhB", 78}, {"TotVAhExpPhC", 80},
	{"TotVAhImp", 82}, {"TotVAhImpPhA", 84}, {"TotVAhImpPhB", 86}, {"TotVAhImpPhC", 88},
	{"TotVArhImpQ1", 90}, {"TotVArhImpQ1phA", 92}, {"TotVArhImpQ1phB", 94}, {"TotVArhImpQ1phC", 96},
	{"TotVArhImpQ2", 98}, {"TotVArhImpQ2phA", 100}, {"TotVArhImpQ2phB", 102}, {"TotVArhImpQ2phC", 104},
	{"TotVArhExpQ3", 106}, {"TotVArhExpQ3phA", 108}, {"TotVArhExpQ3phB", 110}, {"TotVArhExpQ3phC", 112},
	{"TotVArhExpQ4", 114}, {"TotVArhExpQ4phA", 116}, {"TotVArhExpQ4phB", 118}, {"TotVArhExpQ4phC", 120},
	// offset 122-123 is Evt (bitfield32); handled separately, always 0 (no events).
}

// encodeFloat32 packs a value into two big-endian 16-bit registers.
// A nil pointer (or NaN) encodes to SunSpec's "not implemented" quiet NaN.
func encodeFloat32(v *float64) (hi, lo uint16) {
	var raw uint32
	if v == nil || math.IsNaN(*v) {
		raw = notImplementedFloat32
	} else {
		raw = math.Float32bits(float32(*v))
	}
	return uint16(raw >> 16), uint16(raw & 0xFFFF)
}

// encodeString packs an ASCII string into lengthRegs registers, two
// characters per register (high byte first), truncated or null-padded
// to exactly fit. This is what the SunSpec spec itself specifies for
// string fields - kept here for reference/potential future use, but
// NOT used for the Common block string fields; see encodeStringPerReg.
func encodeString(s string, lengthRegs int) []uint16 {
	maxChars := lengthRegs * 2
	b := []byte(s)
	if len(b) > maxChars {
		b = b[:maxChars]
	}
	padded := make([]byte, maxChars)
	copy(padded, b)

	regs := make([]uint16, lengthRegs)
	for i := 0; i < lengthRegs; i++ {
		regs[i] = uint16(padded[i*2])<<8 | uint16(padded[i*2+1])
	}
	return regs
}

// encodeStringPerReg packs one ASCII character per register (each
// register's value is just the character's byte code, 0-255) rather
// than the SunSpec spec's nominal 2-characters-per-register packing.
// This halves the usable character capacity for a given register
// count, but it's what real Fronius firmware apparently actually
// expects for the Common block's Mn/Md/Opt/Vr/SN fields - confirmed
// by directly diffing our register output against TWO independent,
// real-world-verified reference implementations (a Python/pymodbus
// script and a Rust/tokio-modbus one), both of which use this exact
// same non-standard scheme rather than the spec's packed form.
func encodeStringPerReg(s string, lengthRegs int) []uint16 {
	maxChars := lengthRegs
	b := []byte(s)
	if len(b) > maxChars {
		b = b[:maxChars]
	}
	regs := make([]uint16, lengthRegs)
	for i, c := range b {
		regs[i] = uint16(c)
	}
	return regs
}

func buildModel1Block(manufacturer, model, options, version, serial string, deviceAddress uint16) []uint16 {
	regs := []uint16{model1ID, model1Length}
	regs = append(regs, encodeStringPerReg(manufacturer, 16)...)
	regs = append(regs, encodeStringPerReg(model, 16)...)
	regs = append(regs, encodeStringPerReg(options, 8)...)
	regs = append(regs, encodeStringPerReg(version, 8)...)
	regs = append(regs, encodeStringPerReg(serial, 16)...)
	regs = append(regs, deviceAddress) // DA - no trailing Pad register
	return regs
}

// buildMeterModelBlock builds a full meter block (model 211 or 213),
// including its ID/Length header. Both model IDs share the identical
// point layout - only the ID differs, plus which points the caller
// populated in `values` (nil = "not implemented").
func buildMeterModelBlock(modelID uint16, values map[string]*float64) []uint16 {
	body := make([]uint16, meterModelLength)
	for _, p := range meterPoints {
		hi, lo := encodeFloat32(values[p.name])
		body[p.offset] = hi
		body[p.offset+1] = lo
	}
	// Evt (bitfield32) - we never report any active events.
	body[122] = 0
	body[123] = 0

	regs := []uint16{modelID, meterModelLength}
	regs = append(regs, body...)
	return regs
}

// BuildRegisterMap builds the complete register image for one virtual
// SunSpec meter, ready to be sliced and served starting at BaseAddress.
func BuildRegisterMap(manufacturer, model, options, version, serial string, deviceAddress uint16, modelID uint16, values map[string]*float64) []uint16 {
	regs := []uint16{sunSHi, sunSLo}
	regs = append(regs, buildModel1Block(manufacturer, model, options, version, serial, deviceAddress)...)
	regs = append(regs, buildMeterModelBlock(modelID, values)...)
	regs = append(regs, 0xFFFF, 0x0000)
	return regs
}
