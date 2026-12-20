package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kayiik/facet/internal/scene3d"
)

func scene3dReviewFixtureProject(t *testing.T) string {
	t.Helper()
	root := scene3dFixtureProject(t, false)
	src := filepath.Join("..", "..", "fixtures", "human-motion")
	dst := filepath.Join(root, "fixtures", "human-motion")
	for _, name := range []string{"scene3d-review.json", "review-tone.wav"} {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// cameraFreeReviewSceneInProject copies the review fixture with the legacy
// camera-only record (no explicit framing) so job/cancel behavior can be
// exercised over MCP regardless of whether released 0.2.0 or candidate 0.3.0
// is installed.
func cameraFreeReviewSceneInProject(t *testing.T, root string) string {
	t.Helper()
	src := filepath.Join("..", "..", "fixtures", "human-motion", "scene3d-review.json")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["cameras"] = []any{map[string]any{"id": "cam-a"}}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "fixtures", "human-motion", "scene3d-review-camera-free.json")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// #132: MCP surfaces the same named camera-framing refusal as CLI and App:
// a camera-framed shot on released scene-player@0.2.0 fails dependency_missing
// naming the installed and required engines instead of rendering unchanged.
func TestScene3DReviewOverMCPRefusesCameraFramingOnReleasedRecipe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FACET_HOME", home)
	recipeDir := filepath.Join(home, "recipes", "scene-player@0.2.0", "scene-player")
	if err := os.MkdirAll(recipeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"scene-player","version":"0.2.0","props_schema":{"type":"object","properties":{"model":{"type":"string"},"clip":{"type":"string"}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.mjs"), []byte("export function renderFrame() { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := scene3dReviewFixtureProject(t)
	scene := filepath.Join(root, "fixtures", "human-motion", "scene3d-review.json")
	cs := connect(t, Options{Root: root}, nil)
	_, env := call(t, cs, "scene3d_review", map[string]any{
		"operation": "preview", "scene_path": scene, "project_dir": root,
		"cache_dir": filepath.Join(root, "review", "cache"),
		"output_path": filepath.Join(root, "review", "refused.mp4"),
	})
	if env.OK || env.Error == nil {
		t.Fatalf("camera framing over MCP on 0.2.0: %+v", env)
	}
	if env.Error.Code != "dependency_missing" ||
		env.Error.Details["installed_engine"] != "scene-player@0.2.0" ||
		env.Error.Details["required_engine"] != "scene-player@0.3.0" ||
		env.Error.Details["feature"] != "camera_framing" {
		t.Fatalf("MCP refusal = code %q details %#v", env.Error.Code, env.Error.Details)
	}
	if !strings.Contains(env.Error.Message, "scene-player@0.2.0") || !strings.Contains(env.Error.Message, "scene-player@0.3.0") {
		t.Fatalf("MCP refusal message = %q", env.Error.Message)
	}
	if _, err := os.Stat(filepath.Join(root, "review", "refused.mp4")); !os.IsNotExist(err) {
		t.Fatal("MCP refusal left an output file")
	}
}

// #132: the MCP route exposes the same review executor as CLI and App and
// confines every path it writes: the component/job cache_dir and the
// composed output_path. Inputs stay readable under the ordinary policy.
func TestScene3DReviewOverMCPInspectAndConfinement(t *testing.T) {
	root := scene3dReviewFixtureProject(t)
	scene := filepath.Join(root, "fixtures", "human-motion", "scene3d-review.json")
	cs := connect(t, Options{Root: root}, nil)

	// A valid in-root inspection passes and reports separately keyed
	// components for bakes, shot frames, overlay and sound.
	_, env := call(t, cs, "scene3d_review", map[string]any{
		"operation": "inspect", "scene_path": scene, "project_dir": root,
		"cache_dir": filepath.Join(root, "review", "cache"),
		"settings":  map[string]any{"width": 160, "height": 90},
	})
	if !env.OK {
		t.Fatalf("inspect over MCP: %+v", env)
	}
	var result map[string]any
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatal(err)
	}
	components, _ := result["components"].([]any)
	if len(components) != 7 {
		t.Fatalf("MCP inspect components = %d, want 7", len(components))
	}
	if result["all_hit"] != false || result["cache_misses"].(float64) != 7 {
		t.Fatalf("cold MCP inspect = hits %v misses %v all_hit %v", result["cache_hits"], result["cache_misses"], result["all_hit"])
	}

	// Every write destination outside the allowed root is refused before
	// the executor runs, including case variants of the declared fields.
	outside := t.TempDir()
	outsideCache := filepath.Join(outside, "cache")
	outsideOutput := filepath.Join(outside, "out.mp4")
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"external cache_dir", map[string]any{
			"operation": "inspect", "scene_path": scene, "project_dir": root,
			"cache_dir": outsideCache,
		}, "outside the allowed root"},
		{"external output_path", map[string]any{
			"operation": "preview", "scene_path": scene, "project_dir": root,
			"cache_dir":   filepath.Join(root, "review", "cache"),
			"output_path": outsideOutput,
		}, "outside the allowed root"},
		{"case-variant external cache_dir", map[string]any{
			"operation": "inspect", "scene_path": scene, "project_dir": root,
			"Cache_Dir": outsideCache,
		}, "outside the allowed root"},
		{"case-variant external output_path", map[string]any{
			"operation": "preview", "scene_path": scene, "project_dir": root,
			"cache_dir":   filepath.Join(root, "review", "cache"),
			"Output_Path": outsideOutput,
		}, "outside the allowed root"},
		{"conflicting cache_dir spellings", map[string]any{
			"operation": "inspect", "scene_path": scene, "project_dir": root,
			"cache_dir": filepath.Join(root, "review", "cache"), "Cache_Dir": outsideCache,
		}, "conflicting spellings of field cache_dir"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, env := call(t, cs, "scene3d_review", tc.args)
			if env.OK {
				t.Fatalf("outside-root write accepted: %+v", env)
			}
			if env.Error == nil || !strings.Contains(env.Error.Message, tc.want) {
				t.Fatalf("refusal = %+v, want message containing %q", env.Error, tc.want)
			}
		})
	}
	if _, err := os.Stat(outsideCache); !os.IsNotExist(err) {
		t.Fatal("refused cache_dir was created")
	}
	if _, err := os.Stat(outsideOutput); !os.IsNotExist(err) {
		t.Fatal("refused output_path was created")
	}

	// Relative in-root destinations resolve under the root. A pre-cancelled
	// job stops before rendering and preserves the existing output bytes.
	target := filepath.Join(root, "review", "out.mp4")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("last-good-output"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := scene3d.NewReviewCache(filepath.Join(root, "review", "cache"))
	if err := cache.RequestCancel("job-mcp"); err != nil {
		t.Fatal(err)
	}
	jobScene := cameraFreeReviewSceneInProject(t, root)
	_, env = call(t, cs, "scene3d_review", map[string]any{
		"operation": "frame_range", "scene_path": jobScene, "project_dir": root,
		"cache_dir": "review/cache", "output_path": "review/out.mp4",
		"job_id": "job-mcp", "from_frame": 0, "to_frame": 2, "chunk_size": 2,
		"settings": map[string]any{"width": 160, "height": 90},
	})
	if !env.OK {
		t.Fatalf("pre-cancelled frame_range over MCP: %+v", env)
	}
	result = map[string]any{}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result["cancelled"] != true || result["output_preserved"] != true {
		t.Fatalf("cancelled MCP job = %#v", result)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "last-good-output" {
		t.Fatalf("MCP cancel changed last good output: %q, %v", b, err)
	}
	jobPath := filepath.Join(root, "review", "cache", "jobs", "job-mcp.json")
	if _, err := os.Stat(jobPath); err != nil {
		t.Fatalf("relative cache_dir job state not written under root: %v", err)
	}
}
