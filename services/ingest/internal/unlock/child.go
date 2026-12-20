package unlock

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"syscall"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// ChildArg starts this program as the child that opens one file.
const ChildArg = "unlock-one"

// How the child ends. Go itself uses 2 for a crash.
const (
	opened        = 0
	broken        = 1
	wrongPassword = 3
	unreadable    = 4
)

// Limit keeps a hostile file from using up the computer.
func Limit() {
	for what, most := range map[int]uint64{syscall.RLIMIT_CPU: 45, syscall.RLIMIT_AS: 3 << 30, syscall.RLIMIT_CORE: 0} {
		_ = syscall.Setrlimit(what, &syscall.Rlimit{Cur: most, Max: most})
	}
}

// One reads the password's length, the password and the file, and writes the
// unlocked file. It prints nothing else, because an error could quote the file.
func One(in io.Reader, out io.Writer) int {
	var size uint32
	if err := binary.Read(in, binary.BigEndian, &size); err != nil || size > 4096 {
		return broken
	}
	password := make([]byte, size)
	if _, err := io.ReadFull(in, password); err != nil {
		return broken
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return broken
	}
	conf := model.NewStatelessConfiguration() // reads and writes no settings file
	conf.Offline = true
	// Either of a PDF's two passwords opens it.
	conf.UserPW, conf.OwnerPW = string(password), string(password)
	err = api.Decrypt(context.Background(), bytes.NewReader(data), out, conf)
	switch {
	case err == nil:
		return opened
	case errors.Is(err, pdfcpu.ErrWrongPassword):
		return wrongPassword
	}
	return unreadable
}
