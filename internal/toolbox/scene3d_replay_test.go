package toolbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func replaySymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable in this environment: %v", err)
	}
}

// scene3d_replay tests (facet #130): verification is pure and a corrupt
// asset refuses before any staging directory or renderer exists; staging
// copies only the installed, receipt-verified native player and the bytes
// whose digests were just verified.

const fixturePlayerSHA256 = "8f057616d610975e314003eb836c4a44ed8c78609a5de3821a3f4b04f3d4cba3"

func portableReplayFixture(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "fixtures", "portable-replay"))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func copyPortableReplayFixture(t *testing.T) string {
	t.Helper()
	src := portableReplayFixture(t)
	dst := t.TempDir()
	for _, name := range []string{"package.json", "scene3d.json", "assets/motion.glb", "assets/prop.glb"} {
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		full := filepath.Join(dst, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// fakeInstalledPlayer lays out an installed pack directory exactly as
// recipes.Install does: <root>/scene-player/<recipe files> beside
// <root>/.facet-recipe.json.
func fakeInstalledPlayer(t *testing.T) (root, recipeDir string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "scene-player@0.2.0")
	recipeDir = filepath.Join(root, "scene-player")
	if err := os.MkdirAll(recipeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"scene-player","pack":"scene-player","version":"0.2.0","contract":"canvas-frame","entry":"recipe.mjs","license":"MIT","title":"Scene Player","summary":"test","attribution":"test","schema_version":1}`
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.mjs"), []byte("export const meta = {};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recipeDir, "player-core.mjs"), []byte("export const marker = 'player-core';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	receipt := map[string]any{
		"pack": "scene-player", "version": "0.2.0", "sha256": fixturePlayerSHA256,
		"recipes": []string{"scene-player"}, "archive": "archive.zip", "size_bytes": 1,
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".facet-recipe.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root, recipeDir
}

func replayRequest(t *testing.T, tool string, request map[string]any) Envelope {
	t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return RunContext(context.Background(), tool, data)
}

func TestScene3DReplayStagesInstalledPlayerAfterVerification(t *testing.T) {
	_, recipeDir := fakeInstalledPlayer(t)
	stageDir := filepath.Join(t.TempDir(), "stage")
	env := replayRequest(t, "scene3d_replay", map[string]any{
		"package_path": filepath.Join(portableReplayFixture(t), "package.json"),
		"recipe_dir":   recipeDir,
		"stage_dir":    stageDir,
	})
	if !env.OK {
		t.Fatalf("replay failed: %+v", env.Error)
	}
	assertResultConforms(t, "scene3d_replay", env.Result)
	result := env.Result.(map[string]any)
	if result["staged"] != true || result["verified"] != true || result["replay_deterministic"] != true {
		t.Fatalf("result flags = %+v", result)
	}
	if result["stage_dir"] != stageDir || result["recipe_dir"] != stageDir {
		t.Fatalf("stage dir = %v / %v, want %s", result["stage_dir"], result["recipe_dir"], stageDir)
	}
	// The staged recipe carries the installed player files and the exact
	// verified asset bytes, and no verification receipt from the pack root.
	for _, name := range []string{"recipe.json", "recipe.mjs", "player-core.mjs", "assets/motion.glb", "assets/prop.glb"} {
		if _, err := os.Stat(filepath.Join(stageDir, filepath.FromSlash(name))); err != nil {
			t.Errorf("staged %s missing: %v", name, err)
		}
	}
	for _, name := range []string{"assets/motion.glb", "assets/prop.glb"} {
		got, err := os.ReadFile(filepath.Join(stageDir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(portableReplayFixture(t), filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("staged %s bytes differ from verified fixture", name)
		}
	}
	renders := result["renders"].([]any)
	if len(renders) != 2 {
		t.Fatalf("renders = %d, want 2", len(renders))
	}
	motion := renders[0].(map[string]any)
	if motion["kind"] != "clip" || motion["model"] != "assets/motion.glb" {
		t.Fatalf("motion render = %+v", motion)
	}
	motionProps := motion["props"].(map[string]any)
	if motionProps["clip"] != "kick" || motionProps["scale"] != "preserve" || motionProps["look"] != "cyan-grid" {
		t.Fatalf("motion props = %+v", motionProps)
	}
	prop := renders[1].(map[string]any)
	if prop["kind"] != "prop" || prop["model"] != "assets/prop.glb" {
		t.Fatalf("prop render = %+v", prop)
	}
	propProps := prop["props"].(map[string]any)
	if _, hasClip := propProps["clip"]; hasClip {
		t.Fatalf("rigid prop render must not declare a clip: %+v", propProps)
	}
	if propProps["scale"] != "preserve" || propProps["look"] != "neutral" {
		t.Fatalf("prop props = %+v", propProps)
	}
}

func TestScene3DReplayRefusesRecipeSymlinkEscapesBeforeStaging(t *testing.T) {
	pkg := filepath.Join(portableReplayFixture(t), "package.json")

	// A symlink anywhere in the installed recipe tree must not stage
	// outside bytes. Each case uses only a disposable synthetic file.
	t.Run("recipe manifest symlink", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		outside := filepath.Join(t.TempDir(), "recipe.json")
		body, err := os.ReadFile(filepath.Join(recipeDir, "recipe.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outside, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(recipeDir, "recipe.json")); err != nil {
			t.Fatal(err)
		}
		replaySymlinkOrSkip(t, outside, filepath.Join(recipeDir, "recipe.json"))
		parent := t.TempDir()
		stageDir := filepath.Join(parent, "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error == nil {
			t.Fatalf("recipe.json symlink accepted: %+v", env)
		}
		if !strings.Contains(env.Error.Message, "escapes") {
			t.Fatalf("refusal does not name the escape: %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("recipe.json symlink still staged")
		}
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 0 {
			t.Fatalf("recipe.json symlink left staging debris: %v %v", entries, err)
		}
	})

	t.Run("recipe entry symlink", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		outside := filepath.Join(t.TempDir(), "outside-entry.mjs")
		if err := os.WriteFile(outside, []byte("export const outside = true;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(recipeDir, "recipe.mjs")); err != nil {
			t.Fatal(err)
		}
		replaySymlinkOrSkip(t, outside, filepath.Join(recipeDir, "recipe.mjs"))
		stageDir := filepath.Join(t.TempDir(), "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error == nil || env.Error.Details["field"] != "references.player.ref" {
			t.Fatalf("recipe entry symlink refusal = %+v", env.Error)
		}
		if !strings.Contains(env.Error.Message, "escapes") {
			t.Fatalf("refusal does not name the escape: %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("recipe entry symlink still staged")
		}
	})

	t.Run("recipe entry traversal", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		outside := filepath.Join(t.TempDir(), "outside-entry.mjs")
		if err := os.WriteFile(outside, []byte("export const outside = true;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		manifestPath := filepath.Join(recipeDir, "recipe.json")
		body, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifestPath, []byte(strings.Replace(string(body), `"recipe.mjs"`, `"../../../../../`+strings.TrimPrefix(filepath.ToSlash(outside), "/")+`"`, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		stageDir := filepath.Join(t.TempDir(), "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error == nil || env.Error.Details["field"] != "references.player.ref" {
			t.Fatalf("recipe entry traversal refusal = %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("recipe entry traversal still staged")
		}
	})

	t.Run("pack receipt symlink", func(t *testing.T) {
		root, recipeDir := fakeInstalledPlayer(t)
		outside := filepath.Join(t.TempDir(), ".facet-recipe.json")
		body, err := os.ReadFile(filepath.Join(root, ".facet-recipe.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outside, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, ".facet-recipe.json")); err != nil {
			t.Fatal(err)
		}
		replaySymlinkOrSkip(t, outside, filepath.Join(root, ".facet-recipe.json"))
		stageDir := filepath.Join(t.TempDir(), "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error == nil || env.Error.Details["field"] != "references.player.sha256" {
			t.Fatalf("receipt symlink refusal = %+v", env.Error)
		}
		if !strings.Contains(env.Error.Message, "escapes") {
			t.Fatalf("refusal does not name the escape: %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("receipt symlink still staged")
		}
	})

	t.Run("recipe tree file symlink", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		outside := filepath.Join(t.TempDir(), "outside-player-core.mjs")
		if err := os.WriteFile(outside, []byte("export const marker = 'outside-recipe-marker';\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(recipeDir, "player-core.mjs")); err != nil {
			t.Fatal(err)
		}
		replaySymlinkOrSkip(t, outside, filepath.Join(recipeDir, "player-core.mjs"))
		parent := t.TempDir()
		stageDir := filepath.Join(parent, "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error == nil {
			t.Fatalf("recipe tree symlink accepted: %+v", env)
		}
		if !strings.Contains(env.Error.Message, "escapes recipe_dir") {
			t.Fatalf("refusal does not name the recipe escape: %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("recipe tree symlink still staged")
		}
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 0 {
			t.Fatalf("recipe tree symlink left staging debris: %v %v", entries, err)
		}
	})
}

func TestScene3DReplayNoStageWritesNothing(t *testing.T) {
	pkg := filepath.Join(portableReplayFixture(t), "package.json")
	work := t.TempDir()
	t.Chdir(work)
	// A wrong explicit project_dir refuses rather than silently falling
	// back to the manifest directory.
	bad := replayRequest(t, "scene3d_replay", map[string]any{
		"package_path": pkg,
		"project_dir":  filepath.Join(work, "missing"),
	})
	if bad.OK {
		t.Fatal("wrong explicit project_dir accepted")
	}
	env := replayRequest(t, "scene3d_replay", map[string]any{
		"package_path": pkg,
	})
	if !env.OK {
		t.Fatalf("replay failed: %+v", env.Error)
	}
	result := env.Result.(map[string]any)
	if result["staged"] != false || result["stage_dir"] != "" || result["recipe_dir"] != "" {
		t.Fatalf("unstaged result = %+v", result)
	}
	entries, err := os.ReadDir(work)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unstaged replay wrote files: %v %v", entries, err)
	}
}

func TestScene3DReplayRefusesCorruptAssetBeforeStaging(t *testing.T) {
	dir := copyPortableReplayFixture(t)
	motion := filepath.Join(dir, "assets", "motion.glb")
	body, err := os.ReadFile(motion)
	if err != nil {
		t.Fatal(err)
	}
	body[len(body)/2] ^= 0xff
	if err := os.WriteFile(motion, body, 0o644); err != nil {
		t.Fatal(err)
	}
	_, recipeDir := fakeInstalledPlayer(t)
	parent := t.TempDir()
	stageDir := filepath.Join(parent, "stage")
	env := replayRequest(t, "scene3d_replay", map[string]any{
		"package_path": filepath.Join(dir, "package.json"),
		"recipe_dir":   recipeDir,
		"stage_dir":    stageDir,
	})
	if env.OK {
		t.Fatal("corrupt asset package replayed")
	}
	if env.Error == nil || env.Error.Details["field"] != "assets[0].sha256" {
		t.Fatalf("refusal = %+v, want field assets[0].sha256", env.Error)
	}
	if !strings.Contains(env.Error.Message, "digest mismatch") {
		t.Fatalf("refusal message does not explain corruption: %s", env.Error.Message)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("corrupt asset still produced stage_dir: %v", err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatalf("corrupt asset left staging debris: %v %v", entries, err)
	}
}

func TestScene3DReplayRefusesInvalidStagingRequests(t *testing.T) {
	_, recipeDir := fakeInstalledPlayer(t)
	pkg := filepath.Join(portableReplayFixture(t), "package.json")
	for _, tc := range []struct {
		name string
		req  map[string]any
		code string
	}{
		{"stage without recipe", map[string]any{"package_path": pkg, "stage_dir": filepath.Join(t.TempDir(), "s")}, "invalid_request"},
		{"recipe without stage", map[string]any{"package_path": pkg, "recipe_dir": recipeDir}, "invalid_request"},
		{"missing package", map[string]any{"package_path": filepath.Join(t.TempDir(), "none.json")}, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := replayRequest(t, "scene3d_replay", tc.req)
			if env.OK || env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("request accepted or wrong code: %+v", env)
			}
		})
	}
}

func TestScene3DReplayRefusesUnverifiedOrMismatchedPlayer(t *testing.T) {
	pkg := filepath.Join(portableReplayFixture(t), "package.json")

	t.Run("missing receipt", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		if err := os.Remove(filepath.Join(filepath.Dir(recipeDir), ".facet-recipe.json")); err != nil {
			t.Fatal(err)
		}
		stageDir := filepath.Join(t.TempDir(), "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error.Details["field"] != "references.player.sha256" {
			t.Fatalf("missing receipt refusal = %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("missing receipt still staged")
		}
	})

	t.Run("wrong receipt digest", func(t *testing.T) {
		root, recipeDir := fakeInstalledPlayer(t)
		data, err := os.ReadFile(filepath.Join(root, ".facet-recipe.json"))
		if err != nil {
			t.Fatal(err)
		}
		data = []byte(strings.Replace(string(data), fixturePlayerSHA256, strings.Repeat("c", 64), 1))
		if err := os.WriteFile(filepath.Join(root, ".facet-recipe.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		stageDir := filepath.Join(t.TempDir(), "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error.Details["field"] != "references.player.sha256" {
			t.Fatalf("wrong receipt refusal = %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("wrong receipt still staged")
		}
	})

	t.Run("wrong recipe version", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		data, err := os.ReadFile(filepath.Join(recipeDir, "recipe.json"))
		if err != nil {
			t.Fatal(err)
		}
		data = []byte(strings.Replace(string(data), `"version":"0.2.0"`, `"version":"0.3.0"`, 1))
		if err := os.WriteFile(filepath.Join(recipeDir, "recipe.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		stageDir := filepath.Join(t.TempDir(), "stage")
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error.Details["field"] != "references.player.version" {
			t.Fatalf("wrong version refusal = %+v", env.Error)
		}
		if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
			t.Fatal("wrong version still staged")
		}
	})

	t.Run("existing stage_dir", func(t *testing.T) {
		_, recipeDir := fakeInstalledPlayer(t)
		stageDir := filepath.Join(t.TempDir(), "stage")
		if err := os.MkdirAll(stageDir, 0o755); err != nil {
			t.Fatal(err)
		}
		env := replayRequest(t, "scene3d_replay", map[string]any{"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stageDir})
		if env.OK || env.Error.Details["field"] != "stage_dir" {
			t.Fatalf("existing stage_dir refusal = %+v", env.Error)
		}
	})
}
