package xray

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const (
	wireVarint uint64 = 0
	wireI64    uint64 = 1
	wireBytes  uint64 = 2
	wireI32    uint64 = 5

	grpcFrameHeaderLen = 5
	grpcIdentityFlag   = 0
)

type counterSample struct {
	name  string
	value int64
}

// packGRPCMessage wraps a serialized protobuf payload in an uncompressed gRPC
// length-prefixed frame.
func packGRPCMessage(msg []byte) []byte {
	frame := make([]byte, grpcFrameHeaderLen+len(msg))
	frame[0] = grpcIdentityFlag
	binary.BigEndian.PutUint32(frame[1:grpcFrameHeaderLen], uint32(len(msg)))
	copy(frame[grpcFrameHeaderLen:], msg)
	return frame
}

// unpackGRPCMessages extracts all uncompressed length-prefixed messages from a
// gRPC response body.
func unpackGRPCMessages(body []byte) ([][]byte, error) {
	var msgs [][]byte
	rest := body
	for len(rest) > 0 {
		if len(rest) < grpcFrameHeaderLen {
			return nil, errors.New("grpc frame header truncated")
		}
		if rest[0] != grpcIdentityFlag {
			return nil, errors.New("grpc compression unsupported")
		}
		length := uint64(binary.BigEndian.Uint32(rest[1:grpcFrameHeaderLen]))
		rest = rest[grpcFrameHeaderLen:]
		if length > uint64(len(rest)) {
			return nil, errors.New("grpc frame body truncated")
		}
		n := int(length)
		msgs = append(msgs, rest[:n])
		rest = rest[n:]
	}
	return msgs, nil
}

// protoWriter builds small protobuf payloads without generated types.
type protoWriter struct {
	buf []byte
}

func (w *protoWriter) tag(fieldNum uint64, wireType uint64) {
	w.buf = binary.AppendUvarint(w.buf, (fieldNum<<3)|wireType)
}

func (w *protoWriter) stringField(fieldNum uint64, val string) {
	w.tag(fieldNum, wireBytes)
	w.buf = binary.AppendUvarint(w.buf, uint64(len(val)))
	w.buf = append(w.buf, val...)
}

func (w *protoWriter) bytesField(fieldNum uint64, val []byte) {
	w.tag(fieldNum, wireBytes)
	w.buf = binary.AppendUvarint(w.buf, uint64(len(val)))
	w.buf = append(w.buf, val...)
}

func (w *protoWriter) varintField(fieldNum uint64, val uint64) {
	w.tag(fieldNum, wireVarint)
	w.buf = binary.AppendUvarint(w.buf, val)
}

func (w *protoWriter) boolField(fieldNum uint64, val bool) {
	if val {
		w.varintField(fieldNum, 1)
	}
}

// protoReader walks a protobuf byte slice with overflow-safe bounds checks.
type protoReader struct {
	data []byte
}

func (r *protoReader) done() bool {
	return len(r.data) == 0
}

func (r *protoReader) nextTag() (fieldNum uint64, wireType uint64, err error) {
	key, err := r.varint()
	if err != nil {
		return 0, 0, fmt.Errorf("proto tag: %w", err)
	}
	fieldNum = key >> 3
	if fieldNum == 0 {
		return 0, 0, errors.New("proto tag: zero field number")
	}
	return fieldNum, key & 0x07, nil
}

func (r *protoReader) varint() (uint64, error) {
	val, n := binary.Uvarint(r.data)
	if n <= 0 {
		return 0, errors.New("invalid or truncated varint")
	}
	r.data = r.data[n:]
	return val, nil
}

func (r *protoReader) bytes() ([]byte, error) {
	length, err := r.varint()
	if err != nil {
		return nil, fmt.Errorf("proto length: %w", err)
	}
	if length > uint64(len(r.data)) {
		return nil, errors.New("proto length exceeds remaining buffer")
	}
	n := int(length)
	chunk := r.data[:n]
	r.data = r.data[n:]
	return chunk, nil
}

func (r *protoReader) skip(wireType uint64) error {
	switch wireType {
	case wireVarint:
		_, err := r.varint()
		return err
	case wireI64:
		if len(r.data) < 8 {
			return errors.New("proto fixed64 truncated")
		}
		r.data = r.data[8:]
		return nil
	case wireBytes:
		_, err := r.bytes()
		return err
	case wireI32:
		if len(r.data) < 4 {
			return errors.New("proto fixed32 truncated")
		}
		r.data = r.data[4:]
		return nil
	default:
		return fmt.Errorf("proto wire type %d unsupported", wireType)
	}
}

func marshalNamedResetRequest(text string, reset bool) []byte {
	var w protoWriter
	if text != "" {
		w.stringField(1, text)
	}
	w.boolField(2, reset)
	return w.buf
}

