package routes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAModelHasFourPricesOrNone(t *testing.T) {
	raw, err := os.ReadFile("../../../../config/models.fake.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for prices, ok := range map[string]bool{
		"": true,
		", input_price: 4, cached_price: 0.4, cache_write_price: 5, output_price: 20": true,
		", input_price: 4, output_price: 20":                                          false,
		", output_price: 20":                                                          false,
		", input_price: -4, cached_price: 1, cache_write_price: 5, output_price: 20":  false,
		", dimensions: 8, input_price: 1":                                             true,
	} {
		file := filepath.Join(t.TempDir(), "models.yaml")
		if err := os.WriteFile(file, append(raw, []byte("\n  priced_job: { model: m, max_output_tokens: 10"+prices+" }\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(file); (err == nil) != ok {
			t.Errorf("%q: %v", prices, err)
		}
	}
}
