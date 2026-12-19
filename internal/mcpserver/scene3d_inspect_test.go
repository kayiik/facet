package mcpserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// Playback controls over MCP: with every digest valid, a scene whose
// hero asset lost its animations, and a scene selecting a take that
// does not exist, are both refused — byte verification is not
// playback readiness on either route.
func TestScene3DInspectOverMCPRefusesUnplayableScenes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(t *testing.T, root string)
		wantErr string
	}{
		{"animations removed, digest refreshed", func(t *testing.T, root string) {
			dir := filepath.Join(root, "fixtures", "human-motion")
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
			scene := filepath.Join(dir, "scene3d.json")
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
		}, "no animations"},
		{"selected take missing", func(t *testing.T, root string) {
			scene := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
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
		}, "clips[2].take:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := scene3dFixtureProject(t, false)
			tc.edit(t, root)
			cs := connect(t, Options{Root: root}, nil)
			_, env := call(t, cs, "scene3d_inspect", map[string]any{
				"scene_path":  filepath.Join(root, "fixtures", "human-motion", "scene3d.json"),
				"project_dir": root,
			})
			if env.OK {
				t.Fatalf("unplayable scene passed over MCP: %+v", env)
			}
			if env.Error == nil || !strings.Contains(env.Error.Message, tc.wantErr) {
				t.Fatalf("want refusal containing %q, got %+v", tc.wantErr, env.Error)
			}
		})
	}
}
