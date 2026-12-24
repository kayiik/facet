package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

// The registry must cover every input/output field an affected decoder accepts
// but its schema does not declare. Case variants are the decoder's own doing;
// the registry names the base spelling the boundary canonicalizes to.
func TestAffectedDecoderInputOutputAliasesAreRegistered(t *testing.T) {
	cases := []struct {
		tool    string
		request any
	}{
		{"edge_tts", edgeTTSRequest{}},
		{"audio_probe", probeRequest{}},
		{"scene_detect", sceneDetectRequest{}},
		{"silence_cutter", silenceCutterRequest{}},
		{"visual_qa", visualQARequest{}},
		{"output_review", reviewRequest{}},
		{"subtitle_gen", subtitleGenRequest{}},
	}
	for _, c := range cases {
		schema, _ := schemas[c.tool].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		aliases := FieldAliases(c.tool)
		typ := reflect.TypeOf(c.request)
		for i := 0; i < typ.NumField(); i++ {
			tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			if tag == "" || tag == "-" || !isInputOutputField(tag) {
				continue
			}
			if _, declared := props[tag]; declared {
				continue
			}
			if aliases[tag] == "" {
				t.Errorf("%s: decoder accepts %q but neither the schema nor FieldAliases declares it", c.tool, tag)
			}
		}
	}
}

func isInputOutputField(name string) bool {
	return name == "input" || name == "output" ||
		strings.HasSuffix(name, "_path") || strings.HasSuffix(name, "_file") || strings.HasSuffix(name, "_dir")
}

// Every registered input alias is genuinely accepted by its decoder in the
// canonical field's place. Estimates validate the input path and stop before
// any media decoding.
func TestInputAliasesAreAcceptedByDecoders(t *testing.T) {
	input := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(input, []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"audio_probe", "scene_detect", "silence_cutter"} {
		request, _ := json.Marshal(map[string]any{"input": input})
		if _, _, err := execute(tool, "estimate", request); err != nil {
			t.Errorf("%s estimate with legacy input: %v", tool, err)
		}
	}
	request, _ := json.Marshal(map[string]any{"operation": "probe", "input": input})
	if _, _, err := execute("visual_qa", "estimate", request); err != nil {
		t.Errorf("visual_qa estimate with legacy input: %v", err)
	}
}
