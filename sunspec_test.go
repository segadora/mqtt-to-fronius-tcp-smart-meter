package main

import (
	"math"
	"testing"
)

// model1BodyStart is where the Common block's body begins: after the
// SunS marker (2) and the model 1 ID/length header (2).
const model1BodyStart = 4

// meterBlockStart is where the meter model block begins: SunS (2) +
// model 1 header (2) + model 1 body (65).
const meterBlockStart = 2 + 2 + model1Length

const meterBodyStart = meterBlockStart + 2

func decodeFloat32Regs(hi, lo uint16) float32 {
	return math.Float32frombits(uint32(hi)<<16 | uint32(lo))
}

// decodePerRegString reads back a string encoded by encodeStringPerReg.
func decodePerRegString(regs []uint16) string {
	var b []byte
	for _, r := range regs {
		if r == 0 {
			break
		}
		b = append(b, byte(r))
	}
	return string(b)
}

// meterPointRegs returns the two registers holding a named meter point
// in a full register image built by BuildRegisterMap.
func meterPointRegs(t *testing.T, regs []uint16, name string) (uint16, uint16) {
	t.Helper()

	for _, p := range meterPoints {
		if p.name == name {
			i := meterBodyStart + p.offset
			return regs[i], regs[i+1]
		}
	}
	t.Fatalf("unknown meter point %q", name)
	return 0, 0
}

func TestEncodeFloat32(t *testing.T) {
	tests := []struct {
		name    string
		value   *float64
		wantRaw uint32
	}{
		{"nil is not implemented", nil, notImplementedFloat32},
		{"NaN is not implemented", ptrOf(math.NaN()), notImplementedFloat32},
		{"zero", ptrOf(0), 0},
		{"positive", ptrOf(230.5), math.Float32bits(230.5)},
		{"negative", ptrOf(-1234.5), math.Float32bits(-1234.5)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hi, lo := encodeFloat32(tc.value)
			got := uint32(hi)<<16 | uint32(lo)
			if got != tc.wantRaw {
				t.Errorf("raw = %#08x, want %#08x", got, tc.wantRaw)
			}
			if tc.value != nil && !math.IsNaN(*tc.value) {
				if decoded := decodeFloat32Regs(hi, lo); decoded != float32(*tc.value) {
					t.Errorf("decoded = %v, want %v", decoded, float32(*tc.value))
				}
			}
		})
	}
}

func TestEncodeString(t *testing.T) {
	tests := []struct {
		name  string
		input string
		regs  int
		want  []uint16
	}{
		{"empty", "", 2, []uint16{0, 0}},
		{"packs two chars per register", "AB", 2, []uint16{0x4142, 0}},
		{"exact fit", "ABCD", 2, []uint16{0x4142, 0x4344}},
		{"truncates", "ABCDEF", 2, []uint16{0x4142, 0x4344}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := encodeString(tc.input, tc.regs)
			if len(got) != len(tc.want) {
				t.Fatalf("len = %d, want %d", len(got), len(tc.want))
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("regs = %#v, want %#v", got, tc.want)
					break
				}
			}
		})
	}
}

func TestEncodeStringPerReg(t *testing.T) {
	got := encodeStringPerReg("Fronius", 16)
	if len(got) != 16 {
		t.Fatalf("len = %d, want 16", len(got))
	}
	if got[0] != 'F' || got[6] != 's' || got[7] != 0 {
		t.Errorf("one character per register expected, got %#v", got)
	}
	if s := decodePerRegString(got); s != "Fronius" {
		t.Errorf("round trip = %q, want Fronius", s)
	}

	// Longer than the register count: truncated, not packed.
	got = encodeStringPerReg("Smart Meter 63A", 8)
	if s := decodePerRegString(got); s != "Smart Me" {
		t.Errorf("truncated = %q, want %q", s, "Smart Me")
	}
}

