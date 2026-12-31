// Command standin plays Indian Kanoon, an official site and a court's site and Microsoft, for
// `make dev` and the cluster test. Everything it answers is invented.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"legalai.local/legalai/services/outbound/fake"
)

func main() {
	at := os.Getenv("STANDIN_ADDR")
	if at == "" {
		at = "127.0.0.1:5559"
	}
	s := &http.Server{Addr: at, Handler: &fake.Server{}, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(s.ListenAndServe())
}
