package main

import (
	"math"
	"testing"
	"time"
)

func newTestMeter(t *testing.T, cfg MeterConfig) (*Meter, *ValueStore) {
	t.Helper()

	store := NewValueStore()
	return &Meter{Config: cfg, Store: store}, store
}

func singlePhaseTestConfig() MeterConfig {
	return MeterConfig{
		Name:      "Workshop Plug",
		UnitID:    3,
		PhaseMode: "single_phase",
		Frequency: 50,
		VoltageL1: ValueSource{Topic: "v1", Multiplier: 1},
		CurrentL1: ValueSource{Topic: "i1", Multiplier: 1},
		PowerL1:   ValueSource{Topic: "w1", Multiplier: 1},
		EnergyImport: &ValueSource{
			Topic: "import", Multiplier: 1,
		},
		EnergyExport: &ValueSource{
			Topic: "export", Multiplier: 1,
		},
	}
}

func threePhaseTestConfig() MeterConfig {
	return MeterConfig{
		Name:      "Whole Home",
		UnitID:    1,
		PhaseMode: "three_phase",
		Frequency: 50,
		VoltageL1: ValueSource{Topic: "v1", Multiplier: 1},
		VoltageL2: ValueSource{Topic: "v2", Multiplier: 1},
		VoltageL3: ValueSource{Topic: "v3", Multiplier: 1},
		CurrentL1: ValueSource{Topic: "i1", Multiplier: 1},
		CurrentL2: ValueSource{Topic: "i2", Multiplier: 1},
		CurrentL3: ValueSource{Topic: "i3", Multiplier: 1},
		PowerL1:   ValueSource{Topic: "w1", Multiplier: 1},
		PowerL2:   ValueSource{Topic: "w2", Multiplier: 1},
		PowerL3:   ValueSource{Topic: "w3", Multiplier: 1},
	}
}

func wantPoint(t *testing.T, values map[string]*float64, name string, want float64) {
	t.Helper()

	got, ok := values[name]
	if !ok {
		t.Fatalf("point %q missing from values map", name)
	}
	if got == nil {
		t.Fatalf("point %q is nil, want %v", name, want)
	}
	if math.Abs(*got-want) > 1e-6 {
		t.Errorf("point %q = %v, want %v", name, *got, want)
	}
}

func TestComputeMeterValuesSinglePhase(t *testing.T) {
	meter, store := newTestMeter(t, singlePhaseTestConfig())
	store.set("v1", "", 230)
	store.set("i1", "", 5)
	store.set("w1", "", 1150)
	store.set("import", "", 1000)
	store.set("export", "", 200)

	values, modelID := meter.computeMeterValues()

	if modelID != model213ID {
		t.Errorf("model ID = %d, want %d (model 213 is sent even for single phase)", modelID, model213ID)
	}

	wantPoint(t, values, "A", 5)
	wantPoint(t, values, "AphA", 5)
	wantPoint(t, values, "AphB", 0)
	wantPoint(t, values, "AphC", 0)

	wantPoint(t, values, "PhV", 230)
	wantPoint(t, values, "PhVphA", 230)
	wantPoint(t, values, "PhVphB", 0)
	wantPoint(t, values, "PhVphC", 0)

	// Line-to-line is approximated from the single real L-N reading.
	wantPoint(t, values, "PPVphAB", 230*sqrt3)
	wantPoint(t, values, "PPV", 230*sqrt3)

	wantPoint(t, values, "Hz", 50)
	wantPoint(t, values, "W", 1150)
	wantPoint(t, values, "WphA", 1150)
	wantPoint(t, values, "WphB", 0)
	wantPoint(t, values, "VAR", 1150)

	wantPoint(t, values, "TotWhImp", 1000)
	wantPoint(t, values, "TotWhExp", 200)

	// Optional points we have no measurement for stay "not implemented".
	if v, ok := values["VA"]; ok {
		t.Errorf("VA = %v, want it to be absent (not implemented)", *v)
	}
}

