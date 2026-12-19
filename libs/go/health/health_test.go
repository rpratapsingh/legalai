package health

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestStoppingCopyGetsNoNewWork(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	h := handler(ctx)
	get := func(path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code
	}
	if get("/livez") != 200 || get("/readyz") != 200 {
		t.Error("a started copy is not ready")
	}
	stop()
	if get("/readyz") != 503 || get("/livez") != 200 {
		t.Error("a stopping copy must be alive and not ready")
	}
}
