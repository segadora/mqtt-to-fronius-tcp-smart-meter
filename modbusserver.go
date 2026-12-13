package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
)

// ModbusServer is a deliberately minimal Modbus TCP server implementing
// only what SunSpec meters are read with: function code 3 (Read
// Holding Registers). This project originally used a third-party
// Modbus library (pymodbus, in an earlier Python version) and hit
// several real bugs in its newer internals around register encoding.
// Function code 3 is simple enough (MBAP header + 5-byte request PDU)
// that hand-rolling it directly is both less code and more predictable
// than depending on a framework for it.
type ModbusServer struct {
	meter    *Meter
	listener net.Listener
	// Debug gates verbose per-connection/per-request logging (which is
	// otherwise very noisy - one line per Modbus read). The one-time
	// "listening on ..." startup line is not gated by this.
	Debug bool
}

// Modbus exception codes (returned as the second byte of an error
// response, after function_code | 0x80).
const (
	excIllegalFunction     = 0x01
	excIllegalDataAddress  = 0x02
	excIllegalDataValue    = 0x03
	excServerDeviceFailure = 0x04
)

const (
	fcReadHoldingRegisters     = 0x03
	fcReadDeviceIdentification = 0x2B
	meiTypeReadDeviceID        = 0x0E
)

// Basic Read Device Identification objects (category "basic": object
// IDs 0x00-0x02). Some Modbus TCP clients use this function to
// validate a device is real/well-behaved before trusting its data -
// we didn't originally implement it (only holding-register reads,
// which is all SunSpec strictly needs), which may be why a device that
// answers SunSpec reads perfectly still isn't detected by some clients.
var deviceIDObjects = map[byte]string{
	0x00: "Fronius",         // VendorName
	0x01: "Smart Meter 63A", // ProductCode
	0x02: "1.0",             // MajorMinorRevision
}

// specialProbeRegisters overrides specific low, pre-SunSpec register
// addresses that real Fronius firmware reads as part of its detection
// sequence. Confirmed correct against the actual source of a verified,
// real-world-working implementation (Ralim/fronius_meter_emulation,
// Rust): it explicitly serves 0 at registers 0, 1, 11, 12, 768, 1706,
// 50000, and 50001 - not an error, and not some other placeholder
// value. Our default zero-fill for anything outside the main SunSpec
// block already produces the same result; this map exists so specific
// addresses can be overridden individually if that ever needs to
// change, without touching the main block logic.
var specialProbeRegisters = map[uint16]uint16{
	0:     1,
	1:     0,
	11:    0,
	12:    0,
	768:   0,
	1706:  0,
	50000: 0,
	50001: 0,
}

func NewModbusServer(meter *Meter, debug bool) *ModbusServer {
	return &ModbusServer{meter: meter, Debug: debug}
}

// Start begins listening for TCP connections; each connection is
// handled on its own goroutine. Returns once the listener is bound
// (does not block for the server's lifetime - call Stop to shut down).
func (s *ModbusServer) Start(host string, port int) error {
	addr := fmt.Sprintf("%s:%d", host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.listener = ln
	go s.acceptLoop()
	log.Printf("Modbus TCP server listening on %s", addr)
	return nil
}

func (s *ModbusServer) Stop() error {
	if s.listener == nil {
		return nil
	}
	return s.listener.Close()
}

func (s *ModbusServer) acceptLoop() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			// Listener closed (normal shutdown) or a transient accept
			// error; either way, stop accepting.
			return
		}
		go s.handleConn(conn)
	}
}

// handleConn serves requests on one client connection until it
// disconnects or sends something malformed enough that we can't safely
// keep parsing the stream.
func (s *ModbusServer) handleConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	remote := conn.RemoteAddr().String()
	if s.Debug {
		log.Printf("Modbus client connected: %s", remote)
		defer log.Printf("Modbus client disconnected: %s", remote)
	}

	header := make([]byte, 7) // MBAP header: transaction id(2) protocol id(2) length(2) unit id(1)
	for {
		if _, err := io.ReadFull(conn, header); err != nil {
			return // connection closed or errored - done
		}

		transactionID := binary.BigEndian.Uint16(header[0:2])
		// protocolID (header[2:4]) is always 0 for Modbus TCP; ignored.
		length := binary.BigEndian.Uint16(header[4:6])
		unitID := header[6]

		if length < 1 || length > 253 {
			return // not a sane Modbus TCP frame; drop the connection
		}

		pdu := make([]byte, length-1) // length includes the unit id byte we already read
		if _, err := io.ReadFull(conn, pdu); err != nil {
			return
		}

		response := s.handlePDU(remote, unitID, pdu)

		respHeader := make([]byte, 7)
		binary.BigEndian.PutUint16(respHeader[0:2], transactionID)
		binary.BigEndian.PutUint16(respHeader[2:4], 0)
		binary.BigEndian.PutUint16(respHeader[4:6], uint16(len(response)+1))
		respHeader[6] = unitID

		if _, err := conn.Write(respHeader); err != nil {
			return
		}
		if _, err := conn.Write(response); err != nil {
			return
		}
	}
}

