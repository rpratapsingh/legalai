// Package child opens an untrusted file in a process of its own, so that a hostile
// one can harm only that process. The child is this same program, started with one
// argument. It gets the file through its input, and no keys or settings.
package child

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"

	"legalai.local/legalai/libs/go/files"
)

var turn = make(chan struct{}, 1)

// Turn waits until no other file is being opened. One at a time, because a large
// file needs a lot of memory. Call what it returns when the work is done.
func Turn(ctx context.Context) (done func(), err error) {
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Limit keeps a hostile file from using up the computer. The child calls it first.
func Limit() {
	for what, most := range map[int]uint64{syscall.RLIMIT_CPU: 45, syscall.RLIMIT_AS: 3 << 30, syscall.RLIMIT_CORE: 0} {
		_ = syscall.Setrlimit(what, &syscall.Rlimit{Cur: most, Max: most})
	}
}

// Crashed is how Run reports a child that did not end by itself, or that wrote too
// much. A child may use any other number; Go itself uses 2 for a crash.
const Crashed = -1

// Run starts the child and returns what it wrote and how it ended. What the child
// says about its errors is dropped, because it could quote the file. An error means
// that nothing was learned about the file, such as a child that could not start.
func Run(ctx context.Context, arg string, in io.Reader, most int) ([]byte, int, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, Crashed, err
	}
	return run(ctx, self, arg, in, most)
}

func run(ctx context.Context, program, arg string, in io.Reader, most int) ([]byte, int, error) {
	c := exec.CommandContext(ctx, program, arg)
	c.Env = []string{}
	c.Stdin = in
	out := &capped{left: most}
	c.Stdout = out
	err := c.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, Crashed, ctx.Err()
	case err == nil:
		return out.Bytes(), 0, nil
	case errors.As(err, &exit):
		return nil, exit.ExitCode(), nil
	case errors.Is(err, files.ErrTooLarge):
		return nil, Crashed, nil // the file unpacked into too much: that is the file's doing
	}
	// It never ran, for a reason of this machine's such as no memory to start it.
	// That says nothing about the file, so the caller must try again.
	return nil, Crashed, err
}

// capped stops a small file from unpacking into an endless one. The buffer is a
// field, not embedded: embedded, its ReadFrom would let io.Copy go around Write
// and so around the cap.
type capped struct {
	buf  bytes.Buffer
	left int
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.left {
		return 0, files.ErrTooLarge
	}
	c.left -= len(p)
	return c.buf.Write(p)
}

func (c *capped) Bytes() []byte { return c.buf.Bytes() }
