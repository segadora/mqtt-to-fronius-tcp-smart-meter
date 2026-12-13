package main

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func newTestServer(t *testing.T) *ModbusServer {
	t.Helper()

	store := NewValueStore()
	meter := &Meter{
		Config: MeterConfig{
			Name:      "Test",
			UnitID:    1,
			PhaseMode: "single_phase",
			Frequency: 50,
			PowerL1:   ValueSource{Topic: "power", Multiplier: 1},
		},
		Store: store,
	}
	store.set("power", "", 1234)
	return NewModbusServer(meter, false)
}

func TestHandlePDUReadHoldingRegisters(t *testing.T) {
	server := newTestServer(t)

	pdu := []byte{fcReadHoldingRegisters, 0x9C, 0x40, 0x00, 0x04} // address 40000, quantity 4
	resp := server.handlePDU("test", 1, pdu)

	if len(resp) != 2+4*2 {
		t.Fatalf("len(resp) = %d, want %d", len(resp), 2+4*2)
	}
	if resp[0] != fcReadHoldingRegisters {
		t.Errorf("function code = %d, want %d", resp[0], fcReadHoldingRegisters)
	}
	if resp[1] != 8 {
		t.Errorf("byte count = %d, want 8", resp[1])
	}

	want := []uint16{sunSHi, sunSLo, model1ID, model1Length}
	for i, w := range want {
		got := binary.BigEndian.Uint16(resp[2+i*2:])
		if got != w {
			t.Errorf("register %d = %04x, want %04x", i, got, w)
		}
	}
}

func TestHandlePDUAnswersAnyUnitID(t *testing.T) {
	server := newTestServer(t)
	pdu := []byte{fcReadHoldingRegisters, 0x9C, 0x40, 0x00, 0x02}

	// There is only one meter, so every unit ID gets the same answer.
	for _, unitID := range []uint8{0, 1, 42, 247} {
		resp := server.handlePDU("test", unitID, pdu)
		if resp[0] != fcReadHoldingRegisters {
			t.Errorf("unit %d: function code = %d, want %d", unitID, resp[0], fcReadHoldingRegisters)
		}
		if got := binary.BigEndian.Uint16(resp[2:]); got != sunSHi {
			t.Errorf("unit %d: first register = %04x, want %04x", unitID, got, sunSHi)
		}
	}
}

func TestHandlePDUSpecialProbeRegisters(t *testing.T) {
	server := newTestServer(t)

	// Address 0/quantity 2 is outside the SunSpec block, but real
	// Fronius firmware expects a hard 1, 0 here.
	resp := server.handlePDU("test", 1, []byte{fcReadHoldingRegisters, 0x00, 0x00, 0x00, 0x02})

	if resp[1] != 4 {
		t.Fatalf("byte count = %d, want 4", resp[1])
	}
	if got := binary.BigEndian.Uint16(resp[2:]); got != 1 {
		t.Errorf("register 0 = %d, want 1", got)
	}
	if got := binary.BigEndian.Uint16(resp[4:]); got != 0 {
		t.Errorf("register 1 = %d, want 0", got)
	}

	// A plain out-of-range read with no override stays zero.
	resp = server.handlePDU("test", 1, []byte{fcReadHoldingRegisters, 0x03, 0xE8, 0x00, 0x02}) // 1000
	if got := binary.BigEndian.Uint16(resp[2:]); got != 0 {
		t.Errorf("register 1000 = %d, want 0", got)
	}
}

