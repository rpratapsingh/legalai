package scan

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

// ClamAV talks to ClamAV's own server, clamd, over TCP. The file travels inside
// the connection, so clamd needs no access to storage.
type ClamAV struct {
	addr  string
	max   int
	quick time.Duration // to connect, and to answer "are you there"
	whole time.Duration // for one file; longer than clamd's own MaxScanTime
}

func NewClamAV(addr string) *ClamAV {
	return &ClamAV{addr: addr, max: Max, quick: 5 * time.Second, whole: 4 * time.Minute}
}

// Errors say what went wrong with the scanner and nothing about the file.
var (
	errAway   = errors.New("the malware scanner cannot be reached")
	errSilent = errors.New("the malware scanner did not answer in time")
	errOdd    = errors.New("the malware scanner gave an answer we do not know")
)

func (c *ClamAV) Ready(ctx context.Context) error {
	answer, err := c.ask(ctx, c.quick, func(w net.Conn) error { _, err := w.Write([]byte("zPING\x00")); return err })
	if err == nil && answer != "PONG" {
		return errOdd
	}
	return err
}

func (c *ClamAV) Scan(ctx context.Context, f File) (Result, error) {
	if len(f.Data) > c.max {
		return Result{State: TooBig}, nil
	}
	answer, err := c.ask(ctx, c.whole, func(w net.Conn) error { return send(w, f.Data) })
	if err != nil {
		return Result{}, err
	}
	return understand(answer)
}

const allClear = "stream: OK"

// understand accepts only the exact words for a clean file.
func understand(answer string) (Result, error) {
	if answer == allClear {
		return Result{State: Clean}, nil
	}
	if strings.HasPrefix(answer, "INSTREAM size limit exceeded") {
		return Result{State: TooBig}, nil
	}
	name, found := strings.CutSuffix(answer, " FOUND")
	if !found {
		return Result{}, errOdd
	}
	name = strings.TrimPrefix(name, "stream: ")
	// clamd reports a limit it ran into as if it were malware.
	if strings.HasPrefix(name, "Heuristics.Limits.Exceeded") {
		return Result{State: TooBig, Name: name}, nil
	}
	return Result{State: Infected, Name: name}, nil
}

// ask sends one request and returns the answer.
func (c *ClamAV) ask(ctx context.Context, limit time.Duration, request func(net.Conn) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: c.quick}).DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return "", errAway
	}
	defer conn.Close()
	// Closing is what ends a read or a write that hangs.
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	// Listening starts before sending does: clamd may refuse a file halfway and
	// hang up, and its reason would be lost.
	type reply struct {
		text string
		err  error
	}
	heard := make(chan reply, 1)
	go func() {
		// The limit stops a broken scanner from sending an endless answer.
		text, err := bufio.NewReader(io.LimitReader(conn, 4096)).ReadString(0)
		heard <- reply{strings.TrimSuffix(text, "\x00"), err}
	}()
	sent := request(conn)
	r := <-heard
	switch {
	case r.err == nil && sent != nil && r.text == allClear:
		return "", errOdd // it cannot vouch for a file it did not receive in full
	case r.err == nil:
		return r.text, nil
	case ctx.Err() != nil:
		return "", errSilent
	}
	return "", errAway
}

// send writes the file as clamd wants it: pieces that each start with their
// length, and a length of zero at the end.
func send(conn net.Conn, data []byte) error {
	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return err
	}
	const piece = 1 << 20
	for len(data) > 0 {
		n := min(len(data), piece)
		parts := net.Buffers{binary.BigEndian.AppendUint32(nil, uint32(n)), data[:n]}
		if _, err := parts.WriteTo(conn); err != nil {
			return err
		}
		data = data[n:]
	}
	_, err := conn.Write(make([]byte, 4))
	return err
}