func marshalQueryStatsResponse(items []TrafficStat) []byte {
	var out protoWriter
	appendCounter := func(scopeType, scopeKey, dir string, value int64) {
		if value == 0 {
			return
		}
		scope := scopeType
		if scopeType == ScopeClient {
			scope = "user"
		}
		name := strings.Join([]string{scope, scopeKey, "traffic", dir}, ">>>")
		var entry protoWriter
		entry.stringField(1, name)
		entry.varintField(2, uint64(value))
		out.bytesField(1, entry.buf)
	}
	for _, item := range items {
		appendCounter(item.ScopeType, item.ScopeKey, "uplink", item.Uplink)
		appendCounter(item.ScopeType, item.ScopeKey, "downlink", item.Downlink)
	}
	return out.buf
}

func unmarshalQueryStatsResponse(raw []byte) ([]counterSample, error) {
	r := protoReader{data: raw}
	samples := []counterSample{}
	for !r.done() {
		fieldNum, wireType, err := r.nextTag()
		if err != nil {
			return nil, err
		}
		if fieldNum != 1 || wireType != wireBytes {
			if err := r.skip(wireType); err != nil {
				return nil, err
			}
			continue
		}
		msg, err := r.bytes()
		if err != nil {
			return nil, err
		}
		sample, err := unmarshalCounterSample(msg)
		if err != nil {
			return nil, err
		}
		samples = append(samples, sample)
	}
	return samples, nil
}

func unmarshalCounterSample(raw []byte) (counterSample, error) {
	r := protoReader{data: raw}
	var sample counterSample
	for !r.done() {
		fieldNum, wireType, err := r.nextTag()
		if err != nil {
			return sample, err
		}
		switch {
		case fieldNum == 1 && wireType == wireBytes:
			b, err := r.bytes()
			if err != nil {
				return sample, err
			}
			sample.name = string(b)
		case fieldNum == 2 && wireType == wireVarint:
			v, err := r.varint()
			if err != nil {
				return sample, err
			}
			sample.value = int64(v)
		default:
			if err := r.skip(wireType); err != nil {
				return sample, err
			}
		}
	}
	return sample, nil
}

func marshalOnlineIPListResponse(statName string, seen map[string]int64) []byte {
	var out protoWriter
	if statName != "" {
		out.stringField(1, statName)
	}
	for ip, ts := range seen {
		var entry protoWriter
		entry.stringField(1, ip)
		entry.varintField(2, uint64(ts))
		out.bytesField(2, entry.buf)
	}
	return out.buf
}

func unmarshalOnlineIPListResponse(raw []byte, maxEntries int) ([]string, error) {
	r := protoReader{data: raw}
	var addrs []string
	for !r.done() {
		fieldNum, wireType, err := r.nextTag()
		if err != nil {
			return nil, err
		}
		if fieldNum != 2 || wireType != wireBytes {
			if err := r.skip(wireType); err != nil {
				return nil, err
			}
			continue
		}
		entry, err := r.bytes()
		if err != nil {
			return nil, err
		}
		ip, err := unmarshalMapStringKey(entry)
		if err != nil {
			return nil, err
		}
		if ip != "" && (maxEntries <= 0 || len(addrs) < maxEntries) {
			addrs = append(addrs, ip)
		}
	}
	return addrs, nil
}

func unmarshalMapStringKey(raw []byte) (string, error) {
	r := protoReader{data: raw}
	var key string
	for !r.done() {
		fieldNum, wireType, err := r.nextTag()
		if err != nil {
			return "", err
		}
		if fieldNum == 1 && wireType == wireBytes {
			b, err := r.bytes()
			if err != nil {
				return "", err
			}
			key = string(b)
			continue
		}
		if err := r.skip(wireType); err != nil {
			return "", err
		}
	}
	return key, nil
}

func marshalOnlineUsersResponse(users []string) []byte {
	var out protoWriter
	for _, u := range users {
		out.stringField(1, u)
	}
	return out.buf
}

func unmarshalOnlineUsersResponse(raw []byte, maxEntries int) ([]string, error) {
	r := protoReader{data: raw}
	var users []string
	for !r.done() {
		fieldNum, wireType, err := r.nextTag()
		if err != nil {
			return nil, err
		}
		if fieldNum != 1 || wireType != wireBytes {
			if err := r.skip(wireType); err != nil {
				return nil, err
			}
			continue
		}
		b, err := r.bytes()
		if err != nil {
			return nil, err
		}
		if len(b) > 0 && (maxEntries <= 0 || len(users) < maxEntries) {
			users = append(users, string(b))
		}
	}
	return users, nil
}
