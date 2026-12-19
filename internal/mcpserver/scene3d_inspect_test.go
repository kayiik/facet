package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #127: the MCP route must carry the same byte-aware refusal as the
// CLI. Both share the toolbox executor; this pins the MCP surface so
// the two cannot drift: valid control passes, a tampered asset is
// refused at assets[0].sha256 before any encoding.

func scene3dFixtureProject(t *testing.T, tamper bool) string {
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
	return root
}

func TestScene3DInspectOverMCPValidAndTampered(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tamper bool
		wantOK bool
	}{
		{"valid control passes", false, true},
		{"tampered asset refused", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := scene3dFixtureProject(t, tc.tamper)
			cs := connect(t, Options{Root: root}, nil)
			_, env := call(t, cs, "scene3d_inspect", map[string]any{
				"scene_path":  filepath.Join(root, "fixtures", "human-motion", "scene3d.json"),
				"project_dir": root,
			})
			if env.OK != tc.wantOK {
				t.Fatalf("ok = %v, want %v (env %+v)", env.OK, tc.wantOK, env)
			}
			if !tc.wantOK {
				if env.Error == nil || !strings.Contains(env.Error.Message, "assets[0].sha256:") {
					t.Fatalf("want refusal at assets[0].sha256, got %+v", env.Error)
				}
			}
		})
	}
}