func TestHandlePDUErrors(t *testing.T) {
	server := newTestServer(t)

	tests := []struct {
		name string
		pdu  []byte
		want []byte
	}{
		{
			name: "empty PDU",
			pdu:  nil,
			want: []byte{0x80, excServerDeviceFailure},
		},
		{
			name: "short read request",
			pdu:  []byte{fcReadHoldingRegisters, 0x9C, 0x40, 0x00},
			want: []byte{fcReadHoldingRegisters | 0x80, excIllegalDataValue},
		},
		{
			name: "zero quantity",
			pdu:  []byte{fcReadHoldingRegisters, 0x9C, 0x40, 0x00, 0x00},
			want: []byte{fcReadHoldingRegisters | 0x80, excIllegalDataValue},
		},
		{
			name: "quantity above 125",
			pdu:  []byte{fcReadHoldingRegisters, 0x9C, 0x40, 0x00, 0x7E},
			want: []byte{fcReadHoldingRegisters | 0x80, excIllegalDataValue},
		},
		{
			name: "unsupported function code",
			pdu:  []byte{0x06, 0x00, 0x01, 0x00, 0x02},
			want: []byte{0x06 | 0x80, excIllegalFunction},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := server.handlePDU("test", 1, tc.pdu)
			if len(resp) != len(tc.want) {
				t.Fatalf("resp = % x, want % x", resp, tc.want)
			}
			for i := range tc.want {
				if resp[i] != tc.want[i] {
					t.Fatalf("resp = % x, want % x", resp, tc.want)
				}
			}
		})
	}
}

func TestHandlePDUNilMeter(t *testing.T) {
	server := NewModbusServer(nil, false)

	resp := server.handlePDU("test", 1, []byte{fcReadHoldingRegisters, 0x9C, 0x40, 0x00, 0x02})
	want := []byte{fcReadHoldingRegisters | 0x80, excServerDeviceFailure}
	if len(resp) != len(want) || resp[0] != want[0] || resp[1] != want[1] {
		t.Errorf("resp = % x, want % x", resp, want)
	}
}

// parseDeviceIDObjects turns the object list of a Read Device
// Identification response into a map.
func parseDeviceIDObjects(t *testing.T, resp []byte) map[byte]string {
	t.Helper()

	if len(resp) < 7 {
		t.Fatalf("response too short: % x", resp)
	}
	count := int(resp[6])
	objects := make(map[byte]string, count)
	i := 7
	for n := 0; n < count; n++ {
		if i+2 > len(resp) {
			t.Fatalf("truncated object list: % x", resp)
		}
		id, length := resp[i], int(resp[i+1])
		i += 2
		if i+length > len(resp) {
			t.Fatalf("truncated object value: % x", resp)
		}
		objects[id] = string(resp[i : i+length])
		i += length
	}
	return objects
}

func TestHandlePDUReadDeviceIdentification(t *testing.T) {
	server := newTestServer(t)

	tests := []struct {
		name     string
		readCode byte
	}{
		{"basic", 0x01},
		{"regular", 0x02},
		{"extended", 0x03},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := server.handlePDU("test", 1, []byte{fcReadDeviceIdentification, meiTypeReadDeviceID, tc.readCode, 0x00})

			if resp[0] != fcReadDeviceIdentification || resp[1] != meiTypeReadDeviceID {
				t.Fatalf("header = % x, want 2b 0e", resp[:2])
			}
			if resp[2] != tc.readCode {
				t.Errorf("read code = %d, want %d", resp[2], tc.readCode)
			}
			if resp[6] != 3 {
				t.Errorf("object count = %d, want 3", resp[6])
			}

			objects := parseDeviceIDObjects(t, resp)
			if objects[0x00] != "Fronius" {
				t.Errorf("vendor = %q, want Fronius", objects[0x00])
			}
			if objects[0x01] != "Smart Meter 63A" {
				t.Errorf("product = %q, want Smart Meter 63A", objects[0x01])
			}
			if objects[0x02] != "1.0" {
				t.Errorf("revision = %q, want 1.0", objects[0x02])
			}
		})
	}
}

func TestHandlePDUReadDeviceIdentificationIndividual(t *testing.T) {
	server := newTestServer(t)

	// Read code 0x04 = individual access, object 0x01 (ProductCode).
	resp := server.handlePDU("test", 1, []byte{fcReadDeviceIdentification, meiTypeReadDeviceID, 0x04, 0x01})

	want := "Smart Meter 63A"
	if resp[0] != fcReadDeviceIdentification || resp[6] != 1 {
		t.Fatalf("unexpected header: % x", resp)
	}
	if resp[7] != 0x01 {
		t.Errorf("object id = %d, want 1", resp[7])
	}
	if resp[8] != byte(len(want)) || string(resp[9:]) != want {
		t.Errorf("value = %q, want %q", resp[9:], want)
	}
}

