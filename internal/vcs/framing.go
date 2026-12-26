package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
)

const (
	maxControlBytes = 32 << 20
	maxPacket       = 65520
	flushPacket     = 0
	delimiterPacket = 1
	responseEnd     = 2
	dataPacket      = 4
)

var errProtocol = errors.New("invalid Git protocol message")
var errRemoteFailure = errors.New("remote Git service rejected the request")

func packet(data string) string { return fmt.Sprintf("%04x%s", len(data)+4, data) }

func readControl(src io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(src, maxControlBytes+1))
	if len(data) > maxControlBytes {
		return nil, errors.New("Git control message too large")
	}
	return data, err
}

func packetSize(header []byte) (int, error) {
	n, err := strconv.ParseUint(string(header), 16, 16)
	if err != nil || n == 3 || n > maxPacket {
		return 0, errProtocol
	}
	return int(n), nil
}

// v2 distinguishes a delimiter and a stateless response-end from a flush.
// An empty data packet (0004) must never count as a flush.
func frame(src io.Reader) (int, []byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(src, header[:]); err != nil {
		return 0, nil, err
	}
	size, err := packetSize(header[:])
	if err != nil {
		return 0, nil, err
	}
	if size < dataPacket {
		return size, nil, nil
	}
	data := make([]byte, size-4)
	_, err = io.ReadFull(src, data)
	if err == nil && bytes.HasPrefix(data, []byte("ERR ")) {
		return 0, nil, errRemoteFailure
	}
	return dataPacket, data, err
}

func nextPacket(src io.Reader) ([]byte, error) {
	kind, data, err := frame(src)
	if kind == delimiterPacket || kind == responseEnd {
		return nil, errProtocol
	}
	return data, err
}

// Bounded control data, even on a persistent connection where a second
// request can follow the flush. Do not read ahead into the next response.
func readLines(src io.Reader, visit func(string) error) error {
	lim := &io.LimitedReader{R: src, N: maxControlBytes}
	for {
		p, err := nextPacket(lim)
		if err != nil || p == nil {
			return err
		}
		p = bytes.TrimSuffix(p, []byte("\n"))
		if len(p) == 0 || bytes.ContainsAny(p, "\r\n") {
			return errProtocol
		}
		if err = visit(string(p)); err != nil {
			return err
		}
	}
}

// Consume progress without writing untrusted terminal escapes. A remote
// fatal or a missing final flush is a transfer failure even after the SHA-1.
type bandReader struct {
	src     io.Reader
	pending []byte
	done    bool
}

func (b *bandReader) Read(dst []byte) (int, error) {
	if b.done {
		return 0, io.EOF
	}
	for len(b.pending) == 0 {
		row, err := nextPacket(b.src)
		if err == io.EOF {
			return 0, io.ErrUnexpectedEOF
		}
		if err != nil {
			return 0, err
		}
		if row == nil {
			b.done = true
			return 0, io.EOF
		}
		if len(row) == 0 {
			return 0, errProtocol
		}
		switch row[0] {
		case 1:
			b.pending = row[1:]
		case 2:
			continue
		case 3:
			return 0, errRemoteFailure
		default:
			return 0, errProtocol
		}
	}
	n := copy(dst, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

type bandWriter struct{ dst io.Writer }

func (w bandWriter) Write(p []byte) (int, error) {
	var sent int
	for len(p) > 0 {
		n := min(len(p), maxPacket-5)
		if _, err := fmt.Fprintf(w.dst, "%04x\x01", n+5); err != nil {
			return sent, err
		}
		k, err := w.dst.Write(p[:n])
		sent += k
		if err != nil {
			return sent, err
		}
		if k != n {
			return sent, io.ErrShortWrite
		}
		p = p[n:]
	}
	return sent, nil
}

func responseTail(src io.Reader, v2 bool) error {
	rest, err := io.ReadAll(io.LimitReader(src, 5))
	if err != nil {
		return err
	}
	if len(rest) != 0 && !(v2 && string(rest) == "0002") {
		return errProtocol
	}
	return nil
}
