package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cueSegments() []transcriptSegment {
	return []transcriptSegment{
		{
			Text:  "The sky is blue",
			Start: 0,
			End:   2,
			Words: []wordTimestamp{
				{Word: "The", Start: 0, End: 0.4},
				{Word: "sky", Start: 0.4, End: 0.9},
				{Word: "is", Start: 0.9, End: 1.1},
				{Word: "blue.", Start: 1.1, End: 2},
			},
		},
		{
			Text:  "Light scatters",
			Start: 2.5,
			End:   4,
			Words: []wordTimestamp{
				{Word: "Light", Start: 2.5, End: 3.1},
				{Word: "scatters", Start: 3.1, End: 4},
			},
		},
	}
}

func TestBuildAudioCuesPinsBeatsToAnchorWords(t *testing.T) {
	cues, err := buildAudioCues(cueSegments(), []cueBeat{
		{ID: "intro", AnchorWord: "sky"},
		{ID: "evidence", AnchorWord: "scatters"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cues) != 2 {
		t.Fatalf("got %d cues, want 2", len(cues))
	}
	// The anchor match is case- and punctuation-insensitive: "blue." in the
	// narration matches the beat's "blue", and keeps the spoken spelling.
	blue, err := buildAudioCues(cueSegments(), []cueBeat{{ID: "reveal", AnchorWord: "BLUE"}})
	if err != nil {
		t.Fatal(err)
	}
	if blue[0].AnchorWord != "blue." || blue[0].StartSec != 1.1 || blue[0].EndSec != 2 {
		t.Fatalf("blue cue = %+v, want anchor_word blue. at 1.1-2", blue[0])
	}
	if cues[0].ID != "intro" || cues[0].StartSec != 0.4 || cues[0].EndSec != 0.9 || cues[0].Confidence != 1 {
		t.Fatalf("intro cue = %+v, want sky at 0.4-0.9 with confidence 1", cues[0])
	}
	if cues[1].ID != "evidence" || cues[1].StartSec != 3.1 || cues[1].EndSec != 4 {
		t.Fatalf("evidence cue = %+v, want scatters at 3.1-4", cues[1])
	}
}

func TestBuildAudioCuesSpreadWordsHaveLowerConfidence(t *testing.T) {
	segments := []transcriptSegment{{Text: "Hello world", Start: 0, End: 2}}
	cues, err := buildAudioCues(segments, []cueBeat{{ID: "greet", AnchorWord: "world"}})
	if err != nil {
		t.Fatal(err)
	}
	if cues[0].Confidence != 0.5 {
		t.Fatalf("spread-word cue confidence = %v, want 0.5", cues[0].Confidence)
	}
	if cues[0].StartSec != 1 || cues[0].EndSec != 2 {
		t.Fatalf("spread-word cue = %+v, want 1-2", cues[0])
	}
}

func TestBuildAudioCuesRejectsBadBeats(t *testing.T) {
	for _, tc := range []struct {
		name  string
		beats []cueBeat
		want  string
	}{
		{"blank id", []cueBeat{{ID: "", AnchorWord: "sky"}}, "need an id"},
		{"duplicate id", []cueBeat{{ID: "a", AnchorWord: "sky"}, {ID: "a", AnchorWord: "blue"}}, `repeats id "a"`},
		{"blank anchor", []cueBeat{{ID: "a", AnchorWord: " "}}, "needs an anchor_word"},
		{"unspoken anchor", []cueBeat{{ID: "a", AnchorWord: "zebra"}}, "never says"},
	} {
		_, err := buildAudioCues(cueSegments(), tc.beats)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestLoadCuesFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cues.json")
	want := []audioCue{
		{ID: "intro", StartSec: 0.4, EndSec: 0.9, AnchorWord: "sky", Confidence: 1},
		{ID: "reveal", StartSec: 1.1, EndSec: 2, AnchorWord: "blue.", Confidence: 0.5},
	}
	if err := writeCuesFile(path, want); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc cuesFile
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != "1.0" || len(doc.Cues) != 2 {
		t.Fatalf("cues.json = %s (%v), want version 1.0 with 2 cues", data, err)
	}
	got, err := loadCuesFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got["intro"] != want[0] || got["reveal"] != want[1] {
		t.Fatalf("loaded cues = %#v, want %#v", got, want)
	}
	// A bare array is also a cues document.
	bare := filepath.Join(dir, "bare.json")
	if err := os.WriteFile(bare, []byte(`[{"id":"x","start_sec":0,"end_sec":1,"anchor_word":"hi","confidence":1}]`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCuesFile(bare); err != nil {
		t.Fatalf("bare array rejected: %v", err)
	}
}

func TestLoadCuesFileRejectsBadCues(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"blank id", `{"version":"1.0","cues":[{"id":"","start_sec":0,"end_sec":1}]}`, "needs an id"},
		{"duplicate id", `{"version":"1.0","cues":[{"id":"a","start_sec":0,"end_sec":1},{"id":"a","start_sec":1,"end_sec":2}]}`, `repeats id "a"`},
		{"end before start", `{"version":"1.0","cues":[{"id":"a","start_sec":2,"end_sec":1}]}`, "start_sec 2 and end_sec 1"},
		{"bad confidence", `{"version":"1.0","cues":[{"id":"a","start_sec":0,"end_sec":1,"confidence":2}]}`, "confidence 2"},
		{"not cues", `{"nope": true}`, "not a cues.json document"},
	} {
		path := filepath.Join(dir, "cues.json")
		if err := os.WriteFile(path, []byte(tc.body), 0644); err != nil {
			t.Fatal(err)
		}
		_, err := loadCuesFile(path)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestCheckPace(t *testing.T) {
	for _, pace := range []float64{0, -1, 4.5} {
		if err := checkPace(pace); err == nil {
			t.Errorf("pace %v accepted", pace)
		}
	}
	for _, pace := range []float64{0.5, 1, 1.25, 4} {
		if err := checkPace(pace); err != nil {
			t.Errorf("pace %v rejected: %v", pace, err)
		}
	}
}

func TestSubtitleGenWritesCuesFile(t *testing.T) {
	dir := t.TempDir()
	outSRT := filepath.Join(dir, "subs.srt")
	req := map[string]any{
		"segments": []map[string]any{
			{"text": "The sky is blue", "start": 0.0, "end": 2.0, "words": []map[string]any{
				{"word": "The", "start": 0.0, "end": 0.4},
				{"word": "sky", "start": 0.4, "end": 0.9},
				{"word": "is", "start": 0.9, "end": 1.1},
				{"word": "blue.", "start": 1.1, "end": 2.0},
			}},
		},
		"format":      "srt",
		"output_path": outSRT,
		"beats":       []map[string]any{{"id": "intro", "anchor_word": "sky"}, {"id": "reveal", "anchor_word": "blue"}},
	}
	data, _ := json.Marshal(req)
	res, _, err := doSubtitleGen("run", data)
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	cuesPath, _ := m["cues_output"].(string)
	if cuesPath == "" || m["audio_cue_count"] != 2 {
		t.Fatalf("result = %#v, want cues_output and audio_cue_count 2", m)
	}
	if cuesPath != filepath.Join(dir, "cues.json") {
		t.Fatalf("cues_output = %q, want cues.json beside the subtitle output", cuesPath)
	}
	loaded, err := loadCuesFile(cuesPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded["intro"].StartSec != 0.4 || loaded["reveal"].AnchorWord != "blue." {
		t.Fatalf("written cues = %#v", loaded)
	}
	// Without beats there is no cues file and no cues fields.
	req2 := map[string]any{
		"segments": []map[string]any{{"text": "Hi", "start": 0.0, "end": 1.0}},
		"format":   "srt", "output_path": filepath.Join(dir, "plain.srt"),
	}
	data2, _ := json.Marshal(req2)
	res2, _, err := doSubtitleGen("run", data2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res2.(map[string]any)["cues_output"]; ok {
		t.Fatal("subtitle_gen without beats reported cues_output")
	}
	// An unspoken anchor word fails instead of writing a cue that resolves
	// nowhere.
	req3 := map[string]any{
		"segments": []map[string]any{{"text": "Hi", "start": 0.0, "end": 1.0}},
		"format":   "srt", "output_path": filepath.Join(dir, "bad.srt"),
		"beats": []map[string]any{{"id": "x", "anchor_word": "zebra"}},
	}
	data3, _ := json.Marshal(req3)
	if _, _, err := doSubtitleGen("run", data3); err == nil || !strings.Contains(err.Error(), "never says") {
		t.Fatalf("unspoken anchor err = %v, want 'never says'", err)
	}
}

func TestPrepareComposerPropsLoadsCuesAndPace(t *testing.T) {
	dir := t.TempDir()
	cuesPath := filepath.Join(dir, "cues.json")
	if err := writeCuesFile(cuesPath, []audioCue{
		{ID: "intro", StartSec: 0.4, EndSec: 0.9, AnchorWord: "sky", Confidence: 1},
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareComposerProps(map[string]any{
		"cuts":      []any{map[string]any{"id": "a", "type": "text_card", "text": "A", "in_seconds": 0.0, "out_seconds": 1.0}},
		"cues_path": cuesPath,
		"pace":      1.25,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := plan.props["cues_path"]; leaked {
		t.Fatal("cues_path leaked into composer props")
	}
	cues, ok := plan.props["cues"].(map[string]any)
	if !ok {
		t.Fatalf("props cues = %#v, want the loaded map", plan.props["cues"])
	}
	intro, ok := cues["intro"].(map[string]any)
	if !ok || intro["start_sec"] != 0.4 || intro["anchor_word"] != "sky" {
		t.Fatalf("props cues[intro] = %#v", cues["intro"])
	}
	if plan.props["pace"] != 1.25 {
		t.Fatalf("props pace = %v, want 1.25", plan.props["pace"])
	}

	// Inline cues and a cues_path together are ambiguous.
	if _, err := prepareComposerProps(map[string]any{
		"cuts":      []any{map[string]any{"id": "a", "type": "text_card", "text": "A", "in_seconds": 0.0, "out_seconds": 1.0}},
		"cues":      map[string]any{"intro": map[string]any{"start_sec": 0.0, "end_sec": 1.0}},
		"cues_path": cuesPath,
	}); err == nil || !strings.Contains(err.Error(), "cannot both be given") {
		t.Fatalf("cues + cues_path err = %v", err)
	}
	// A bad pace fails before any render.
	for _, pace := range []any{0.0, -1.0, 5.0, "fast"} {
		if _, err := prepareComposerProps(map[string]any{
			"cuts": []any{map[string]any{"id": "a", "type": "text_card", "text": "A", "in_seconds": 0.0, "out_seconds": 1.0}},
			"pace": pace,
		}); err == nil {
			t.Fatalf("pace %v accepted", pace)
		}
	}
	// A missing cues file fails naming the path.
	if _, err := prepareComposerProps(map[string]any{
		"cuts":      []any{map[string]any{"id": "a", "type": "text_card", "text": "A", "in_seconds": 0.0, "out_seconds": 1.0}},
		"cues_path": filepath.Join(dir, "missing.json"),
	}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("missing cues file err = %v", err)
	}
}

func TestHyperFramesScaffoldInjectsCuesAndPace(t *testing.T) {
	_ = fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	dir := t.TempDir()
	cuesPath := filepath.Join(dir, "cues.json")
	if err := writeCuesFile(cuesPath, []audioCue{
		{ID: "beat", StartSec: 1.5, EndSec: 2.5, AnchorWord: "blue.", Confidence: 1},
		{ID: "intro", StartSec: 0.4, EndSec: 0.9, AnchorWord: "sky", Confidence: 1},
	}); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(dir, "hf")
	request, _ := json.Marshal(map[string]any{
		"operation": "scaffold_workspace", "workspace_path": workspace,
		"cues_path": cuesPath, "pace": 1.25,
	})
	result, _, err := doHyperFramesCompose("run", request)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := result.(map[string]any)["files"].([]string)
	wantCues, wantProps := filepath.Join(workspace, "cues.json"), filepath.Join(workspace, "props.json")
	found := map[string]bool{}
	for _, f := range files {
		found[f] = true
	}
	if !found[wantCues] || !found[wantProps] {
		t.Fatalf("scaffold files = %v, want cues.json and props.json listed", files)
	}
	// cues.json is the canonical document, sorted by id for determinism.
	data, err := os.ReadFile(wantCues)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"id": "beat"`) || strings.Index(string(data), `"id": "beat"`) > strings.Index(string(data), `"id": "intro"`) {
		t.Fatalf("workspace cues.json not sorted by id:\n%s", data)
	}
	// props.json carries the same cues as a map plus the pace scalar.
	propsData, err := os.ReadFile(wantProps)
	if err != nil {
		t.Fatal(err)
	}
	var props map[string]any
	if err := json.Unmarshal(propsData, &props); err != nil {
		t.Fatal(err)
	}
	if props["pace"] != 1.25 {
		t.Fatalf("props.json pace = %v, want 1.25", props["pace"])
	}
	cuesMap, ok := props["cues"].(map[string]any)
	if !ok {
		t.Fatalf("props.json cues = %#v", props["cues"])
	}
	beat, ok := cuesMap["beat"].(map[string]any)
	if !ok || beat["start_sec"] != 1.5 {
		t.Fatalf("props.json cues[beat] = %#v", cuesMap["beat"])
	}
	// The root composition names the cues file and the pace.
	html, err := os.ReadFile(filepath.Join(workspace, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `data-facet-cues="cues.json"`) {
		t.Fatalf("index.html missing data-facet-cues:\n%s", html)
	}
	if !strings.Contains(string(html), `data-facet-pace="1.25"`) {
		t.Fatalf("index.html missing data-facet-pace:\n%s", html)
	}
}

func TestHyperFramesScaffoldCuesWithoutPace(t *testing.T) {
	_ = fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	dir := t.TempDir()
	cuesPath := filepath.Join(dir, "cues.json")
	if err := writeCuesFile(cuesPath, []audioCue{
		{ID: "intro", StartSec: 0.4, EndSec: 0.9, AnchorWord: "sky", Confidence: 1},
	}); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(dir, "hf")
	request, _ := json.Marshal(map[string]any{
		"operation": "scaffold_workspace", "workspace_path": workspace, "cues_path": cuesPath,
	})
	if _, _, err := doHyperFramesCompose("run", request); err != nil {
		t.Fatal(err)
	}
	propsData, err := os.ReadFile(filepath.Join(workspace, "props.json"))
	if err != nil {
		t.Fatal(err)
	}
	var props map[string]any
	if err := json.Unmarshal(propsData, &props); err != nil {
		t.Fatal(err)
	}
	if props["pace"] != 1.0 {
		t.Fatalf("props.json pace = %v, want the 1.0 default", props["pace"])
	}
	html, _ := os.ReadFile(filepath.Join(workspace, "index.html"))
	if strings.Contains(string(html), "data-facet-pace") {
		t.Fatalf("index.html names a pace nobody set:\n%s", html)
	}
	// A bad pace fails the scaffold instead of writing a workspace that
	// plays at the wrong speed. (pace 0 means "not given".)
	bad, _ := json.Marshal(map[string]any{
		"operation": "scaffold_workspace", "workspace_path": filepath.Join(dir, "hf-bad"), "pace": -1.0,
	})
	if _, _, err := doHyperFramesCompose("run", bad); err == nil || !strings.Contains(err.Error(), "pace must be") {
		t.Fatalf("negative pace err = %v", err)
	}
}
