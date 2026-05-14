package kiro

import (
	"encoding/binary"
	"hash/crc32"
	"testing"
)

func TestDecodeEventStream(t *testing.T) {
	data := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`))
	frames, err := DecodeEventStream(data)
	if err != nil {
		t.Fatalf("DecodeEventStream() error = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frames length = %d, want 1", len(frames))
	}
	if got := frames[0].MessageType(); got != "event" {
		t.Fatalf("MessageType() = %q, want event", got)
	}
	if got := frames[0].EventType(); got != "assistantResponseEvent" {
		t.Fatalf("EventType() = %q", got)
	}
	if string(frames[0].Payload) != `{"content":"hello"}` {
		t.Fatalf("payload = %s", frames[0].Payload)
	}
}

func TestDecodeEventStreamRejectsBadCRC(t *testing.T) {
	data := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`))
	data[len(data)-1] ^= 0xff
	if _, err := DecodeEventStream(data); err == nil {
		t.Fatalf("DecodeEventStream() error is nil, want crc error")
	}
}

func TestDecodeEventStreamIgnoresTrailingPartialFrame(t *testing.T) {
	first := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`))
	second := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"world"}`))
	data := append(append([]byte(nil), first...), second[:len(second)-5]...)
	frames, err := DecodeEventStream(data)
	if err != nil {
		t.Fatalf("DecodeEventStream() error = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frames length = %d, want 1", len(frames))
	}
	if string(frames[0].Payload) != `{"content":"hello"}` {
		t.Fatalf("payload = %s", frames[0].Payload)
	}
}

func TestDecodeEventStreamIgnoresOnlyPartialFrame(t *testing.T) {
	data := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`))
	frames, err := DecodeEventStream(data[:len(data)-5])
	if err != nil {
		t.Fatalf("DecodeEventStream() error = %v", err)
	}
	if len(frames) != 0 {
		t.Fatalf("frames length = %d, want 0", len(frames))
	}
}

func TestDecodeEventStreamRejectsBadCRCAfterGoodFrame(t *testing.T) {
	first := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`))
	second := testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"world"}`))
	second[len(second)-1] ^= 0xff
	data := append(append([]byte(nil), first...), second...)
	if _, err := DecodeEventStream(data); err == nil {
		t.Fatalf("DecodeEventStream() error is nil, want crc error")
	}
}

func testEventFrame(t *testing.T, eventType string, payload []byte) []byte {
	t.Helper()
	headers := append(testStringHeader(":message-type", "event"), testStringHeader(":event-type", eventType)...)
	totalLength := eventStreamPreludeSize + len(headers) + len(payload) + 4
	frame := make([]byte, totalLength)
	binary.BigEndian.PutUint32(frame[0:4], uint32(totalLength))
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(headers)))
	binary.BigEndian.PutUint32(frame[8:12], crc32.ChecksumIEEE(frame[:8]))
	copy(frame[12:], headers)
	copy(frame[12+len(headers):], payload)
	binary.BigEndian.PutUint32(frame[totalLength-4:], crc32.ChecksumIEEE(frame[:totalLength-4]))
	return frame
}

func testStringHeader(name, value string) []byte {
	out := []byte{byte(len(name))}
	out = append(out, []byte(name)...)
	out = append(out, 7)
	valueBytes := []byte(value)
	length := make([]byte, 2)
	binary.BigEndian.PutUint16(length, uint16(len(valueBytes)))
	out = append(out, length...)
	out = append(out, valueBytes...)
	return out
}
