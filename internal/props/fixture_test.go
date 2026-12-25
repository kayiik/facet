package props

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The committed fixture must match the box used by the mesh tests.
func TestKnownBoxFixture(t *testing.T) {
	data, err := os.ReadFile("../../fixtures/static-props/known-box.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Mesh
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m, KnownBox()) {
		t.Fatal("fixture differs from KnownBox()")
	}
}
