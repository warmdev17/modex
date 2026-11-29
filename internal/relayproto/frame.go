package relayproto

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	HeaderSize = 5
	MaxPayload = 64 * 1024

	FrameOpen       byte = 0x01
	FrameOpenOK     byte = 0x02
	FrameOpenErr    byte = 0x03
	FrameData       byte = 0x04
	FrameClose      byte = 0x05
	FrameDialPOP    byte = 0x06
	FramePing           byte = 0x07
	FramePong           byte = 0x08
	FrameHostUpdate     byte = 0x09
	FrameAuthorizedKeys byte = 0x0a
)

// Frame is a multiplexed binary message sent over the persistent Host <-> Edge POP WebSocket.
type Frame struct {
	Type     byte
	StreamID uint32
	Payload  []byte
}

func validFrameType(t byte) bool {
	return t >= FrameOpen && t <= FrameAuthorizedKeys
}

// Encode serializes f into [1B type][4B stream_id BE][payload].
func Encode(f Frame) ([]byte, error) {
	if !validFrameType(f.Type) {
		return nil, fmt.Errorf("invalid frame type 0x%02x", f.Type)
	}
	if len(f.Payload) > MaxPayload {
		return nil, fmt.Errorf("payload exceeds %d bytes", MaxPayload)
	}
	buf := make([]byte, HeaderSize+len(f.Payload))
	buf[0] = f.Type
	binary.BigEndian.PutUint32(buf[1:HeaderSize], f.StreamID)
	copy(buf[HeaderSize:], f.Payload)
	return buf, nil
}

// Decode parses a binary WebSocket message into a Frame.
func Decode(raw []byte) (Frame, error) {
	if len(raw) < HeaderSize {
		return Frame{}, errors.New("truncated relay frame")
	}
	t := raw[0]
	if !validFrameType(t) {
		return Frame{}, fmt.Errorf("unknown frame type 0x%02x", t)
	}
	payloadLen := len(raw) - HeaderSize
	if payloadLen > MaxPayload {
		return Frame{}, fmt.Errorf("frame payload exceeds %d bytes", MaxPayload)
	}
	payload := make([]byte, payloadLen)
	copy(payload, raw[HeaderSize:])
	return Frame{
		Type:     t,
		StreamID: binary.BigEndian.Uint32(raw[1:HeaderSize]),
		Payload:  payload,
	}, nil
}
