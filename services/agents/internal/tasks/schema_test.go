package tasks

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A strict model, such as Claude, keeps to the schema exactly. A required field
// that is not a property, or a property the input cannot hold, makes the tool
// impossible to call.
func TestEveryToolSchemaCanBeFollowed(t *testing.T) {
	held := map[string]bool{}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[input]()) {
		held[strings.Split(f.Tag.Get("json"), ",")[0]] = true
	}
	for name, tl := range tools {
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal([]byte(tl.schema), &schema); err != nil {
			t.Errorf("%s: the schema is not JSON: %v", name, err)
			continue
		}
		for _, field := range schema.Required {
			if _, ok := schema.Properties[field]; !ok {
				t.Errorf("%s requires %q, which is not one of its properties", name, field)
			}
		}
		for field := range schema.Properties {
			if !held[field] {
				t.Errorf("%s offers %q, which the input cannot hold", name, field)
			}
		}
	}
}
