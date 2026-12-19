package mcpserver

import (
	"os"
	"path/filepath"
	"testing"
)

// PR #171 retest (OC1): two write-confinement gaps beyond the
// scene3d_prepare spellings. A legacy decoder alias the schema does
// not declare (edge_tts "output") let case variants name an external
// destination no boundary policy could see; and subtitle_gen's
// cues_path sidecar was classified as an input although the tool
// writes it. Both are exercised here through the real MCP boundary —
// edge_tts with a fake runner (no provider call), subtitle_gen with
// the real in-process tool.

// edge_tts accepts the legacy "output" field in place of
// "output_path". Canonical lowercase was already confined (it is a
// path key and an output key); its case variants were not fields the
// boundary knew at all, and each wrote an external MP3.
func TestEdgeTTSLegacyAliasConfinement(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	rec := &recorder{}
	setRunner(t, rec.run)
	cs := connect(t, Options{Root: root}, nil)
	resolved, err := resolveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	extMP3 := filepath.Join(external, "voice.mp3")

	for _, key := range []string{"output", "Output", "OUTPUT", "oUtPuT"} {
		_, env := call(t, cs, "edge_tts", map[string]any{"text": "hello", key: extMP3})
		if env.OK {
			t.Fatalf("%s: external destination through the legacy alias accepted: %+v", key, env)
		}
	}
	if got := rec.received(t); len(got) != 0 {
		t.Fatalf("refused calls reached the runner: %v", got)
	}

	// The canonical field, in any casing, is confined the same way.
	_, env := call(t, cs, "edge_tts", map[string]any{"text": "hello", "Output_Path": extMP3})
	if env.OK {
		t.Fatalf("Output_Path: external destination accepted: %+v", env)
	}

	// The documented alias stays valid inside the root: the runner
	// receives it resolved to the canonical field, confined.
	_, env = call(t, cs, "edge_tts", map[string]any{"text": "hello", "output": "voice.mp3"})
	if !env.OK {
		t.Fatalf("in-root legacy alias refused: %+v", env)
	}
	got := rec.received(t)
	if len(got) != 1 {
		t.Fatalf("runner calls = %d, want 1", len(got))
	}
	if _, aliasKept := got[0]["output"]; aliasKept {
		t.Errorf("runner still saw the alias field: %v", got[0])
	}
	if want := filepath.Join(resolved, "voice.mp3"); got[0]["output_path"] != want {
		t.Errorf("runner output_path = %v, want %s", got[0]["output_path"], want)
	}

	// Alias and canonical field naming different destinations is
	// ambiguous and refused; naming the same one twice is not.
	_, env = call(t, cs, "edge_tts", map[string]any{
		"text": "hello", "output": extMP3, "output_path": "voice.mp3",
	})
	if env.OK {
		t.Fatalf("conflicting output/output_path accepted: %+v", env)
	}
	_, env = call(t, cs, "edge_tts", map[string]any{
		"text": "hello", "output": "voice.mp3", "output_path": "voice.mp3",
	})
	if !env.OK {
		t.Fatalf("agreeing output/output_path refused: %+v", env)
	}
	if got := rec.received(t); len(got) != 2 {
		t.Fatalf("runner calls = %d, want 2", len(got))
	}
}

// subtitle_gen writes a cues.json sidecar at cues_path when beats
// are given. An external cues_path must refuse before anything is
// written — no creation, no overwrite — while an in-root sidecar
// stays valid.
func TestSubtitleGenCuesPathIsAWrite(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	cs := connect(t, Options{Root: root}, nil)
	resolved, err := resolveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	args := func(cuesPath string) map[string]any {
		return map[string]any{
			"segments":    []any{map[string]any{"text": "Hello from Facet", "start": 0, "end": 1.5}},
			"beats":       []any{map[string]any{"id": "b1", "anchor_word": "Hello"}},
			"output_path": "captions/hello.srt",
			"cues_path":   cuesPath,
		}
	}

	extCues := filepath.Join(external, "cues.json")
	sentinel := []byte("{\"version\":\"1.0\",\"cues\":[]}\n")
	if err := os.WriteFile(extCues, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}
	_, env := call(t, cs, "subtitle_gen", args(extCues))
	if env.OK {
		t.Fatalf("external cues_path accepted: %+v", env)
	}
	after, err := os.ReadFile(extCues)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(sentinel) {
		t.Fatal("external cues file was overwritten")
	}
	if _, err := os.Stat(filepath.Join(resolved, "captions", "hello.srt")); !os.IsNotExist(err) {
		t.Fatal("the refused call still wrote its in-root subtitle file")
	}

	fresh := filepath.Join(external, "fresh-cues.json")
	_, env = call(t, cs, "subtitle_gen", args(fresh))
	if env.OK {
		t.Fatalf("external fresh cues_path accepted: %+v", env)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatal("external cues file was created")
	}

	_, env = call(t, cs, "subtitle_gen", args("captions/cues.json"))
	if !env.OK {
		t.Fatalf("in-root cues_path refused: %+v", env)
	}
	if _, err := os.Stat(filepath.Join(resolved, "captions", "cues.json")); err != nil {
		t.Fatalf("in-root cues sidecar missing: %v", err)
	}
}

// cues_path keeps its other direction for the tools that read it:
// the per-tool classification must not turn the composers' input
// into a confined output.
func TestCuesPathDirectionDependsOnTheTool(t *testing.T) {
	root := t.TempDir()
	external := filepath.Join(t.TempDir(), "cues.json")
	args := map[string]any{"cues_path": external}
	if _, refusal := confineArguments("subtitle_gen", fixedRoot(root), args); refusal == nil {
		t.Fatal("subtitle_gen: external cues_path not refused")
	}
	if _, refusal := confineArguments("hyperframes_compose", fixedRoot(root), args); refusal != nil {
		t.Fatalf("hyperframes_compose: cues_path input refused: %v", refusal)
	}
}