func TestBuildRegisterMapLayout(t *testing.T) {
	values := map[string]*float64{
		"A":        ptrOf(12.5),
		"PhV":      ptrOf(230),
		"W":        ptrOf(-450.25),
		"TotWhImp": ptrOf(123456),
	}

	regs := BuildRegisterMap("Fronius", "Smart Meter 63A", "Test", "1.0", "00000042", 42, model213ID, values)

	if len(regs) != TotalRegisterCount {
		t.Fatalf("len(regs) = %d, want TotalRegisterCount (%d)", len(regs), TotalRegisterCount)
	}

	// SunS marker.
	if regs[0] != sunSHi || regs[1] != sunSLo {
		t.Errorf("marker = %04x %04x, want %04x %04x", regs[0], regs[1], sunSHi, sunSLo)
	}

	// Model 1 header: Fronius-specific 65-register body, no Pad.
	if regs[2] != model1ID || regs[3] != 65 {
		t.Errorf("model 1 header = %d/%d, want %d/65", regs[2], regs[3], model1ID)
	}

	// Common block strings, one character per register.
	manufacturer := regs[model1BodyStart : model1BodyStart+16]
	model := regs[model1BodyStart+16 : model1BodyStart+32]
	options := regs[model1BodyStart+32 : model1BodyStart+40]
	version := regs[model1BodyStart+40 : model1BodyStart+48]
	serial := regs[model1BodyStart+48 : model1BodyStart+64]
	deviceAddress := regs[model1BodyStart+64]

	if got := decodePerRegString(manufacturer); got != "Fronius" {
		t.Errorf("Mn = %q, want Fronius", got)
	}
	if got := decodePerRegString(model); got != "Smart Meter 63A" {
		t.Errorf("Md = %q, want Smart Meter 63A", got)
	}
	if got := decodePerRegString(options); got != "Test" {
		t.Errorf("Opt = %q, want Test", got)
	}
	if got := decodePerRegString(version); got != "1.0" {
		t.Errorf("Vr = %q, want 1.0", got)
	}
	if got := decodePerRegString(serial); got != "00000042" {
		t.Errorf("SN = %q, want 00000042", got)
	}
	if deviceAddress != 42 {
		t.Errorf("DA = %d, want 42", deviceAddress)
	}

	// Meter model header.
	if regs[meterBlockStart] != model213ID || regs[meterBlockStart+1] != meterModelLength {
		t.Errorf("meter header = %d/%d, want %d/%d",
			regs[meterBlockStart], regs[meterBlockStart+1], model213ID, meterModelLength)
	}

	// A few point values, including one offset past the first few.
	wantPoints := map[string]float64{
		"A":        12.5,
		"PhV":      230,
		"W":        -450.25,
		"TotWhImp": 123456,
	}
	for name, want := range wantPoints {
		hi, lo := meterPointRegs(t, regs, name)
		if got := decodeFloat32Regs(hi, lo); math.Abs(float64(got)-want) > 1e-6 {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}

	// Points not present in the map are "not implemented" (NaN).
	hi, lo := meterPointRegs(t, regs, "Hz")
	if raw := uint32(hi)<<16 | uint32(lo); raw != notImplementedFloat32 {
		t.Errorf("unset Hz raw = %#08x, want not-implemented %#08x", raw, notImplementedFloat32)
	}

	// Evt (bitfield32 at the end of the body) is always zero.
	evtHi := regs[meterBodyStart+122]
	evtLo := regs[meterBodyStart+123]
	if evtHi != 0 || evtLo != 0 {
		t.Errorf("Evt = %d/%d, want 0/0", evtHi, evtLo)
	}

	// End-of-models marker.
	if regs[len(regs)-2] != 0xFFFF || regs[len(regs)-1] != 0x0000 {
		t.Errorf("end marker = %04x %04x, want ffff 0000", regs[len(regs)-2], regs[len(regs)-1])
	}
}

func TestBuildRegisterMapSinglePhaseModelID(t *testing.T) {
	regs := BuildRegisterMap("Fronius", "Smart Meter 63A", "", "1.0", "00000001", 1, model211ID, nil)

	if len(regs) != TotalRegisterCount {
		t.Fatalf("len(regs) = %d, want %d", len(regs), TotalRegisterCount)
	}
	if regs[meterBlockStart] != model211ID {
		t.Errorf("model ID = %d, want %d", regs[meterBlockStart], model211ID)
	}
}
