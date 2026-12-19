package mcpserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kayiik/facet/internal/toolbox"
)

// issue172Session starts Run over newline-delimited JSON-RPC, the stdio
// transport a harness uses, and connects a real MCP client to it. Every call
// in this file goes through that stream, so the tests exercise the same
// boundary as an installed agent.
func issue172Session(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()
	p := newPipes(t)
	done := p.serve(testContext(t), opts)
	client := mcp.NewClient(&mcp.Implementation{Name: "issue172-test", Version: "0"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{},
	})
	cs, err := client.Connect(testContext(t), &mcp.IOTransport{Reader: p.clientIn, Writer: p.clientOut}, nil)
	if err != nil {
		t.Fatalf("connect over stdio: %v", err)
	}
	t.Cleanup(func() {
		within(t, "the client to close", func() { _ = cs.Close() })
		_ = p.clientOut.Close()
		waitRun(t, done)
	})
	return cs
}

func issue172File(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("synthetic fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// issue172SameFile compares filesystem identity rather than path spellings:
// Windows may spell one temp directory with an 8.3 short name (RUNNER~1) in
// one place and its long canonical form (runneradmin) in another, even though
// both name the same file.
func issue172SameFile(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// The artifact comparison must keep rejecting a sidecar reported at a
// different destination, and one absent from artifacts altogether.
func TestIssue172SidecarIdentityDetectsWrongOrMissingArtifact(t *testing.T) {
	dir := t.TempDir()
	want := issue172File(t, dir, "cues.json")
	wrong := issue172File(t, dir, "other.json")
	if !issue172SameFile(want, want) {
		t.Fatal("an existing expected sidecar did not match itself")
	}
	if issue172SameFile(wrong, want) {
		t.Fatal("a sidecar at a different destination matched the expected path")
	}
	if issue172SameFile(filepath.Join(dir, "missing.json"), want) {
		t.Fatal("a missing sidecar matched the expected path")
	}
}

// A nested field the decoder matches case-insensitively must be classified by
// the same path policy as its canonical spelling. output_review's
// coverage.timing_path is an output key, so an external value is refused; the
// case variant used to reach the estimate untouched (issue #172 case 1).
func TestIssue172OutputReviewNestedCaseVariantIsCanonicalizedAndConfined(t *testing.T) {
	root := testRoot(t)
	external := t.TempDir()
	issue172File(t, root, "clip.mp4")
	issue172File(t, external, "timing.json")
	externalTiming := filepath.Join(external, "timing.json")
	sentinel, err := os.ReadFile(externalTiming)
	if err != nil {
		t.Fatal(err)
	}
	cs := issue172Session(t, Options{Root: root})

	for _, key := range []string{"timing_path", "Timing_Path", "TIMING_PATH"} {
		_, env := call(t, cs, "estimate", map[string]any{
			"tool": "output_review",
			"arguments": map[string]any{
				"input":    "clip.mp4",
				"coverage": map[string]any{key: externalTiming},
			},
		})
		if env.OK {
			t.Fatalf("external coverage.%s accepted: %+v", key, env)
		}
		if env.Error == nil || env.Error.Code != "invalid_request" ||
			!strings.Contains(env.Error.Message, "coverage.timing_path") {
			t.Fatalf("coverage.%s refusal does not name the canonical nested argument: %+v", key, env.Error)
		}
	}
	after, err := os.ReadFile(externalTiming)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(sentinel) {
		t.Fatal("a refused external timing file was modified")
	}

	// An in-root relative case variant reaches the tool as the canonical field,
	// resolved against the root rather than the process working directory, and
	// with the same runner arguments as the canonical spelling.
	rec := &recorder{}
	setRunner(t, rec.run)
	cs = issue172Session(t, Options{Root: root})
	for _, key := range []string{"timing_path", "Timing_Path"} {
		_, env := call(t, cs, "output_review", map[string]any{
			"input":    "clip.mp4",
			"coverage": map[string]any{key: "timing.json"},
		})
		if !env.OK {
			t.Fatalf("in-root nested %s refused: %+v", key, env)
		}
	}
	calls := rec.received(t)
	if len(calls) != 2 {
		t.Fatalf("runner calls = %d, want 2", len(calls))
	}
	coverage, _ := calls[1]["coverage"].(map[string]any)
	if _, leaked := coverage["Timing_Path"]; leaked {
		t.Errorf("runner still saw the case variant: %v", coverage)
	}
	if want := filepath.Join(root, "timing.json"); coverage["timing_path"] != want {
		t.Errorf("runner coverage.timing_path = %v, want %s", coverage["timing_path"], want)
	}
	if !reflect.DeepEqual(calls[0]["coverage"], calls[1]["coverage"]) {
		t.Errorf("canonical and case-variant coverage differ: %v vs %v", calls[0]["coverage"], calls[1]["coverage"])
	}

	// Two spellings of one nested field are a conflict, refused deterministically
	// and naming both keys, before the runner sees the request.
	rec = &recorder{}
	setRunner(t, rec.run)
	cs = issue172Session(t, Options{Root: root})
	var conflictMessage string
	for i := 0; i < 5; i++ {
		_, env := call(t, cs, "output_review", map[string]any{
			"input": "clip.mp4",
			"coverage": map[string]any{
				"timing_path": "timing.json",
				"Timing_Path": "other.json",
			},
		})
		if env.OK {
			t.Fatalf("conflicting nested spellings accepted: %+v", env)
		}
		if len(rec.received(t)) != 0 {
			t.Fatal("a conflicting nested request reached the runner")
		}
		if i == 0 {
			conflictMessage = env.Error.Message
		} else if env.Error.Message != conflictMessage {
			t.Fatalf("conflict message changed between calls: %q then %q", conflictMessage, env.Error.Message)
		}
		for _, want := range []string{"coverage.timing_path", "Timing_Path"} {
			if !strings.Contains(env.Error.Message, want) {
				t.Errorf("conflict message %q does not name %q", env.Error.Message, want)
			}
		}
	}
}

// The four tools whose decoders accept the legacy input alias must resolve it
// against the root in any casing, and refuse a disagreement with input_path
// before running (issue #172 case 2).
func TestIssue172LegacyInputAliasesResolveAgainstRootRegardlessOfCase(t *testing.T) {
	root := testRoot(t)
	external := t.TempDir()
	issue172File(t, root, "clip.mp4")
	issue172File(t, external, "outside.mp4")

	cases := []struct {
		tool      string
		args      func(key, value string) map[string]any
		outputKey string
	}{
		{
			tool: "audio_probe",
			args: func(key, value string) map[string]any { return map[string]any{key: value} },
		},
		{
			tool:      "scene_detect",
			args:      func(key, value string) map[string]any { return map[string]any{key: value} },
			outputKey: "output_path",
		},
		{
			tool:      "silence_cutter",
			args:      func(key, value string) map[string]any { return map[string]any{key: value} },
			outputKey: "output_path",
		},
		{
			tool: "visual_qa",
			args: func(key, value string) map[string]any {
				return map[string]any{"operation": "probe", key: value}
			},
			outputKey: "output_dir",
		},
	}

	for _, c := range cases {
		t.Run(c.tool, func(t *testing.T) {
			// The estimate path stats the input, so success proves the relative
			// value resolved against the root from this process's working
			// directory, which is outside it.
			cs := issue172Session(t, Options{Root: root})
			for _, key := range []string{"input_path", "input", "Input", "INPUT"} {
				_, env := call(t, cs, "estimate", map[string]any{
					"tool":      c.tool,
					"arguments": c.args(key, "clip.mp4"),
				})
				if !env.OK {
					t.Fatalf("%s with %s: %+v", c.tool, key, env)
				}
			}

			// A run rewrites the alias to the canonical field and hands the
			// tool the same absolute path as the canonical spelling.
			rec := &recorder{}
			setRunner(t, rec.run)
			cs = issue172Session(t, Options{Root: root})
			for _, key := range []string{"input_path", "Input"} {
				_, env := call(t, cs, c.tool, c.args(key, "clip.mp4"))
				if !env.OK {
					t.Fatalf("in-root %s run refused: %+v", key, env)
				}
			}
			calls := rec.received(t)
			if len(calls) != 2 {
				t.Fatalf("runner calls = %d, want 2", len(calls))
			}
			if _, leaked := calls[1]["Input"]; leaked {
				t.Errorf("runner still saw Input: %v", calls[1])
			}
			if want := filepath.Join(root, "clip.mp4"); calls[1]["input_path"] != want {
				t.Errorf("runner input_path = %v, want %s", calls[1]["input_path"], want)
			}
			if !reflect.DeepEqual(calls[0], calls[1]) {
				t.Errorf("canonical and alias runs differ: %v vs %v", calls[0], calls[1])
			}

			// Disagreeing alias and canonical field is refused before running,
			// deterministically and naming both keys.
			rec = &recorder{}
			setRunner(t, rec.run)
			cs = issue172Session(t, Options{Root: root})
			var conflictMessage string
			for i := 0; i < 5; i++ {
				conflict := c.args("Input", "clip.mp4")
				conflict["input_path"] = "other.mp4"
				_, env := call(t, cs, c.tool, conflict)
				if env.OK {
					t.Fatalf("conflicting Input/input_path accepted: %+v", env)
				}
				if len(rec.received(t)) != 0 {
					t.Fatal("a conflicting request reached the runner")
				}
				if i == 0 {
					conflictMessage = env.Error.Message
				} else if env.Error.Message != conflictMessage {
					t.Fatalf("conflict message changed between calls: %q then %q", conflictMessage, env.Error.Message)
				}
				for _, want := range []string{"input", "input_path"} {
					if !strings.Contains(env.Error.Message, want) {
						t.Errorf("conflict message %q does not name %q", env.Error.Message, want)
					}
				}
			}

			if c.outputKey == "" {
				return
			}
			// An output case variant that names an external destination is
			// refused before the runner; a sentinel there is untouched and the
			// tool's output direction is unchanged.
			rec = &recorder{}
			setRunner(t, rec.run)
			cs = issue172Session(t, Options{Root: root})
			sentinelPath := issue172File(t, external, c.tool+"-sentinel.out")
			sentinel, err := os.ReadFile(sentinelPath)
			if err != nil {
				t.Fatal(err)
			}
			escaping := c.args("input", "clip.mp4")
			escaping[strings.ToUpper(c.outputKey[:1])+c.outputKey[1:]] = sentinelPath
			_, env := call(t, cs, c.tool, escaping)
			if env.OK {
				t.Fatalf("external output case variant accepted: %+v", env)
			}
			if len(rec.received(t)) != 0 {
				t.Fatal("an external output reached the runner")
			}
			after, err := os.ReadFile(sentinelPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(sentinel) {
				t.Fatal("a refused external output sentinel was modified")
			}
		})
	}
}

// subtitle_gen writes a cues.json sidecar beside its subtitle output. The
// sidecar must be described with the same measured provenance as every other
// artifact, not omitted from the envelope (issue #172 case 3).
func TestIssue172SubtitleGenSidecarArtifactProvenance(t *testing.T) {
	root := testRoot(t)
	cs := issue172Session(t, Options{Root: root})
	// The beats item uses case variants for both of its fields, so the array
	// and object walk is exercised by a real tool request.
	_, env := call(t, cs, "subtitle_gen", map[string]any{
		"segments":    []any{map[string]any{"text": "Hello from Facet", "start": 0, "end": 1.5}},
		"beats":       []any{map[string]any{"ID": "b1", "Anchor_Word": "Hello"}},
		"output_path": "captions/hello.srt",
		"Cues_Path":   "captions/cues.json",
	})
	if !env.OK {
		t.Fatalf("subtitle_gen failed: %+v", env)
	}
	if len(env.Artifacts) != 2 {
		t.Fatalf("artifacts = %d, want subtitle output and cues sidecar: %+v", len(env.Artifacts), env.Artifacts)
	}
	wantCues := filepath.Join(root, "captions", "cues.json")
	var cues *toolbox.Artifact
	for i := range env.Artifacts {
		if issue172SameFile(env.Artifacts[i].Path, wantCues) {
			cues = &env.Artifacts[i]
		}
	}
	if cues == nil {
		t.Fatalf("cues sidecar missing from artifacts: %+v", env.Artifacts)
	}
	if cues.MediaType != "application/json" || cues.Tool != "subtitle_gen" || cues.FacetVersion == "" {
		t.Fatalf("incomplete cues artifact descriptor: %+v", cues)
	}
	data, err := os.ReadFile(cues.Path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if cues.SHA256 != hex.EncodeToString(sum[:]) || cues.SizeBytes != int64(len(data)) {
		t.Fatalf("cues artifact does not describe its bytes: %+v", cues)
	}
	var result map[string]any
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result["cues_output"] != cues.Path {
		t.Errorf("result cues_output = %v, artifact path = %s", result["cues_output"], cues.Path)
	}
}

func TestIssue172SubtitleGenRefusesExternalSidecarBeforeWriting(t *testing.T) {
	root := testRoot(t)
	external := t.TempDir()
	cs := issue172Session(t, Options{Root: root})
	sentinel := []byte("{\"version\":\"1.0\",\"cues\":[]}\n")
	cues := filepath.Join(external, "cues.json")
	if err := os.WriteFile(cues, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}
	args := func(cuesPath string) map[string]any {
		return map[string]any{
			"segments":    []any{map[string]any{"text": "Hello from Facet", "start": 0, "end": 1.5}},
			"beats":       []any{map[string]any{"id": "b1", "anchor_word": "Hello"}},
			"output_path": "captions/hello.srt",
			"Cues_Path":   cuesPath,
		}
	}

	_, env := call(t, cs, "subtitle_gen", args(cues))
	if env.OK {
		t.Fatalf("external Cues_Path accepted: %+v", env)
	}
	after, err := os.ReadFile(cues)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(sentinel) {
		t.Fatal("external cues sidecar was overwritten")
	}
	if _, err := os.Stat(filepath.Join(root, "captions", "hello.srt")); !os.IsNotExist(err) {
		t.Fatal("the refused call still wrote its subtitle output")
	}

	// Two spellings naming different sidecars are refused before any write,
	// deterministically and naming both keys.
	var conflictMessage string
	for i := 0; i < 5; i++ {
		conflict := args("captions/a.json")
		conflict["cues_path"] = "captions/b.json"
		_, env = call(t, cs, "subtitle_gen", conflict)
		if env.OK {
			t.Fatalf("conflicting cues_path spellings accepted: %+v", env)
		}
		if i == 0 {
			conflictMessage = env.Error.Message
		} else if env.Error.Message != conflictMessage {
			t.Fatalf("conflict message changed between calls: %q then %q", conflictMessage, env.Error.Message)
		}
		for _, want := range []string{"cues_path", "Cues_Path"} {
			if !strings.Contains(env.Error.Message, want) {
				t.Errorf("conflict message %q does not name %q", env.Error.Message, want)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "captions")); !os.IsNotExist(err) {
		t.Fatal("a conflicting request created output files")
	}

	// Two spellings of one field inside an array item are refused before any
	// write, naming the location and both keys.
	arrayConflict := args("captions/a.json")
	arrayConflict["beats"] = []any{map[string]any{
		"ID": "b1", "id": "b2", "anchor_word": "Hello",
	}}
	_, env = call(t, cs, "subtitle_gen", arrayConflict)
	if env.OK {
		t.Fatalf("conflicting nested array spellings accepted: %+v", env)
	}
	for _, want := range []string{"beats[0].id", "ID"} {
		if !strings.Contains(env.Error.Message, want) {
			t.Errorf("array conflict message %q does not name %q", env.Error.Message, want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "captions")); !os.IsNotExist(err) {
		t.Fatal("a conflicting array request created output files")
	}
	after, err = os.ReadFile(cues)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(sentinel) {
		t.Fatal("a refused call modified the external sentinel sidecar")
	}
}

// edge_tts's legacy output alias and its case variants must be confined and
// conflicting spellings refused before the runner, which stands in for the
// provider here (no network or live TTS call).
func TestIssue172EdgeTTSCaseAliasesRefusedBeforeRunner(t *testing.T) {
	root := testRoot(t)
	external := t.TempDir()
	rec := &recorder{}
	setRunner(t, rec.run)
	cs := issue172Session(t, Options{Root: root})

	sentinelPath := issue172File(t, external, "voice-sentinel.mp3")
	sentinel, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"output", "Output", "OUTPUT", "oUtPuT", "Output_Path"} {
		_, env := call(t, cs, "edge_tts", map[string]any{"text": "hello", key: sentinelPath})
		if env.OK {
			t.Fatalf("external destination through %s accepted: %+v", key, env)
		}
	}
	if len(rec.received(t)) != 0 {
		t.Fatal("a refused TTS request reached the runner")
	}
	after, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(sentinel) {
		t.Fatal("a refused TTS call modified the external sentinel")
	}

	// Disagreeing alias and canonical field are refused deterministically,
	// naming both keys, before the runner.
	var conflictMessage string
	for i := 0; i < 5; i++ {
		_, env := call(t, cs, "edge_tts", map[string]any{
			"text": "hello", "Output": "voice.mp3", "output_path": "other.mp3",
		})
		if env.OK {
			t.Fatalf("conflicting Output/output_path accepted: %+v", env)
		}
		if i == 0 {
			conflictMessage = env.Error.Message
		} else if env.Error.Message != conflictMessage {
			t.Fatalf("conflict message changed between calls: %q then %q", conflictMessage, env.Error.Message)
		}
		for _, want := range []string{"output", "output_path"} {
			if !strings.Contains(env.Error.Message, want) {
				t.Errorf("conflict message %q does not name %q", env.Error.Message, want)
			}
		}
	}
	if len(rec.received(t)) != 0 {
		t.Fatal("a conflicting TTS request reached the runner")
	}

	// In-root alias spellings reach the runner as the canonical field, resolved
	// against the root.
	for _, key := range []string{"output", "Output"} {
		_, env := call(t, cs, "edge_tts", map[string]any{"text": "hello", key: "voice.mp3"})
		if !env.OK {
			t.Fatalf("in-root %s refused: %+v", key, env)
		}
	}
	calls := rec.received(t)
	if len(calls) != 2 {
		t.Fatalf("runner calls = %d, want 2", len(calls))
	}
	want := filepath.Join(root, "voice.mp3")
	for _, call := range calls {
		if _, leaked := call["output"]; leaked {
			t.Errorf("runner still saw the alias field: %v", call)
		}
		if call["output_path"] != want {
			t.Errorf("runner output_path = %v, want %s", call["output_path"], want)
		}
	}
	if !reflect.DeepEqual(calls[0], calls[1]) {
		t.Errorf("canonical and alias TTS runs differ: %v vs %v", calls[0], calls[1])
	}
}
