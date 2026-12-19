package toolbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #127: the installed route must refuse a tampered asset at the same
// field path the scene3d package pins, and pass the valid control.
// The CLI and MCP surfaces share this executor, so both inherit it.

func scene3dProject(t *testing.T, tamper bool) (string, string) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "..", "fixtures", "human-motion")
	dst := filepath.Join(root, "fixtures", "human-motion")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scene3d.json", "hero.gltf", "partner.gltf", "ball.gltf"} {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if tamper && name == "hero.gltf" {
			b = append(b, 'x')
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dst, "scene3d.json"), root
}

func TestScene3DInspectValidControlPasses(t *testing.T) {
	scene, root := scene3dProject(t, false)
	data := []byte(`{"scene_path":` + quote(scene) + `,"project_dir":` + quote(root) + `}`)
	res, _, err := doScene3DInspectContext(t.Context(), "run", data)
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["verified"] != true || m["scene_id"] != "human-motion-fixture" {
		t.Fatalf("result = %v", m)
	}
	if m["playback_ready"] != true {
		t.Fatalf("valid fixture must be playback ready, result = %v", m)
	}
	if len(m["assets"].([]any)) != 3 || len(m["clips"].([]any)) != 4 {
		t.Fatalf("assets/clips = %v/%v", m["assets"], m["clips"])
	}
}

func TestScene3DInspectRefusesTamperedAsset(t *testing.T) {
	scene, root := scene3dProject(t, true)
	data := []byte(`{"scene_path":` + quote(scene) + `,"project_dir":` + quote(root) + `}`)
	_, _, err := doScene3DInspectContext(t.Context(), "run", data)
	if err == nil || !strings.Contains(err.Error(), "assets[0].sha256:") {
		t.Fatalf("want refusal at assets[0].sha256, got %v", err)
	}
}

func quote(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}

// Playback controls on the installed route: byte verification alone
// must not pass a scene that cannot play. Both controls keep every
// digest valid, so only playback validation can refuse them.
func TestScene3DInspectRefusesMissingAnimationAndMissingTake(t *testing.T) {
	t.Run("animations removed, digest refreshed", func(t *testing.T) {
		scene, root := scene3dProject(t, false)
		dir := filepath.Dir(scene)
		hero := filepath.Join(dir, "hero.gltf")
		b, err := os.ReadFile(hero)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		delete(doc, "animations")
		stripped, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hero, stripped, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(stripped)
		sb, err := os.ReadFile(scene)
		if err != nil {
			t.Fatal(err)
		}
		refreshed := strings.Replace(string(sb),
			"40746ca6c8ebc6560137ca7a31e486df5f2faba0dd7ad31e113e91706ea3d0a8",
			hex.EncodeToString(sum[:]), 1)
		if refreshed == string(sb) {
			t.Fatal("fixture digest not found to refresh")
		}
		if err := os.WriteFile(scene, []byte(refreshed), 0o644); err != nil {
			t.Fatal(err)
		}
		data := []byte(`{"scene_path":` + quote(scene) + `,"project_dir":` + quote(root) + `}`)
		_, _, err = doScene3DInspectContext(t.Context(), "run", data)
		if err == nil || !strings.Contains(err.Error(), "no animations") {
			t.Fatalf("want no-animations refusal, got %v", err)
		}
	})
	t.Run("selected take missing", func(t *testing.T) {
		scene, root := scene3dProject(t, false)
		sb, err := os.ReadFile(scene)
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(sb), `"take": "kick"`, `"take": "somersault"`, 1)
		if edited == string(sb) {
			t.Fatal("fixture take not found to edit")
		}
		if err := os.WriteFile(scene, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		data := []byte(`{"scene_path":` + quote(scene) + `,"project_dir":` + quote(root) + `}`)
		_, _, err = doScene3DInspectContext(t.Context(), "run", data)
		if err == nil || !strings.Contains(err.Error(), "clips[2].take:") {
			t.Fatalf("want missing-take refusal at clips[2].take, got %v", err)
		}
	})
}
