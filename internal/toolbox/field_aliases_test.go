package toolbox

import (
	"encoding/json"
	"testing"
)

// The alias registry is the boundary's only record of decoder fields
// the schema does not declare, so it must match reality in both
// directions: every registered alias is absent from the tool's
// schema, its canonical target is declared there, and the decoder
// genuinely accepts the alias in the target's place.
func TestFieldAliasesMatchDecoders(t *testing.T) {
	if len(fieldAliases) == 0 {
		t.Fatal("fieldAliases is empty; the guard has no subject")
	}
	for tool, aliases := range fieldAliases {
		schema, ok := schemas[tool].(map[string]any)
		if !ok {
			t.Fatalf("%s: no schema in the registry", tool)
		}
		props, _ := schema["properties"].(map[string]any)
		for alias, canonical := range aliases {
			if _, declared := props[alias]; declared {
				t.Errorf("%s: alias %q is declared in the schema; it is not an alias", tool, alias)
			}
			if _, declared := props[canonical]; !declared {
				t.Errorf("%s: alias %q targets %q, which the schema does not declare", tool, alias, canonical)
			}
		}
	}

	// edge_tts: an estimate naming only the legacy "output" field
	// reports that value as its output — the decoder accepted the
	// alias in output_path's place, with no provider call.
	res, _, err := execute("edge_tts", "estimate", []byte(`{"text":"probe","output":"alias-probe.mp3"}`))
	if err != nil {
		t.Fatalf("edge_tts estimate with legacy output field: %v", err)
	}
	m, _ := res.(map[string]any)
	if m["output"] != "alias-probe.mp3" {
		encoded, _ := json.Marshal(res)
		t.Fatalf("edge_tts estimate did not honor the output alias: %s", encoded)
	}
}
