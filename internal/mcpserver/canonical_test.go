package mcpserver

import (
	"strings"
	"testing"
)

func canonicalized(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()
	if conflict := canonicalizeArgKeys(tool, args); conflict != "" {
		t.Fatalf("canonicalizeArgKeys(%s) refused unexpected input: %s", tool, conflict)
	}
	return args
}

func TestCanonicalizeArgKeysFoldsNestedObjectsAndArrays(t *testing.T) {
	// A nested object uses the schema property's canonical spelling.
	args := canonicalized(t, "output_review", map[string]any{
		"Input":     "clip.mp4",
		"Coverage":  map[string]any{"Timing_Path": "timing.json", "CAPTIONS_PATH": "caps.srt"},
		"Evidence_": map[string]any{"Ignored": true}, // unknown key: decoder refuses it
	})
	if args["input"] != "clip.mp4" {
		t.Errorf("top-level Input not folded: %v", args)
	}
	coverage, _ := args["coverage"].(map[string]any)
	if coverage["timing_path"] != "timing.json" || coverage["captions_path"] != "caps.srt" {
		t.Errorf("nested coverage keys not folded: %v", coverage)
	}

	// An array of schema-described objects is walked item by item.
	args = canonicalized(t, "source_edit", map[string]any{
		"Segments": []any{map[string]any{
			"Input": "clip.mp4", "Start": 0, "End": 1,
			"Unknown_Path": "keep-me.mp4",
		}},
	})
	segments, _ := args["segments"].([]any)
	item, _ := segments[0].(map[string]any)
	if item["input"] != "clip.mp4" || item["start"] != 0 || item["end"] != 1 {
		t.Errorf("array item keys not folded: %v", item)
	}
	if item["Unknown_Path"] != "keep-me.mp4" {
		t.Errorf("unknown array item key was renamed or dropped: %v", item)
	}
}

// Canonical and legacy spellings are rewritten to one destination name, so
// every downstream policy sees the same key whichever spelling arrived.
func TestCanonicalizeArgKeysAliasParity(t *testing.T) {
	for _, tool := range []string{"audio_probe", "scene_detect", "silence_cutter", "visual_qa"} {
		for _, key := range []string{"input", "Input", "INPUT", "iNpUt"} {
			args := canonicalized(t, tool, map[string]any{key: "clip.mp4"})
			if args["input_path"] != "clip.mp4" || len(args) != 1 {
				t.Errorf("%s %s = %v, want input_path only", tool, key, args)
			}
		}
		// Agreeing alias and canonical field collapse to one.
		args := canonicalized(t, tool, map[string]any{"Input": "clip.mp4", "input_path": "clip.mp4"})
		if args["input_path"] != "clip.mp4" || len(args) != 1 {
			t.Errorf("%s agreeing aliases = %v, want one input_path", tool, args)
		}
	}
	args := canonicalized(t, "edge_tts", map[string]any{"Output": "voice.mp3"})
	if args["output_path"] != "voice.mp3" || len(args) != 1 {
		t.Errorf("edge_tts Output = %v, want output_path only", args)
	}
}

func TestCanonicalizeArgKeysConflictsNameLocationAndAreDeterministic(t *testing.T) {
	cases := []struct {
		tool string
		args func() map[string]any
		want []string
	}{
		{
			tool: "output_review",
			args: func() map[string]any {
				return map[string]any{
					"input": "clip.mp4",
					"coverage": map[string]any{
						"timing_path": "a.json",
						"Timing_Path": "b.json",
					},
				}
			},
			want: []string{"coverage.timing_path", "Timing_Path"},
		},
		{
			tool: "source_edit",
			args: func() map[string]any {
				return map[string]any{
					"segments": []any{map[string]any{
						"Input": "a.mp4", "input": "b.mp4", "start": 0, "end": 1,
					}},
				}
			},
			want: []string{"segments[0].input", "Input"},
		},
		{
			tool: "audio_probe",
			args: func() map[string]any {
				return map[string]any{"Input": "a.mp4", "input_path": "b.mp4"}
			},
			want: []string{"input", "input_path"},
		},
	}
	for _, c := range cases {
		var message string
		for i := 0; i < 10; i++ {
			got := canonicalizeArgKeys(c.tool, c.args())
			if got == "" {
				t.Fatalf("%s conflict accepted", c.tool)
			}
			if i == 0 {
				message = got
			} else if got != message {
				t.Fatalf("%s conflict message is not deterministic: %q then %q", c.tool, message, got)
			}
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("%s conflict message %q does not name %q", c.tool, got, want)
				}
			}
		}
	}
}

// A map the schema leaves open (additionalProperties, no declared properties)
// is not renamed: normalizing unknown names there would broaden the request
// surface beyond fields the tool publishes.
func TestCanonicalizeArgKeysLeavesUndescribedMapsAlone(t *testing.T) {
	args := canonicalized(t, "subtitle_gen", map[string]any{
		"segments":    []any{},
		"corrections": map[string]any{"Input": "keep", "Timing_Path": "keep-too"},
	})
	corrections, _ := args["corrections"].(map[string]any)
	if corrections["Input"] != "keep" || corrections["Timing_Path"] != "keep-too" {
		t.Errorf("undescribed map keys were renamed: %v", corrections)
	}
	if len(corrections) != 2 {
		t.Errorf("undescribed map keys changed: %v", corrections)
	}
}
