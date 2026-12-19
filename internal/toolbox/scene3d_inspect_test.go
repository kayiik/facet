package toolbox

import (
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