func TestHandlePDUReadDeviceIdentificationErrors(t *testing.T) {
	server := newTestServer(t)

	tests := []struct {
		name string
		pdu  []byte
		want []byte
	}{
		{
			name: "too short",
			pdu:  []byte{fcReadDeviceIdentification},
			want: []byte{fcReadDeviceIdentification | 0x80, excIllegalDataValue},
		},
		{
			name: "wrong MEI type",
			pdu:  []byte{fcReadDeviceIdentification, 0x0D, 0x01, 0x00},
			want: []byte{fcReadDeviceIdentification | 0x80, excIllegalDataValue},
		},
		{
			name: "unknown object",
			pdu:  []byte{fcReadDeviceIdentification, meiTypeReadDeviceID, 0x04, 0x03},
			want: []byte{fcReadDeviceIdentification | 0x80, excIllegalDataAddress},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := server.handlePDU("test", 1, tc.pdu)
			if len(resp) != len(tc.want) || resp[0] != tc.want[0] || resp[1] != tc.want[1] {
				t.Errorf("resp = % x, want % x", resp, tc.want)
			}
		})
	}
}

func TestModbusTCPRoundTrip(t *testing.T) {
	server := newTestServer(t)

	serverConn, clientConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()

	done := make(chan struct{})
	go func() {
		server.handleConn(serverConn)
		close(done)
	}()

	// MBAP header + FC3 PDU: transaction 1, protocol 0, length 6,
	// unit 7, read address 40000, quantity 2.
	request := []byte{
		0x00, 0x01, // transaction ID
		0x00, 0x00, // protocol ID
		0x00, 0x06, // length (unit + PDU)
		0x07,                   // unit ID
		fcReadHoldingRegisters, // function code
		0x9C, 0x40,             // address 40000
		0x00, 0x02, // quantity
	}
	if _, err := clientConn.Write(request); err != nil {
		t.Fatalf("writing request: %v", err)
	}

	if err := clientConn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("setting deadline: %v", err)
	}
	response := make([]byte, 7+1+1+2*2)
	if _, err := io.ReadFull(clientConn, response); err != nil {
		t.Fatalf("reading response: %v", err)
	}

	if got := binary.BigEndian.Uint16(response[0:2]); got != 1 {
		t.Errorf("transaction ID = %d, want 1", got)
	}
	if got := binary.BigEndian.Uint16(response[2:4]); got != 0 {
		t.Errorf("protocol ID = %d, want 0", got)
	}
	if got := binary.BigEndian.Uint16(response[4:6]); got != 7 {
		t.Errorf("length = %d, want 7", got)
	}
	if response[6] != 7 {
		t.Errorf("unit ID = %d, want 7", response[6])
	}
	if response[7] != fcReadHoldingRegisters || response[8] != 4 {
		t.Errorf("PDU header = % x, want 03 04", response[7:9])
	}
	if got := binary.BigEndian.Uint16(response[9:11]); got != sunSHi {
		t.Errorf("first register = %04x, want %04x", got, sunSHi)
	}
	if got := binary.BigEndian.Uint16(response[11:13]); got != sunSLo {
		t.Errorf("second register = %04x, want %04x", got, sunSLo)
	}

	// Closing the client ends the handler goroutine.
	_ = clientConn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleConn did not return after the client disconnected")
	}
}

func TestHandleConnRejectsBadLength(t *testing.T) {
	server := newTestServer(t)

	serverConn, clientConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()

	done := make(chan struct{})
	go func() {
		server.handleConn(serverConn)
		close(done)
	}()

	// length 0 is not a sane MBAP frame, so the connection is dropped.
	if _, err := clientConn.Write([]byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x01}); err != nil {
		t.Fatalf("writing request: %v", err)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleConn did not drop the connection after a bad length")
	}
}

func TestModbusServerStartStop(t *testing.T) {
	server := newTestServer(t)

	// Port 0 lets the OS pick a free port, so the test doesn't need 502.
	if err := server.Start("127.0.0.1", 0); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if server.listener == nil {
		t.Fatal("Start did not set a listener")
	}
	if err := server.Stop(); err != nil {
		t.Errorf("Stop: %v", err)
	}
}
