package toolbox

import (
	"strings"
	"testing"
)

// facet#100: props.duration stretches a recipe to narration length
// through dispatch, for every contract, without looping.
func TestNormalizeCanvasPropsDurationContract(t *testing.T) {
	resolved := &canvasRecipe{id: "demo", shapes: []string{"16:9"}}

	r := canvasComposeRequest{Props: map[string]any{"duration": 12.0, "title": "Hello", "beats": []any{"one", "two"}}}
	warnings, err := normalizeCanvasProps(&r, resolved)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if r.Duration != 12 {
		t.Fatalf("effective duration = %v, want 12 from props.duration", r.Duration)
	}
	if r.Props["durationSeconds"] != 12.0 {
		t.Fatalf("durationSeconds alias not folded: %v", r.Props)
	}
	// The runner flags carry the stretched duration.
	flags := canvasRunnerFlags(r, resolved, "render")
	found := false
	for i, f := range flags {
		if f == "--duration" && flags[i+1] == "12" {
			found = true
		}
	}
	if !found {
		t.Fatalf("runner flags %v lack --duration 12", flags)
	}

	// durationSeconds alias alone (remotion spelling) also stretches.
	r = canvasComposeRequest{Props: map[string]any{"durationSeconds": 60.0}}
	if _, err := normalizeCanvasProps(&r, resolved); err != nil || r.Duration != 60 {
		t.Fatalf("alias duration = %v, err %v; want 60", r.Duration, err)
	}

	// An explicit request duration wins and says so.
	r = canvasComposeRequest{Duration: 8, Props: map[string]any{"duration": 12.0}}
	warnings, err = normalizeCanvasProps(&r, resolved)
	if err != nil || r.Duration != 8 || len(warnings) != 1 || !strings.Contains(warnings[0], "overrides") {
		t.Fatalf("request-wins: duration %v warnings %v err %v", r.Duration, warnings, err)
	}
	if r.Props["duration"] != 8.0 {
		t.Fatalf("props.duration not rewritten to effective: %v", r.Props)
	}

	// The two spellings disagreeing is a caller error, not a coin flip.
	r = canvasComposeRequest{Props: map[string]any{"duration": 12.0, "durationSeconds": 9.0}}
	if _, err := normalizeCanvasProps(&r, resolved); err == nil {
		t.Fatal("disagreeing duration spellings accepted")
	}
	// Non-positive / non-numeric durations are rejected in dispatch.
	for _, props := range []map[string]any{{"duration": 0.0}, {"duration": -3.0}, {"duration": "12"}} {
		r = canvasComposeRequest{Props: props}
		if _, err := normalizeCanvasProps(&r, resolved); err == nil {
			t.Fatalf("props %v accepted", props)
		}
	}
}

// Content aliases fold to canonical names; standard props validate
// against the contract even when the pack schema predates them.
func TestNormalizeCanvasPropsContentAndSchema(t *testing.T) {
	resolved := &canvasRecipe{
		id:     "legacy",
		shapes: []string{"9:16"},
		propsSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"palette": map[string]any{"type": "string", "enum": []any{"sunset", "meadow"}},
				"speed":   map[string]any{"type": "number", "minimum": 0.5, "maximum": 2.0},
			},
		},
	}
	r := canvasComposeRequest{Width: 1920, Height: 1080, Props: map[string]any{
		"headline": "SHIPPED!", "subline": "live", "duration": 12.0,
		"beats": []any{"a", "b"}, "footer": "opt-in", "palette": "sunset",
	}}
	warnings, err := normalizeCanvasProps(&r, resolved)
	if err != nil {
		t.Fatalf("standard props against legacy schema: %v", err)
	}
	if r.Props["title"] != "SHIPPED!" || r.Props["subtitle"] != "live" {
		t.Fatalf("aliases not folded: %v", r.Props)
	}
	// 9:16 recipe rendered 16:9 warns about the stretch (facet#100).
	if len(warnings) != 1 || !strings.Contains(warnings[0], "stretch") {
		t.Fatalf("aspect warning = %v", warnings)
	}

	// Declared props are validated: enum, range, and standard types.
	for _, props := range []map[string]any{
		{"palette": "neon"},
		{"speed": 9.0},
		{"beats": []any{"ok", 3.0}},
		{"title": 42.0},
	} {
		r = canvasComposeRequest{Props: props}
		if _, err := normalizeCanvasProps(&r, resolved); err == nil {
			t.Fatalf("props %v accepted", props)
		}
	}

	// Unknown props warn and pass through (back-compat), never fail.
	r = canvasComposeRequest{Props: map[string]any{"mystery": true}}
	warnings, err = normalizeCanvasProps(&r, resolved)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "mystery") {
		t.Fatalf("unknown prop: warnings %v err %v", warnings, err)
	}
	// Declared aspect renders without the stretch warning.
	r = canvasComposeRequest{Width: 1080, Height: 1920, Props: map[string]any{}}
	if warnings, err = normalizeCanvasProps(&r, resolved); err != nil || len(warnings) != 0 {
		t.Fatalf("declared aspect: warnings %v err %v", warnings, err)
	}
}

// Hyperframes recipes used to receive no props at all: dispatch now
// stages window.__facetProps and the requested duration/size.
func TestInjectHyperframesProps(t *testing.T) {
	html := `<!DOCTYPE html><html><body><div data-composition-id="root" data-duration="3" data-width="1920" data-height="1080"></div><script>const p = window.__facetProps || {};</script></body></html>`
	out := injectHyperframesProps(html, map[string]any{"title": "Hi </script><b>", "duration": 12.0}, 12, 1080, 1920)
	if !strings.Contains(out, `data-duration="12"`) || !strings.Contains(out, `data-width="1080"`) || !strings.Contains(out, `data-height="1920"`) {
		t.Fatalf("root attrs not rewritten: %s", out)
	}
	propsAt := strings.Index(out, "window.__facetProps =")
	scriptAt := strings.Index(out, "const p =")
	if propsAt < 0 || scriptAt < 0 || propsAt > scriptAt {
		t.Fatalf("props not staged before composition script: %s", out)
	}
	if strings.Contains(out, "Hi </script>") {
		t.Fatalf("prop string broke out of script tag: %s", out)
	}
	// No props, no duration: composition untouched (back-compat).
	if got := injectHyperframesProps(html, nil, 0, 0, 0); got != html {
		t.Fatalf("untouched composition changed: %s", got)
	}
}
