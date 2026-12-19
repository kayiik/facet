package scene3d

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #127 scene preparation: a draft (digests empty or stale) plus the
// raw asset files must become the declared scene record the player
// consumes — digests derived from the actual bytes, the record fully
// validated, and playback readiness proven through InspectProject
// before the output lands. Refusals leave no output behind.

func prepareProject(t *testing.T, edit func(*Scene)) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	dst := filepath.Join(root, "fixtures", "human-motion")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hero.gltf", "partner.gltf", "ball.gltf"} {
		b, err := os.ReadFile(filepath.Join(fixtureDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	committed, err := os.ReadFile(filepath.Join(fixtureDir(), "scene3d.json"))
	if err != nil {
		t.Fatal(err)
	}
	draft, err := parseDraft(committed)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(draft)
	}
	raw, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(dst, "draft.json")
	if err := os.WriteFile(draftPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return draftPath, root, filepath.Join(dst, "scene3d.json")
}

func committedScene(t *testing.T) *Scene {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir(), "scene3d.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPrepareFillsEmptyDigestsToFixtureRecord(t *testing.T) {
	draftPath, root, outPath := prepareProject(t, func(s *Scene) {
		for i := range s.Assets {
			s.Assets[i].SHA256 = ""
		}
	})
	report, written, err := PrepareProject(draftPath, root, outPath)
	if err != nil {
		t.Fatal(err)
	}
	if written != outPath {
		t.Fatalf("written = %q, want %q", written, outPath)
	}
	if !report.Verified || !report.PlaybackReady {
		t.Fatalf("prepared report verified=%v playback_ready=%v, want both true", report.Verified, report.PlaybackReady)
	}
	got, err := Parse(mustRead(t, outPath))
	if err != nil {
		t.Fatal(err)
	}
	want := committedScene(t)
	if len(got.Assets) != len(want.Assets) {
		t.Fatalf("assets = %d, want %d", len(got.Assets), len(want.Assets))
	}
	for i := range want.Assets {
		if got.Assets[i] != want.Assets[i] {
			t.Fatalf("assets[%d] = %+v, want %+v (digest derived from bytes)", i, got.Assets[i], want.Assets[i])
		}
	}
}

func TestPrepareCorrectsStaleDigest(t *testing.T) {
	const stale = "0000000000000000000000000000000000000000000000000000000000000000"
	draftPath, root, outPath := prepareProject(t, func(s *Scene) {
		for i := range s.Assets {
			s.Assets[i].SHA256 = stale
		}
	})
	if _, _, err := PrepareProject(draftPath, root, outPath); err != nil {
		t.Fatal(err)
	}
	got, err := Parse(mustRead(t, outPath))
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range got.Assets {
		if a.SHA256 == stale {
			t.Fatalf("assets[%d] kept the stale digest; preparation must derive digests from bytes", i)
		}
	}
}

func TestPrepareRefusesMissingTakeAndLeavesNoOutput(t *testing.T) {
	draftPath, root, outPath := prepareProject(t, func(s *Scene) {
		for i := range s.Clips {
			if s.Clips[i].ID == "kick-clip" {
				s.Clips[i].Take = "somersault"
			}
		}
	})
	_, _, err := PrepareProject(draftPath, root, outPath)
	if err == nil || !strings.Contains(err.Error(), "clips[2].take:") {
		t.Fatalf("want missing-take refusal at clips[2].take, got %v", err)
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("refused preparation left an output at %q", outPath)
	}
}

func TestPrepareRefusesMissingAssetFile(t *testing.T) {
	draftPath, root, outPath := prepareProject(t, nil)
	if err := os.Remove(filepath.Join(root, "fixtures", "human-motion", "ball.gltf")); err != nil {
		t.Fatal(err)
	}
	_, _, err := PrepareProject(draftPath, root, outPath)
	if err == nil || !strings.Contains(err.Error(), "assets[2].path:") {
		t.Fatalf("want missing-asset refusal at assets[2].path, got %v", err)
	}
}

// Determinism, measured the way the toolbox's deterministic set
// requires: two preparations of the same draft and bytes produce a
// byte-identical record.
func TestPrepareIsDeterministic(t *testing.T) {
	draftPath, root, outA := prepareProject(t, func(s *Scene) {
		for i := range s.Assets {
			s.Assets[i].SHA256 = ""
		}
	})
	outB := filepath.Join(filepath.Dir(outA), "scene3d-b.json")
	if _, _, err := PrepareProject(draftPath, root, outA); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareProject(draftPath, root, outB); err != nil {
		t.Fatal(err)
	}
	if string(mustRead(t, outA)) != string(mustRead(t, outB)) {
		t.Fatal("two preparations of the same draft produced different records")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The destination may never alias a referenced asset: writing the
// record over the GLB it declares would replace the bytes its
// digests were derived from, and a later inspection would fail the
// record preparation just proved (Codex retest of PR #170).
func TestPrepareRefusesAssetAliasDestination(t *testing.T) {
	draftPath, root, _ := prepareProject(t, nil)
	hero := filepath.Join(root, "fixtures", "human-motion", "hero.gltf")
	before := mustRead(t, hero)
	if _, _, err := PrepareProject(draftPath, root, hero); err == nil ||
		!strings.Contains(err.Error(), "hero-rig") {
		t.Fatalf("asset-alias destination must be refused naming the asset, got %v", err)
	}
	if after := mustRead(t, hero); string(after) != string(before) {
		t.Fatal("asset bytes changed by a refused preparation")
	}
}

// The overwrite contract: the only existing file preparation
// replaces is the draft itself. An unrelated pre-existing
// destination is refused and left byte-identical.
func TestPrepareRefusesExistingNonDraftDestination(t *testing.T) {
	draftPath, root, outPath := prepareProject(t, nil)
	sentinel := []byte("someone else's file\n")
	if err := os.WriteFile(outPath, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareProject(draftPath, root, outPath); err == nil ||
		!strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing non-draft destination must be refused, got %v", err)
	}
	if after := mustRead(t, outPath); string(after) != string(sentinel) {
		t.Fatal("existing destination changed by a refused preparation")
	}
	// A finished record passed as the draft re-prepares in place:
	// prepare once to a fresh destination, then prepare that file
	// as its own draft with no out_path.
	fresh := filepath.Join(root, "fixtures", "human-motion", "prepared.json")
	if _, _, err := PrepareProject(draftPath, root, fresh); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareProject(fresh, root, ""); err != nil {
		t.Fatalf("in-place re-preparation of an existing record must work: %v", err)
	}
}