func TestComputeMeterValuesThreePhase(t *testing.T) {
	meter, store := newTestMeter(t, threePhaseTestConfig())
	store.set("v1", "", 230)
	store.set("v2", "", 231)
	store.set("v3", "", 232)
	store.set("i1", "", 1)
	store.set("i2", "", 2)
	store.set("i3", "", 3)
	store.set("w1", "", 100)
	store.set("w2", "", 200)
	store.set("w3", "", 300)

	values, modelID := meter.computeMeterValues()

	if modelID != model213ID {
		t.Errorf("model ID = %d, want %d", modelID, model213ID)
	}

	wantPoint(t, values, "A", 6)
	wantPoint(t, values, "AphA", 1)
	wantPoint(t, values, "AphB", 2)
	wantPoint(t, values, "AphC", 3)

	wantPoint(t, values, "PhV", 231)
	wantPoint(t, values, "PhVphA", 230)
	wantPoint(t, values, "PhVphB", 231)
	wantPoint(t, values, "PhVphC", 232)

	// Balanced-wye approximation: each pair averages, then * sqrt(3);
	// the average of the three pairs' means is still 231.
	wantPoint(t, values, "PPV", 231*sqrt3)
	wantPoint(t, values, "PPVphAB", 230.5*sqrt3)
	wantPoint(t, values, "PPVphBC", 231.5*sqrt3)
	wantPoint(t, values, "PPVphCA", 231*sqrt3)

	wantPoint(t, values, "W", 600)
	wantPoint(t, values, "WphA", 100)
	wantPoint(t, values, "WphB", 200)
	wantPoint(t, values, "WphC", 300)
	wantPoint(t, values, "VAR", 600)

	// No energy sources: mandatory points report 0.
	wantPoint(t, values, "TotWhImp", 0)
	wantPoint(t, values, "TotWhExp", 0)
}

func TestComputeMeterValuesMissingDataIsZero(t *testing.T) {
	meter, _ := newTestMeter(t, singlePhaseTestConfig())

	values, _ := meter.computeMeterValues()

	for _, name := range []string{"A", "PhV", "PPV", "W", "VAR", "TotWhImp", "TotWhExp"} {
		wantPoint(t, values, name, 0)
	}
}

func TestComputeMeterValuesDerivesPowerFromEnergyImport(t *testing.T) {
	cfg := MeterConfig{
		Name:      "Energy Only",
		UnitID:    1,
		PhaseMode: "single_phase",
		Frequency: 50,
		EnergyImport: &ValueSource{
			Topic: "import", Multiplier: 1,
		},
	}
	meter, store := newTestMeter(t, cfg)
	// 1000 Wh consumed in one hour = 1000 W.
	setRateSamples(store, "import", "", 1000, 2000, time.Hour)

	values, _ := meter.computeMeterValues()

	wantPoint(t, values, "W", 1000)
	wantPoint(t, values, "WphA", 1000)
	wantPoint(t, values, "TotWhImp", 2000)
}

func TestComputeMeterValuesDerivesNegativePowerFromEnergyExport(t *testing.T) {
	cfg := MeterConfig{
		Name:      "Energy Only",
		UnitID:    1,
		PhaseMode: "single_phase",
		Frequency: 50,
		EnergyExport: &ValueSource{
			Topic: "export", Multiplier: 1,
		},
	}
	meter, store := newTestMeter(t, cfg)
	// 500 Wh exported in one hour = -500 W (SunSpec: export is negative).
	setRateSamples(store, "export", "", 1000, 1500, time.Hour)

	values, _ := meter.computeMeterValues()

	wantPoint(t, values, "W", -500)
	wantPoint(t, values, "TotWhExp", 1500)
}

