package kiro

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
)

const (
	eventStreamPreludeSize = 12
	eventStreamMinSize     = 16
	eventStreamMaxSize     = 16 * 1024 * 1024
)

var errEventStreamNeedMoreData = errors.New("kiro event stream: need more data")

type EventFrame struct {
	Headers map[string]string
	Payload []byte
}

type EventStreamDecoder struct {
	buffer []byte
}

func (d *EventStreamDecoder) Feed(data []byte) ([]EventFrame, error) {
	if len(data) > 0 {
		d.buffer = append(d.buffer, data...)
	}
	var frames []EventFrame
	for len(d.buffer) > 0 {
		frame, consumed, err := decodeOneEventFrame(d.buffer)
		if err != nil {
			if errors.Is(err, errEventStreamNeedMoreData) {
				break
			}
			return nil, err
		}
		frames = append(frames, frame)
		d.buffer = d.buffer[consumed:]
	}
	return frames, nil
}

func (f EventFrame) MessageType() string {
	return f.Headers[":message-type"]
}

func (f EventFrame) EventType() string {
	return f.Headers[":event-type"]
}

func DecodeEventStream(data []byte) ([]EventFrame, error) {
	var frames []EventFrame
	for len(data) > 0 {
		frame, consumed, err := decodeOneEventFrame(data)
		if err != nil {
			if errors.Is(err, errEventStreamNeedMoreData) {
				return frames, nil
			}
			return nil, err
		}
		frames = append(frames, frame)
		data = data[consumed:]
	}
	return frames, nil
}

func LooksLikeEventStream(data []byte) bool {
	if len(data) < eventStreamMinSize {
		return false
	}
	totalLength := binary.BigEndian.Uint32(data[0:4])
	headerLength := binary.BigEndian.Uint32(data[4:8])
	if totalLength < eventStreamMinSize || totalLength > eventStreamMaxSize || int(totalLength) > len(data) {
		return false
	}
	if headerLength > totalLength-eventStreamMinSize {
		return false
	}
	expected := binary.BigEndian.Uint32(data[8:12])
	return crc32.ChecksumIEEE(data[:8]) == expected
}

func decodeOneEventFrame(data []byte) (EventFrame, int, error) {
	if len(data) < eventStreamPreludeSize {
		return EventFrame{}, 0, errEventStreamNeedMoreData
	}
	totalLength := binary.BigEndian.Uint32(data[0:4])
	headerLength := binary.BigEndian.Uint32(data[4:8])
	if totalLength < eventStreamMinSize {
		return EventFrame{}, 0, fmt.Errorf("kiro event stream: message too small: %d", totalLength)
	}
	if totalLength > eventStreamMaxSize {
		return EventFrame{}, 0, fmt.Errorf("kiro event stream: message too large: %d", totalLength)
	}
	if int(totalLength) > len(data) {
		return EventFrame{}, 0, errEventStreamNeedMoreData
	}
	if headerLength > totalLength-eventStreamMinSize {
		return EventFrame{}, 0, fmt.Errorf("kiro event stream: header length exceeds message bounds")
	}
	preludeCRC := binary.BigEndian.Uint32(data[8:12])
	if actual := crc32.ChecksumIEEE(data[:8]); actual != preludeCRC {
		return EventFrame{}, 0, fmt.Errorf("kiro event stream: prelude crc mismatch")
	}
	total := int(totalLength)
	messageCRC := binary.BigEndian.Uint32(data[total-4 : total])
	if actual := crc32.ChecksumIEEE(data[:total-4]); actual != messageCRC {
		return EventFrame{}, 0, fmt.Errorf("kiro event stream: message crc mismatch")
	}
	headersStart := eventStreamPreludeSize
	headersEnd := headersStart + int(headerLength)
	payloadEnd := total - 4
	headers, err := parseEventHeaders(data[headersStart:headersEnd])
	if err != nil {
		return EventFrame{}, 0, err
	}
	payload := append([]byte(nil), data[headersEnd:payloadEnd]...)
	return EventFrame{Headers: headers, Payload: payload}, total, nil
}

func parseEventHeaders(data []byte) (map[string]string, error) {
	headers := make(map[string]string)
	for offset := 0; offset < len(data); {
		nameLen := int(data[offset])
		offset++
		if nameLen == 0 || offset+nameLen > len(data) {
			return nil, fmt.Errorf("kiro event stream: invalid header name")
		}
		name := string(data[offset : offset+nameLen])
		offset += nameLen
		if offset >= len(data) {
			return nil, fmt.Errorf("kiro event stream: missing header value type")
		}
		valueType := data[offset]
		offset++
		value, consumed, err := parseEventHeaderValue(valueType, data[offset:])
		if err != nil {
			return nil, err
		}
		offset += consumed
		if value != "" {
			headers[name] = value
		}
	}
	return headers, nil
}

func parseEventHeaderValue(valueType byte, data []byte) (string, int, error) {
	switch valueType {
	case 0, 1:
		return "", 0, nil
	case 2:
		if len(data) < 1 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete byte header")
		}
		return "", 1, nil
	case 3:
		if len(data) < 2 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete short header")
		}
		return "", 2, nil
	case 4:
		if len(data) < 4 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete integer header")
		}
		return "", 4, nil
	case 5, 8:
		if len(data) < 8 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete long header")
		}
		return "", 8, nil
	case 6:
		if len(data) < 2 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete byte array header")
		}
		length := int(binary.BigEndian.Uint16(data[:2]))
		if len(data) < 2+length {
			return "", 0, fmt.Errorf("kiro event stream: incomplete byte array header value")
		}
		return "", 2 + length, nil
	case 7:
		if len(data) < 2 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete string header")
		}
		length := int(binary.BigEndian.Uint16(data[:2]))
		if len(data) < 2+length {
			return "", 0, fmt.Errorf("kiro event stream: incomplete string header value")
		}
		return string(data[2 : 2+length]), 2 + length, nil
	case 9:
		if len(data) < 16 {
			return "", 0, fmt.Errorf("kiro event stream: incomplete uuid header")
		}
		return "", 16, nil
	default:
		return "", 0, fmt.Errorf("kiro event stream: unknown header value type %d", valueType)
	}
}
