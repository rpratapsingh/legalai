// Package scantest is a stand-in for ClamAV's server in tests. It speaks the
// same protocol, and it can be down, hang or run out of room.
package scantest

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
)

// Eicar is the harmless text that every scanner reports as malware. It is put
// together here, so that no scanner reports this repository.
func Eicar() []byte {
	return []byte(`X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-` + `STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`)
}

// Word is a small Word file. Extra parts are added by name.
func Word(extra map[string][]byte) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	add := func(name string, body []byte) {
		w, _ := z.Create(name)
		_, _ = w.Write(body)
	}
	add("word/document.xml", []byte("<w/>"))
	for name, body := range extra {
		add(name, body)
	}
	_ = z.Close()
	return b.Bytes()
}

type Server struct {
	Addr string
	t    testing.TB

	mu     sync.Mutex
	listen net.Listener
	open   map[net.Conn]bool
	hangs  bool
	limit  int
	says   string
	scans  int
}

// New starts a scanner that works.
func New(t testing.TB) *Server {
	s := &Server{t: t, Addr: "127.0.0.1:0", open: map[net.Conn]bool{}, limit: 1 << 30}
	s.Up()
	t.Cleanup(s.Down)
	return s
}

func (s *Server) set(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

func (s *Server) Hang(on bool)    { s.set(func() { s.hangs = on }) }
func (s *Server) Limit(bytes int) { s.set(func() { s.limit = bytes }) }

// Say makes it give this answer to every file.
func (s *Server) Say(answer string) { s.set(func() { s.says = answer }) }
func (s *Server) Scans() (n int)    { s.set(func() { n = s.scans }); return n }

// Down closes the port and every connection, as a crash does.
func (s *Server) Down() {
	s.set(func() {
		_ = s.listen.Close()
		for c := range s.open {
			_ = c.Close()
		}
	})
}

// Up starts it again at the same address.
func (s *Server) Up() {
	l, err := net.Listen("tcp", s.Addr)
	if err != nil {
		s.t.Fatal(err)
	}
	s.set(func() { s.listen, s.Addr = l, l.Addr().String() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.set(func() { s.open[c] = true })
			go s.serve(c)
		}
	}()
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close(); s.set(func() { delete(s.open, conn) }) }()
	var hangs bool
	var limit int
	var says string
	s.set(func() { hangs, limit, says = s.hangs, s.limit, s.says })
	r := bufio.NewReader(conn)
	command, err := r.ReadString(0)
	if err != nil {
		return
	}
	if hangs {
		_, _ = io.Copy(io.Discard, r) // it listens, and never answers
		return
	}
	if command == "zPING\x00" {
		_, _ = io.WriteString(conn, "PONG\x00")
		return
	}
	var file []byte
	for {
		var n uint32
		if binary.Read(r, binary.BigEndian, &n) != nil {
			return
		}
		if n == 0 {
			break
		}
		if len(file)+int(n) > limit {
			_, _ = io.WriteString(conn, "INSTREAM size limit exceeded. ERROR\x00")
			_, _ = io.Copy(io.Discard, r)
			return
		}
		piece := make([]byte, n)
		if _, err := io.ReadFull(r, piece); err != nil {
			return
		}
		file = append(file, piece...)
	}
	s.set(func() { s.scans++ })
	if says == "" {
		says = "stream: OK"
		if infected(file) {
			says = "stream: Eicar-Test-Signature FOUND"
		}
	}
	_, _ = io.WriteString(conn, says+"\x00")
}

func infected(file []byte) bool {
	if bytes.Contains(file, Eicar()) {
		return true
	}
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return false
	}
	for _, f := range z.File {
		if r, err := f.Open(); err == nil {
			inside, _ := io.ReadAll(r)
			_ = r.Close()
			if bytes.Contains(inside, Eicar()) {
				return true
			}
		}
	}
	return false
}
