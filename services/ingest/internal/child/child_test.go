package child

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// A child that cannot start says nothing about the file, so it must come back
// as an error, which the caller tries again, and never as a verdict.
func TestAChildThatCannotStartIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-program")
	if _, _, err := run(context.Background(), missing, "x", strings.NewReader(""), 10); err == nil {
		t.Fatal("a program that is not there gave no error")
	}
}

func TestAChildThatWritesTooMuchCrashed(t *testing.T) {
	_, code, err := run(context.Background(), "/bin/echo", strings.Repeat("x", 100), strings.NewReader(""), 10)
	if err != nil || code != Crashed {
		t.Fatalf("got code %d, err %v; want Crashed and no error", code, err)
	}
}
