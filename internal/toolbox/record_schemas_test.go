package toolbox

import (
	"encoding/json"
	"strings"
	"testing"
)

// The record inputs an agent passes inline must describe their inner shape
// in the schema itself (tools/list and describe carry the same schema), so
// a first call can be built without learning from failed calls.
func TestRecordSchemasCarryInnerShape(t *testing.T) {
	for tool, fields := range map[string][]string{
		"script_check": {"sections", "total_duration_seconds", "beat", "start_seconds", "end_seconds", "lines", "beats", "share", "examples"},
		"plan_check":   {"scenes", "start_seconds", "end_seconds", "required_assets", "script_section_id", "examples"},
		"edge_tts":     {"pause_after_seconds", "examples"},
		"piper_tts":    {"pause_after_seconds", "examples"},
	} {
		data, err := json.Marshal(Parameters(tool))
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range fields {
			if !strings.Contains(string(data), `"`+field+`"`) {
				t.Errorf("%s request schema does not mention %q:\n%s", tool, field, data)
			}
		}
	}
}

// The example in each record schema is a request the tool accepts as-is:
// an agent copying it must not fail.
func TestRecordSchemaExamplesRun(t *testing.T) {
	example := func(tool, property string) json.RawMessage {
		t.Helper()
		properties, _ := Parameters(tool)["properties"].(map[string]any)
		schema, _ := properties[property].(map[string]any)
		examples, _ := schema["examples"].([]any)
		if len(examples) == 0 {
			t.Fatalf("%s.%s schema carries no example", tool, property)
		}
		data, err := json.Marshal(examples[0])
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	script := example("script_check", "script")
	structure := example("script_check", "structure")
	request, _ := json.Marshal(map[string]json.RawMessage{"script": script, "structure": structure})
	result, _, err := doScriptCheckContext(t.Context(), "run", request)
	if err != nil {
		t.Fatalf("script_check refused its own schema example: %v", err)
	}
	if words, _ := result.(map[string]any)["words"].(int); words == 0 {
		t.Fatalf("script_check example counted no words: %#v", result)
	}

	plan := example("plan_check", "scene_plan")
	request, _ = json.Marshal(map[string]json.RawMessage{"scene_plan": plan, "duration_seconds": json.RawMessage("30")})
	result, _, err = doPlanCheckContext(t.Context(), "run", request)
	if err != nil {
		t.Fatalf("plan_check refused its own schema example: %v", err)
	}
	if endsAt, _ := result.(map[string]any)["ends_at"].(float64); endsAt != 30 {
		t.Fatalf("plan_check example ends_at = %v, want 30 (the scene timing fields must be the ones the tool reads)", endsAt)
	}

	lines := example("edge_tts", "lines")
	var parsed []narrationLine
	if err := json.Unmarshal(lines, &parsed); err != nil || len(parsed) != 2 || parsed[0].Text == "" {
		t.Fatalf("lines example does not parse as narration lines: %v %#v", err, parsed)
	}
}