// handlePDU processes one request PDU and returns the response PDU
// (not including the MBAP header, which the caller adds). `remote` is
// only used for logging.
func (s *ModbusServer) handlePDU(remote string, unitID uint8, pdu []byte) []byte {
	if len(pdu) < 1 {
		return []byte{0x80, excServerDeviceFailure}
	}
	functionCode := pdu[0]

	switch functionCode {
	case fcReadHoldingRegisters:
		if len(pdu) < 5 {
			if s.Debug {
				log.Printf("[%s] unit=%d FC=%d: malformed request (too short)", remote, unitID, functionCode)
			}
			return []byte{functionCode | 0x80, excIllegalDataValue}
		}
		address := binary.BigEndian.Uint16(pdu[1:3])
		quantity := binary.BigEndian.Uint16(pdu[3:5])
		if s.Debug {
			log.Printf("[%s] unit=%d FC=%d (Read Holding Registers) address=%d quantity=%d", remote, unitID, functionCode, address, quantity)
		}
		if quantity < 1 || quantity > 125 {
			return []byte{functionCode | 0x80, excIllegalDataValue}
		}

		// There is exactly one meter, so it answers whatever unit ID a
		// client happens to query - matching the leniency real SunSpec
		// clients seem to expect/tolerate.
		if s.meter == nil {
			return []byte{functionCode | 0x80, excServerDeviceFailure}
		}

		values := s.meter.ReadHoldingRegisters(address, quantity)
		for i := range values {
			if v, ok := specialProbeRegisters[address+uint16(i)]; ok {
				values[i] = v
			}
		}
		data := make([]byte, 1+len(values)*2)
		data[0] = byte(len(values) * 2)
		for i, v := range values {
			binary.BigEndian.PutUint16(data[1+i*2:], v)
		}
		return append([]byte{functionCode}, data...)

	case fcReadDeviceIdentification:
		if s.Debug {
			log.Printf("[%s] unit=%d FC=%d (Read Device Identification) raw=% x", remote, unitID, functionCode, pdu)
		}
		return s.handleReadDeviceIdentification(pdu)

	default:
		// We only ever need to serve reads; anything else (writes,
		// diagnostics, etc.) is politely declined rather than crashing
		// or hanging the connection.
		log.Printf("[%s] unit=%d FC=%d: unsupported function code, raw=% x", remote, unitID, functionCode, pdu)
		return []byte{functionCode | 0x80, excIllegalFunction}
	}
}

// handleReadDeviceIdentification answers Modbus function 0x2B (MEI
// type 0x0E) - some clients use this to validate a device before
// trusting its data. We only support the 3 "basic" objects
// (VendorName, ProductCode, MajorMinorRevision); "individual access"
// requests for anything else get an illegal-data-address exception.
func (s *ModbusServer) handleReadDeviceIdentification(pdu []byte) []byte {
	if len(pdu) < 4 || pdu[1] != meiTypeReadDeviceID {
		return []byte{fcReadDeviceIdentification | 0x80, excIllegalDataValue}
	}
	readCode := pdu[2]
	requestedObjectID := pdu[3]

	// Individual access: return exactly the one object asked for.
	if readCode == 0x04 {
		value, ok := deviceIDObjects[requestedObjectID]
		if !ok {
			return []byte{fcReadDeviceIdentification | 0x80, excIllegalDataAddress}
		}
		resp := []byte{fcReadDeviceIdentification, meiTypeReadDeviceID, readCode, 0x01, 0x00, 0x00, 0x01}
		resp = append(resp, requestedObjectID, byte(len(value)))
		resp = append(resp, []byte(value)...)
		return resp
	}

	// Basic/regular/extended: return all 3 basic objects in order.
	resp := []byte{fcReadDeviceIdentification, meiTypeReadDeviceID, readCode, 0x01, 0x00, 0x00, byte(len(deviceIDObjects))}
	for id := byte(0x00); id <= 0x02; id++ {
		value := deviceIDObjects[id]
		resp = append(resp, id, byte(len(value)))
		resp = append(resp, []byte(value)...)
	}
	return resp
}
