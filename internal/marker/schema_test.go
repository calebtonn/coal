package marker

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/calebtonn/coal/spec"
	"github.com/google/uuid"
)

func TestMarkerSchemaMatchesWriter(t *testing.T) {
	var sch struct {
		ID         string                    `json:"$id"`
		Required   []string                  `json:"required"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(spec.CoalMarkerSchema, &sch); err != nil {
		t.Fatal(err)
	}
	if sch.ID != SchemaURL {
		t.Fatalf("schema $id %q != SchemaURL %q", sch.ID, SchemaURL)
	}

	root := t.TempDir()
	first := uuid.Must(uuid.NewV7()).String()
	second := uuid.Must(uuid.NewV7()).String()
	if err := Write(root, first); err != nil {
		t.Fatal(err)
	}
	check := func(label string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, FileName))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		for k := range doc {
			if _, ok := sch.Properties[k]; !ok {
				t.Errorf("%s: marker property %q is not declared in the schema", label, k)
			}
		}
		for _, k := range sch.Required {
			if _, ok := doc[k]; !ok {
				t.Errorf("%s: required property %q missing from marker", label, k)
			}
		}
		if !bytes.Contains(b, []byte(SchemaURL)) {
			t.Errorf("%s: marker does not carry SchemaURL", label)
		}
	}
	check("write")
	if err := Activate(root, second); err != nil {
		t.Fatal(err)
	}
	check("activate")
}