func TestComputeMeterValuesDerivedPowerWaitsForStableSamples(t *testing.T) {
	cfg := MeterConfig{
		Name:      "Energy Only",
		UnitID:    1,
		PhaseMode: "single_phase",
		Frequency: 50,
		EnergyImport: &ValueSource{
			Topic: "import", Multiplier: 1,
		},
	}
	meter, store := newTestMeter(t, cfg)
	setRateSamples(store, "import", "", 1000, 1010, time.Second)

	values, _ := meter.computeMeterValues()

	// Too soon to trust a rate: fall back to a real 0, not a spike.
	wantPoint(t, values, "W", 0)
}

func TestCurrentRegistersIdentity(t *testing.T) {
	cfg := singlePhaseTestConfig()
	cfg.Name = "Workshop Plug" // longer than the 8 chars Opt can hold
	cfg.UnitID = 3
	meter, store := newTestMeter(t, cfg)
	store.set("w1", "", 1)

	regs := meter.CurrentRegisters()

	if len(regs) != TotalRegisterCount {
		t.Fatalf("len(regs) = %d, want %d", len(regs), TotalRegisterCount)
	}
	if got := decodePerRegString(regs[model1BodyStart : model1BodyStart+16]); got != "Fronius" {
		t.Errorf("Mn = %q, want Fronius", got)
	}
	if got := decodePerRegString(regs[model1BodyStart+16 : model1BodyStart+32]); got != "Smart Meter 63A" {
		t.Errorf("Md = %q, want Smart Meter 63A", got)
	}
	if got := decodePerRegString(regs[model1BodyStart+32 : model1BodyStart+40]); got != "Workshop" {
		t.Errorf("Opt = %q, want the 8-char truncation Workshop", got)
	}
	if got := decodePerRegString(regs[model1BodyStart+40 : model1BodyStart+48]); got != "1.0" {
		t.Errorf("Vr = %q, want 1.0", got)
	}
	if got := decodePerRegString(regs[model1BodyStart+48 : model1BodyStart+64]); got != "00000003" {
		t.Errorf("SN = %q, want 00000003", got)
	}
	if got := regs[model1BodyStart+64]; got != 3 {
		t.Errorf("DA = %d, want 3", got)
	}
	if got := regs[meterBlockStart]; got != model213ID {
		t.Errorf("model ID = %d, want %d", got, model213ID)
	}
}

func TestReadHoldingRegisters(t *testing.T) {
	cfg := singlePhaseTestConfig()
	meter, store := newTestMeter(t, cfg)
	store.set("w1", "", 1)

	tests := []struct {
		name    string
		address uint16
		qty     uint16
		want    []uint16
	}{
		{
			name:    "start of block",
			address: BaseAddress,
			qty:     4,
			want:    []uint16{sunSHi, sunSLo, model1ID, model1Length},
		},
		{
			name:    "leading out-of-range registers are zero",
			address: BaseAddress - 2,
			qty:     4,
			want:    []uint16{0, 0, sunSHi, sunSLo},
		},
		{
			name:    "entirely out of range high",
			address: BaseAddress + TotalRegisterCount,
			qty:     3,
			want:    []uint16{0, 0, 0},
		},
		{
			name:    "overruns the end with zeros",
			address: BaseAddress + TotalRegisterCount - 2,
			qty:     5,
			want:    []uint16{0xFFFF, 0, 0, 0, 0},
		},
		{
			name:    "entirely out of range low",
			address: 0,
			qty:     2,
			want:    []uint16{0, 0},
		},
		{
			name:    "zero quantity",
			address: BaseAddress,
			qty:     0,
			want:    []uint16{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := meter.ReadHoldingRegisters(tc.address, tc.qty)
			if len(got) != len(tc.want) {
				t.Fatalf("len = %d, want %d (got %v)", len(got), len(tc.want), got)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("reg[%d] = %04x, want %04x", i, got[i], tc.want[i])
				}
			}
		})
	}
}
