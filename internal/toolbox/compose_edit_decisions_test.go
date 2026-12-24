package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A Remotion request may keep its cuts under edit_decisions and still declare
// narration, captions and frame size at the top level: the schema advertises
// those fields for every operation. editDecisionsProps used to lift only the
// edit decisions, so the composer received a silent, uncaptioned 1920x1080
// render and reported success. Asserted against the props the renderer really
// receives, through the fake CLI, so removing the lift fails here.
func TestEditDecisionsKeepsTopLevelMediaAndShape(t *testing.T) {
	_, props := captureEditDecisionsProps(t, func(workspace string) map[string]any {
		composeRuntimeFixture(t, filepath.Join(workspace, "narration", "voice.wav"), "RIFF\x24\x00\x00\x00WAVEfmt ")
		timing := filepath.Join(workspace, "narration.timing.json")
		composeRuntimeFixture(t, timing, `{
		  "duration_seconds": 1,
		  "lines": [{"id": "hook", "start": 0, "end": 1}],
		  "words": [{"word": "Hello", "start": 0, "end": 0.5, "line": "hook"}]
		}`)
		return map[string]any{
			"output": "renders/final.mp4",
			"audio": map[string]any{
				"narration": map[string]any{"src": filepath.Join(workspace, "narration", "voice.wav")},
			},
			"captions": map[string]any{"timing_path": timing, "words_per_page": 3},
			"width":    1080,
			"height":   1920,
			"edit_decisions": map[string]any{
				"render_runtime": "remotion",
				"cuts": []any{map[string]any{
					"id": "c1", "type": "hero_title", "text": "x", "in_seconds": 0, "out_seconds": 1,
				}},
			},
		}
	})

	audio, ok := props["audio"].(map[string]any)
	if !ok {
		t.Fatalf("renderer props lost audio: %v", props)
	}
	narration, ok := audio["narration"].(map[string]any)
	if !ok || narration["src"] == "" {
		t.Fatalf("renderer props lost narration: %v", audio)
	}
	if props["captions"] == nil {
		t.Fatalf("renderer props lost captions: %v", props)
	}
	if props["width"] != float64(1080) || props["height"] != float64(1920) {
		t.Fatalf("renderer props lost frame size: %vx%v", props["width"], props["height"])
	}
	if _, ok := props["cuts"]; !ok {
		t.Fatalf("renderer props lost the edit decision cuts: %v", props)
	}
}

// A narration path that cannot be read must fail the request with
// input_not_found before a render starts, instead of rendering silently.
func TestEditDecisionsMissingNarrationFailsWithInputNotFound(t *testing.T) {
	workspace := composeDeliveryFixture(t, "process.exit(23);\n")
	missing := filepath.Join(workspace, "narration", "missing.wav")
	request := map[string]any{
		"output":   "renders/final.mp4",
		"audio":    map[string]any{"narration": map[string]any{"src": missing}},
		"captions": map[string]any{"words": []any{map[string]any{"word": "Hi", "startMs": 0.0, "endMs": 500.0}}},
		"width":    1080,
		"height":   1920,
		"edit_decisions": map[string]any{
			"render_runtime": "remotion",
			"cuts": []any{map[string]any{
				"id": "c1", "type": "hero_title", "text": "x", "in_seconds": 0, "out_seconds": 1,
			}},
		},
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = doVideoCompose("run", data)
	if err == nil {
		t.Fatal("missing narration was accepted")
	}
	if code := errorEnvelope("video_compose", "run", err).Error.Code; code != "input_not_found" {
		t.Fatalf("missing narration error = %q, want input_not_found: %+v", code, errorEnvelope("video_compose", "run", err).Error)
	}
}

// captureEditDecisionsProps installs a renderer that records the props it was
// handed and fails, so the real dispatch path is exercised without a render.
func captureEditDecisionsProps(t *testing.T, build func(workspace string) map[string]any) (string, map[string]any) {
	t.Helper()
	workspace := composeDeliveryFixture(t, `
const fs = require('fs');
const arg = process.argv.find(value => value.startsWith('--props='));
fs.copyFileSync(arg.slice('--props='.length), '../captured-edit-props.json');
process.exit(23);
`)
	data, err := json.Marshal(build(workspace))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := doVideoCompose("run", data); err == nil {
		t.Fatal("capture-only renderer must fail, never report a successful render")
	}
	body, err := os.ReadFile(filepath.Join(workspace, "captured-edit-props.json"))
	if err != nil {
		t.Fatalf("renderer never received props: %v", err)
	}
	var props map[string]any
	if err := json.Unmarshal(body, &props); err != nil {
		t.Fatal(err)
	}
	return workspace, props
}
