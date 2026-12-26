package connectivity

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

const (
	probeEnd byte = iota
	probeData
	probeReady
	probeConfirmed
	probeFinished
)

func expectProbeByte(conn net.Conn, want byte) error {
	var b [1]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil || b[0] != want {
		return errProbe
	}
	return nil
}

// One byte distinguishes another fixed block from end-of-direction. The
// last block is shortened only by the authorized byte limit. Control bytes
// never contribute to the reported speed.
func (cfg ProbeConfig) measure(ctx context.Context, conn net.Conn, send bool) (*ProbeSample, error) {
	if err := conn.SetDeadline(time.Now().Add(probeSetup)); err != nil {
		return nil, err
	}
	var confirmation [16]byte
	buf := make([]byte, 1+(32<<10))
	if send {
		buf[0] = probeData
		rand.Read(buf[1:])
		if err := expectProbeByte(conn, probeReady); err != nil {
			return nil, err
		}
		until := time.Now().Add(cfg.Duration)
		// An in-flight TLS record must finish before the peer can read the
		// terminator. No new payload is queued after the measurement window.
		if err := conn.SetDeadline(until.Add(probeGrace)); err != nil {
			return nil, err
		}
		var written int64
		for written < cfg.MaxBytes && time.Now().Before(until) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := min(cfg.MaxBytes-written, int64(len(buf)-1))
			if _, err := conn.Write(buf[:n+1]); err != nil {
				return nil, err
			}
			written += n
		}
		if _, err := conn.Write([]byte{probeEnd}); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(conn, confirmation[:]); err != nil {
			return nil, err
		}
		count := int64(binary.BigEndian.Uint64(confirmation[:8]))
		elapsed := time.Duration(binary.BigEndian.Uint64(confirmation[8:]))
		if count <= 0 || count > written || elapsed <= 0 || elapsed > cfg.Duration || (count < written && elapsed != cfg.Duration) {
			return nil, errProbe
		}
		if _, err := conn.Write([]byte{probeConfirmed}); err != nil {
			return nil, err
		}
	} else {
		start := time.Now()
		sinceStart := probeStopwatch()
		if _, err := conn.Write([]byte{probeReady}); err != nil {
			return nil, err
		}
		count, elapsed, err := cfg.receive(ctx, conn, buf, start, sinceStart)
		if err != nil || count <= 0 || elapsed <= 0 {
			return nil, errProbe
		}
		binary.BigEndian.PutUint64(confirmation[:8], uint64(count))
		binary.BigEndian.PutUint64(confirmation[8:], uint64(elapsed))
		if _, err := conn.Write(confirmation[:]); err != nil {
			return nil, err
		}
		if err := expectProbeByte(conn, probeConfirmed); err != nil {
			return nil, err
		}
	}
	n := int64(binary.BigEndian.Uint64(confirmation[:8]))
	d := time.Duration(binary.BigEndian.Uint64(confirmation[8:]))
	return &ProbeSample{Bytes: n, ElapsedMs: float64(d) / float64(time.Millisecond), BytesPerSecond: float64(n) / d.Seconds()}, nil
}

func (cfg ProbeConfig) receive(ctx context.Context, conn net.Conn, buf []byte, start time.Time, sinceStart func() time.Duration) (int64, time.Duration, error) {
	end := start.Add(cfg.Duration)
	if err := conn.SetDeadline(end.Add(probeGrace)); err != nil {
		return 0, 0, err
	}
	if err := conn.SetReadDeadline(end); err != nil {
		return 0, 0, err
	}
	var count, received int64
	var elapsed time.Duration
	draining := false
	// A slow link may have records in flight at cutoff. Consume them only
	// through the end marker, within a short grace period and the same byte
	// limit. They do not enter the receiver's sample or the next direction.
	read := func(p []byte, data bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// A TLS reader can satisfy a read from decrypted bytes even after
		// the underlying socket deadline. Never count a new block then.
		if !draining && !time.Now().Before(end) {
			draining = true
			elapsed = cfg.Duration
			if err := conn.SetReadDeadline(end.Add(probeGrace)); err != nil {
				return err
			}
		}
		n, err := io.ReadFull(conn, p)
		if data && !draining {
			count += int64(n)
			elapsed = min(sinceStart(), cfg.Duration)
		}
		var timeout net.Error
		if !draining && errors.As(err, &timeout) && timeout.Timeout() && !time.Now().Before(end) {
			draining = true
			elapsed = cfg.Duration
			if err = conn.SetReadDeadline(end.Add(probeGrace)); err != nil {
				return err
			}
			_, err = io.ReadFull(conn, p[n:])
		}
		return err
	}
	for {
		if err := read(buf[:1], false); err != nil {
			return 0, 0, err
		}
		if buf[0] == probeEnd {
			if received < cfg.MaxBytes && !draining && time.Now().Before(end) {
				return 0, 0, errProbe
			}
			if err := conn.SetReadDeadline(end.Add(probeGrace)); err != nil {
				return 0, 0, err
			}
			return count, elapsed, nil
		}
		if buf[0] != probeData || received >= cfg.MaxBytes {
			return 0, 0, errProbe
		}
		size := min(cfg.MaxBytes-received, int64(len(buf)-1))
		if err := read(buf[1:size+1], true); err != nil {
			return 0, 0, err
		}
		received += size
	}
}
