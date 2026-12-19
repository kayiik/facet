package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #127 scene preparation on the installed route: a draft whose
// digests are blank must come back as a written, verified,
// playback-ready scene record; a draft declaring a take the asset
// does not contain must be refused with no output left behind. The
// CLI and MCP surfaces share this executor, so both inherit it.

func scene3dDraft(t *testing.T, blankDigests bool, take string) (string, string, string) {
	t.Helper()
	scene, root := scene3dProject(t, false)
	dst := filepath.Dir(scene)
	b, err := os.ReadFile(scene)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if blankDigests {
		for _, a := range doc["assets"].([]any) {
			a.(map[string]any)["sha256"] = ""
		}
	}
	if take != "" {
		for _, c := range doc["clips"].([]any) {
			cm := c.(map[string]any)
			if cm["id"] == "kick-clip" {
				cm["take"] = take
			}
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(dst, "draft.json")
	if err := os.WriteFile(draft, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return draft, root, filepath.Join(dst, "prepared.json")
}

func TestScene3DPrepareWritesVerifiedRecord(t *testing.T) {
	draft, root, out := scene3dDraft(t, true, "")
	data := []byte(`{"draft_path":` + quote(draft) + `,"project_dir":` + quote(root) + `,"out_path":` + quote(out) + `}`)
	res, _, err := doScene3DPrepareContext(t.Context(), "run", data)
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["prepared"] != true || m["scene_path"] != out {
		t.Fatalf("result = %v", m)
	}
	if m["verified"] != true || m["playback_ready"] != true {
		t.Fatalf("prepared record must verify and be playback ready, result = %v", m)
	}
	// The written record passes the inspection route as-is.
	data = []byte(`{"scene_path":` + quote(out) + `,"project_dir":` + quote(root) + `}`)
	res, _, err = doScene3DInspectContext(t.Context(), "run", data)
	if err != nil {
		t.Fatal(err)
	}
	if res.(map[string]any)["verified"] != true {
		t.Fatalf("written record does not verify on inspect: %v", res)
	}
}

func TestScene3DPrepareRefusesMissingTake(t *testing.T) {
	draft, root, out := scene3dDraft(t, true, "somersault")
	data := []byte(`{"draft_path":` + quote(draft) + `,"project_dir":` + quote(root) + `,"out_path":` + quote(out) + `}`)
	_, _, err := doScene3DPrepareContext(t.Context(), "run", data)
	if err == nil || !strings.Contains(err.Error(), "clips[2].take:") {
		t.Fatalf("want missing-take refusal at clips[2].take, got %v", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("refused preparation left an output at %q", out)
	}
}
