package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const infra = "../../../infra/"

// A renamed number would leave an alert that never fires, and nobody would know.
func TestAlertsAndDashboardsUseNumbersThatExist(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	known := map[string]bool{}
	name := regexp.MustCompile(`legalai_[a-z_]+`)
	for _, n := range regexp.MustCompile(`Name: "(legalai_[a-z_]+)"`).FindAllStringSubmatch(read("telemetry.go"), -1) {
		known[n[1]] = true
	}
	for _, n := range name.FindAllString(read("../../../services/docproc/docproc/worker.py"), -1) {
		known[n] = true
	}
	if len(known) < 12 {
		t.Fatalf("only %d numbers are known", len(known))
	}
	boards, _ := filepath.Glob(infra + "dashboards/*.json")
	if len(boards) != 4 {
		t.Errorf("%d dashboards", len(boards))
	}
	used := map[string]bool{}
	for _, path := range append(boards, infra+"monitoring/alerts.yaml") {
		text := read(path)
		if strings.HasSuffix(path, ".json") && !json.Valid([]byte(text)) {
			t.Errorf("%s is not valid", path)
		}
		for _, n := range name.FindAllString(text, -1) {
			for _, end := range []string{"_bucket", "_count", "_sum"} {
				if base := strings.TrimSuffix(n, end); known[base] {
					n = base
				}
			}
			if used[n] = true; !known[n] {
				t.Errorf("%s uses %s, which no service has", filepath.Base(path), n)
			}
		}
	}
	for n := range known {
		if !used[n] {
			t.Errorf("%s is measured, and no dashboard or alert shows it", n)
		}
	}
	for _, m := range regexp.MustCompile(`runbook: ([a-z-]+\.md)`).FindAllStringSubmatch(read(infra+"monitoring/alerts.yaml"), -1) {
		read(infra + "runbooks/" + m[1])
	}
}
