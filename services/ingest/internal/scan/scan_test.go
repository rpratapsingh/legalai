package scan

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"legalai.local/legalai/services/ingest/internal/scan/scantest"
)

func quick(addr string) *ClamAV {
	c := NewClamAV(addr)
	c.quick, c.whole = 200*time.Millisecond, 500*time.Millisecond
	return c
}

func TestWhatTheScannerFinds(t *testing.T) {
	s := scantest.New(t)
	for name, c := range map[string]struct {
		data []byte
		want State
	}{
		"clean":                   {[]byte("%PDF-1.7 an invented agreement"), Clean},
		"clean, in several parts": {bytes.Repeat([]byte("invented "), 400_000), Clean},
		"empty":                   {nil, Clean},
		"malware":                 {scantest.Eicar(), Infected},
		"malware in a Word file":  {scantest.Word(map[string][]byte{"word/embeddings/oleObject1.bin": scantest.Eicar()}), Infected},
	} {
		got, err := NewClamAV(s.Addr).Scan(context.Background(), File{Data: c.data})
		if err != nil || got.State != c.want {
			t.Errorf("%s: got %v, error %v, want state %d", name, got, err, c.want)
		}
	}
}

// Anything but the exact words for "clean" must never count as clean.
func TestOddAnswersAreNeverClean(t *testing.T) {
	s := scantest.New(t)
	for answer, want := range map[string]State{
		"stream: OK":                          Clean,
		"stream: OK ":                         Unknown,
		"stream: ok":                          Unknown,
		"OK":                                  Unknown,
		"PONG":                                Unknown,
		"UNKNOWN COMMAND":                     Unknown,
		"stream: Can't allocate memory ERROR": Unknown,
		"stream: Invented.Malware FOUND":      Infected,
		"stream: Heuristics.Limits.Exceeded.MaxFileSize FOUND": TooBig,
		strings.Repeat("stream: OK", 1000):                     Unknown,
	} {
		s.Say(answer)
		got, err := NewClamAV(s.Addr).Scan(context.Background(), File{Data: []byte("x")})
		if got.State != want || (err != nil) != (want == Unknown) {
			t.Errorf("%.40q: got %v, error %v, want state %d", answer, got, err, want)
		}
	}
}

func TestAFileOverTheLimit(t *testing.T) {
	s := scantest.New(t)
	ours := NewClamAV(s.Addr)
	ours.max = 10
	if got, err := ours.Scan(context.Background(), File{Data: make([]byte, 11)}); err != nil || got.State != TooBig || s.Scans() != 0 {
		t.Errorf("over our limit: %v, error %v, %d scans", got, err, s.Scans())
	}
	s.Limit(1000)
	if got, err := NewClamAV(s.Addr).Scan(context.Background(), File{Data: make([]byte, 8<<20)}); err != nil || got.State != TooBig {
		t.Errorf("over the scanner's limit: %v, error %v", got, err)
	}
}

func TestDownHangingAndBack(t *testing.T) {
	s := scantest.New(t)
	c := quick(s.Addr)
	ask := func() (State, error, error) {
		got, err := c.Scan(context.Background(), File{Data: make([]byte, 8<<20)})
		return got.State, err, c.Ready(context.Background())
	}
	s.Down()
	if got, scan, ready := ask(); got != Unknown || !errors.Is(scan, errAway) || !errors.Is(ready, errAway) {
		t.Errorf("down: %v, %v, %v", got, scan, ready)
	}
	s.Up()
	s.Hang(true)
	if got, scan, ready := ask(); got != Unknown || !errors.Is(scan, errSilent) || !errors.Is(ready, errSilent) {
		t.Errorf("hanging: %v, %v, %v", got, scan, ready)
	}
	s.Hang(false)
	c.whole = 10 * time.Second
	if got, scan, ready := ask(); got != Clean || scan != nil || ready != nil {
		t.Errorf("back: %v, %v, %v", got, scan, ready)
	}
}

// A program that says "clean" and hangs up before it has the file is no scanner.
func TestAnEarlyAnswerIsNotTrusted(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("stream: OK\x00"))
			_ = c.Close()
		}
	}()
	if got, err := quick(l.Addr().String()).Scan(context.Background(), File{Data: make([]byte, 64<<20)}); err == nil || got.State != Unknown {
		t.Errorf("got %v, error %v", got, err)
	}
}

func TestTheSettings(t *testing.T) {
	for _, c := range []struct {
		scanning, addr string
		ok, off        bool
	}{{"on", "a:1", true, false}, {"", "a:1", true, false}, {"on", "", false, false}, {"", "", false, false}, {"off", "", true, true}, {"Off", "a:1", false, false}, {"false", "a:1", false, false}} {
		s, err := Choose(c.scanning, c.addr)
		if _, off := s.(Off); (err == nil) != c.ok || off != c.off {
			t.Errorf("%+v: got %T, error %v", c, s, err)
		}
	}
}

// With a real ClamAV: start it as infra/local/compose.yaml says, then run this
// with TEST_SCANNER_ADDR=127.0.0.1:3310.
func TestRealScanner(t *testing.T) {
	addr := os.Getenv("TEST_SCANNER_ADDR")
	if addr == "" {
		t.Skip("TEST_SCANNER_ADDR is not set")
	}
	c := NewClamAV(addr)
	if err := c.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	noise := func(size int) []byte {
		b := make([]byte, size)
		_, _ = rand.NewChaCha8([32]byte{}).Read(b)
		return append([]byte("%PDF-1.7\n"), b[9:]...)
	}
	over := *c
	over.max = Max + 2
	for name, x := range map[string]struct {
		by   *ClamAV
		data []byte
		want State
	}{
		"clean":                  {c, scantest.Word(nil), Clean},
		"malware":                {c, scantest.Eicar(), Infected},
		"malware in a Word file": {c, scantest.Word(map[string][]byte{"word/embeddings/oleObject1.bin": scantest.Eicar()}), Infected},
		"the largest upload":     {c, noise(200 << 20), Clean},
		"the largest we scan":    {c, noise(Max), Clean},
		"over the limit":         {&over, noise(Max + 1), TooBig},
	} {
		began := time.Now()
		got, err := x.by.Scan(context.Background(), File{Data: x.data})
		t.Logf("%s: %v in %s", name, got, time.Since(began).Round(time.Millisecond))
		if err != nil || got.State != x.want {
			t.Errorf("%s: got %v, error %v, want state %d", name, got, err, x.want)
		}
	}
}
