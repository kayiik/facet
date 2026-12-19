package toolbox

import (
	"path/filepath"
	"strings"
	"testing"
)

// #127: the installed route for the authored contact measurement.
// The CLI and MCP surfaces share this executor. The hero fixture's
// kick take supplies real joints; the measurement must run and
// report its signed quantities, and an unmeasurable query (a joint
// the bake does not have) must be refused, never passed over.

func contactRequest(input string, footJoint string) []byte {
	return []byte(`{"input_path":` + contactQuote(input) +
		`,"take":"kick","fps":30,"support_joint":"foot_L","support_start_frame":0,"support_end_frame":10,` +
		`"foot_joint":` + contactQuote(footJoint) + `,"ball_joint":"toe_R","foot_radius":0,"ball_radius":0,` +
		`"impact_frame":10,"tolerance":0.005}`)
}

func contactQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}

func TestScene3DContactRunsOnFixture(t *testing.T) {
	input := filepath.Join("..", "..", "fixtures", "human-motion", "hero.gltf")
	res, _, err := doScene3DContactContext(t.Context(), "run", contactRequest(input, "foot_R"))
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["take"] != "kick" || m["support_samples"] != 11 {
		t.Fatalf("result = %v", m)
	}
	if _, ok := m["surface_gap_m"].(float64); !ok {
		t.Fatalf("surface_gap_m missing or not a number: %v", m)
	}
	if _, ok := m["clean"].(bool); !ok {
		t.Fatalf("clean missing: %v", m)
	}
}

func TestScene3DContactRefusesMissingJoint(t *testing.T) {
	input := filepath.Join("..", "..", "fixtures", "human-motion", "hero.gltf")
	_, _, err := doScene3DContactContext(t.Context(), "run", contactRequest(input, "toe_L_missing"))
	if err == nil || !strings.Contains(err.Error(), "toe_L_missing") {
		t.Fatalf("want named missing-joint refusal, got %v", err)
	}
}
