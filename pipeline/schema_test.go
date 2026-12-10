package pipeline

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestSchemaMatchesStructs keeps schema/golaunch.schema.json in step with the Go types: every YAML field
// must be in the schema and the schema must not list fields the parser would reject.
func TestSchemaMatchesStructs(t *testing.T) {
	data, err := os.ReadFile("../schema/golaunch.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties  map[string]any `json:"properties"`
		Definitions map[string]struct {
			Properties map[string]any `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	check := func(name string, typ reflect.Type, props map[string]any) {
		var fields []string
		for f := range typ.Fields() {
			tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			fields = append(fields, tag)
		}
		var inSchema []string
		for k := range props {
			inSchema = append(inSchema, k)
		}
		slices.Sort(fields)
		slices.Sort(inSchema)
		if !slices.Equal(fields, inSchema) {
			t.Errorf("%s: Go fields %v, schema properties %v", name, fields, inSchema)
		}
	}
	check("config", reflect.TypeFor[Config](), schema.Properties)
	check("step", reflect.TypeFor[Step](), schema.Definitions["step"].Properties)
	check("service", reflect.TypeFor[Service](), schema.Definitions["service"].Properties)
	check("when", reflect.TypeFor[When](), schema.Definitions["when"].Properties)
}
