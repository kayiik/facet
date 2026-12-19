package props

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The committed known-box fixture is exactly KnownBox(), so the acceptance
// numbers in docs/testing/m3-static-props.md describe the file on disk.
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
