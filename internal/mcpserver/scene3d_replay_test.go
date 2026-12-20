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

// facet #130 MCP confinement pins for scene3d_replay: stage_dir is an
// output and must stay inside the allowed root under every spelling,
// while recipe_dir is an input and may point at an installed pack
// anywhere the operator installed it. A corrupt asset refuses with its
// named field before any staging happens.

const mcpReplayPlayerSHA256 = "8f057616d610975e314003eb836c4a44ed8c78609a5de3821a3f4b04f3d4cba3"

func replayFixtureInRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "..", "fixtures", "portable-replay")
	dst := filepath.Join(root, "fixtures", "portable-replay")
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
	return root
}

func mcpInstalledPlayer(t *testing.T) string {
	t.Helper()
	installRoot := filepath.Join(t.TempDir(), "scene-player@0.2.0")
	recipeDir := filepath.Join(installRoot, "scene-player")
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
	receipt, _ := json.Marshal(map[string]any{
		"pack": "scene-player", "version": "0.2.0", "sha256": mcpReplayPlayerSHA256,
		"recipes": []string{"scene-player"},
	})
	if err := os.WriteFile(filepath.Join(installRoot, ".facet-recipe.json"), receipt, 0o644); err != nil {
		t.Fatal(err)
	}
	return recipeDir
}

func mcpSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable in this environment: %v", err)
	}
}

func mcpDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func editMCPPortableManifest(t *testing.T, dir string, edit func(map[string]any)) {
	t.Helper()
	path := filepath.Join(dir, "package.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	edit(manifest)
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScene3DReplayOverMCPConfinesStageDir(t *testing.T) {
	root := replayFixtureInRoot(t)
	external := t.TempDir()
	outsideStage := filepath.Join(external, "stage")
	recipeDir := mcpInstalledPlayer(t)
	pkg := filepath.Join(root, "fixtures", "portable-replay", "package.json")
	cs := connect(t, Options{Root: root}, nil)

	for _, key := range []string{"stage_dir", "Stage_Dir", "STAGE_DIR"} {
		_, env := call(t, cs, "scene3d_replay", map[string]any{
			"package_path": pkg, "recipe_dir": recipeDir, key: outsideStage,
		})
		if env.OK {
			t.Fatalf("%s outside root accepted: %+v", key, env)
		}
		if _, err := os.Stat(outsideStage); !os.IsNotExist(err) {
			t.Fatalf("%s outside root was written", key)
		}
	}

	// Input recipe_dir may live outside the root; output stage_dir inside
	// it succeeds and receives the verified bytes.
	inStage := filepath.Join(root, "stage")
	_, env := call(t, cs, "scene3d_replay", map[string]any{
		"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": inStage,
	})
	if !env.OK {
		t.Fatalf("in-root staging refused: %+v", env)
	}
	for _, name := range []string{"recipe.json", "assets/motion.glb", "assets/prop.glb"} {
		if _, err := os.Stat(filepath.Join(inStage, filepath.FromSlash(name))); err != nil {
			t.Fatalf("staged %s missing: %v", name, err)
		}
	}
}

func TestScene3DReplayOverMCPRefusesNestedSymlinkEscapesBeforeStage(t *testing.T) {
	stageAssert := func(t *testing.T, root, packagePath, externalDigest string) map[string]any {
		t.Helper()
		recipeDir := mcpInstalledPlayer(t)
		stage := filepath.Join(root, "stage")
		cs := connect(t, Options{Root: root}, nil)
		_, env := call(t, cs, "scene3d_replay", map[string]any{
			"package_path": packagePath, "recipe_dir": recipeDir, "stage_dir": stage,
		})
		if env.OK || env.Error == nil {
			t.Fatalf("symlink escape accepted: %+v", env)
		}
		if externalDigest != "" {
			if strings.Contains(env.Error.Message, externalDigest) {
				t.Fatalf("refusal leaked outside-file digest %s: %s", externalDigest, env.Error.Message)
			}
			if strings.Contains(env.Error.Message, "digest mismatch") {
				t.Fatalf("symlink escape was hashed instead of refused before hashing: %s", env.Error.Message)
			}
		}
		if _, err := os.Stat(stage); !os.IsNotExist(err) {
			t.Fatalf("symlink escape still produced stage_dir: %v", err)
		}
		return env.Error.Details
	}

	t.Run("package manifest symlink", func(t *testing.T) {
		root := replayFixtureInRoot(t)
		outside := filepath.Join(t.TempDir(), "package.json")
		fixtureDir := filepath.Join(root, "fixtures", "portable-replay")
		data, err := os.ReadFile(filepath.Join(fixtureDir, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outside, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(fixtureDir, "package.json")); err != nil {
			t.Fatal(err)
		}
		mcpSymlinkOrSkip(t, outside, filepath.Join(fixtureDir, "package.json"))
		details := stageAssert(t, root, filepath.Join(fixtureDir, "package.json"), "")
		if details["field"] != "package_path" {
			t.Fatalf("refusal field = %v, want package_path", details["field"])
		}
	})

	t.Run("scene record symlink", func(t *testing.T) {
		root := replayFixtureInRoot(t)
		fixtureDir := filepath.Join(root, "fixtures", "portable-replay")
		outside := filepath.Join(t.TempDir(), "outside-scene.json")
		body := []byte("synthetic outside-root scene bytes\n")
		if err := os.WriteFile(outside, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(fixtureDir, "scene3d.json")); err != nil {
			t.Fatal(err)
		}
		mcpSymlinkOrSkip(t, outside, filepath.Join(fixtureDir, "scene3d.json"))
		details := stageAssert(t, root, filepath.Join(fixtureDir, "package.json"), mcpDigest(body))
		if details["field"] != "scene_path" {
			t.Fatalf("refusal field = %v, want scene_path", details["field"])
		}
	})

	t.Run("nested asset directory symlink", func(t *testing.T) {
		root := replayFixtureInRoot(t)
		fixtureDir := filepath.Join(root, "fixtures", "portable-replay")
		outsideDir := t.TempDir()
		body := []byte("synthetic outside-root asset bytes\n")
		if err := os.WriteFile(filepath.Join(outsideDir, "motion.glb"), body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(fixtureDir, "assets")); err != nil {
			t.Fatal(err)
		}
		mcpSymlinkOrSkip(t, outsideDir, filepath.Join(fixtureDir, "assets"))
		details := stageAssert(t, root, filepath.Join(fixtureDir, "package.json"), mcpDigest(body))
		if details["field"] != "assets[0].path" {
			t.Fatalf("refusal field = %v, want assets[0].path", details["field"])
		}
	})

	t.Run("nested tool receipt symlink", func(t *testing.T) {
		root := replayFixtureInRoot(t)
		fixtureDir := filepath.Join(root, "fixtures", "portable-replay")
		outsideDir := t.TempDir()
		body := []byte("synthetic outside-root receipt bytes\n")
		if err := os.WriteFile(filepath.Join(outsideDir, "input.bin"), body, 0o644); err != nil {
			t.Fatal(err)
		}
		mcpSymlinkOrSkip(t, outsideDir, filepath.Join(fixtureDir, "receipts"))
		editMCPPortableManifest(t, fixtureDir, func(m map[string]any) {
			in := m["tool_receipts"].([]any)[0].(map[string]any)["inputs"].([]any)[0].(map[string]any)
			in["path"] = "receipts/input.bin"
			in["sha256"] = strings.Repeat("f", 64)
		})
		details := stageAssert(t, root, filepath.Join(fixtureDir, "package.json"), mcpDigest(body))
		if details["field"] != "tool_receipts[0].inputs[0].path" {
			t.Fatalf("refusal field = %v, want tool_receipts[0].inputs[0].path", details["field"])
		}
	})
}

func TestScene3DReplayOverMCPRefusesCorruptAssetBeforeStage(t *testing.T) {
	root := replayFixtureInRoot(t)
	motion := filepath.Join(root, "fixtures", "portable-replay", "assets", "motion.glb")
	body, err := os.ReadFile(motion)
	if err != nil {
		t.Fatal(err)
	}
	body[len(body)/2] ^= 0xff
	if err := os.WriteFile(motion, body, 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "fixtures", "portable-replay", "package.json")
	cs := connect(t, Options{Root: root}, nil)

	// Verification-only call still refuses with the named field.
	_, env := call(t, cs, "scene3d_replay", map[string]any{"package_path": pkg})
	if env.OK || env.Error == nil {
		t.Fatalf("corrupt asset accepted: %+v", env)
	}
	if env.Error.Details["field"] != "assets[0].sha256" {
		t.Fatalf("refusal field = %v, want assets[0].sha256", env.Error.Details["field"])
	}
	if !strings.Contains(env.Error.Message, "digest mismatch") {
		t.Fatalf("refusal message = %q", env.Error.Message)
	}

	recipeDir := mcpInstalledPlayer(t)
	stage := filepath.Join(root, "stage")
	_, env = call(t, cs, "scene3d_replay", map[string]any{
		"package_path": pkg, "recipe_dir": recipeDir, "stage_dir": stage,
	})
	if env.OK || env.Error == nil || env.Error.Details["field"] != "assets[0].sha256" {
		t.Fatalf("corrupt asset staging refusal = %+v", env)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatal("corrupt asset produced a stage directory")
	}
}
