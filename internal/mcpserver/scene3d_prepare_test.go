package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #127 / PR #170 retest pins: scene3d_prepare writes, so the MCP
// route must confine its destination like every other output —
// including the implied in-place write when out_path is omitted —
// and must never let the destination replace a referenced asset.
// Public fixture only; every refusal also asserts the external or
// aliased bytes are unchanged.

// prepareDraft writes a digest-blanked copy of the fixture scene
// record into the project at dir (relative to the fixture layout the
// project root expects) and returns its path.
func prepareDraft(t *testing.T, projectRoot string) string {
	t.Helper()
	scene, err := os.ReadFile(filepath.Join(projectRoot, "fixtures", "human-motion", "scene3d.json"))
	if err != nil {
		t.Fatal(err)
	}
	draft := string(scene)
	for _, sum := range []string{
		"40746ca6c8ebc6560137ca7a31e486df5f2faba0dd7ad31e113e91706ea3d0a8",
		"0c960100dce81c0aa0947acf1347b16d8a0a39713567eb226619b0d9c3e259e4",
		"13992b47976b4719a3b1751e6db3d26b2aba959b9e63a3d6ecd7e4de07660b74",
	} {
		draft = strings.Replace(draft, sum, "", 1)
	}
	path := filepath.Join(projectRoot, "fixtures", "human-motion", "draft.json")
	if err := os.WriteFile(path, []byte(draft), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScene3DPrepareOverMCPConfinesWrites(t *testing.T) {
	root := scene3dFixtureProject(t, false)
	external := scene3dFixtureProject(t, false)
	extDraft := prepareDraft(t, external)
	draftBefore, err := os.ReadFile(extDraft)
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, Options{Root: root}, nil)

	// Explicit destination outside the write root: refused, and
	// nothing is written there.
	extOut := filepath.Join(external, "fixtures", "human-motion", "prepared.json")
	_, env := call(t, cs, "scene3d_prepare", map[string]any{
		"draft_path": extDraft, "project_dir": external, "out_path": extOut,
	})
	if env.OK {
		t.Fatalf("explicit outside-root destination accepted: %+v", env)
	}
	if _, err := os.Stat(extOut); !os.IsNotExist(err) {
		t.Fatal("outside-root destination was written")
	}

	// Omitted destination with an external draft: the implied
	// in-place write is confined the same way; the external draft
	// is not implicitly overwritten.
	_, env = call(t, cs, "scene3d_prepare", map[string]any{
		"draft_path": extDraft, "project_dir": external,
	})
	if env.OK {
		t.Fatalf("implicit in-place write outside the root accepted: %+v", env)
	}
	after, err := os.ReadFile(extDraft)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(draftBefore) {
		t.Fatal("external draft was implicitly overwritten")
	}

	// The other spellings of "no destination given" — an explicitly
	// empty string and a JSON null — decode to the same in-place
	// default in the executor, so they are normalized to the draft
	// before confinement and refused identically (PR #170 retest,
	// comment 7870834938: both previously overwrote the external
	// draft and reported success).
	for _, tc := range []struct {
		name string
		out  any
	}{
		{"explicit empty out_path", ""},
		{"explicit null out_path", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, env := call(t, cs, "scene3d_prepare", map[string]any{
				"draft_path": extDraft, "project_dir": external, "out_path": tc.out,
			})
			if env.OK {
				t.Fatalf("%s: in-place write outside the root accepted: %+v", tc.name, env)
			}
			after, err := os.ReadFile(extDraft)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(draftBefore) {
				t.Fatalf("%s: external draft bytes changed", tc.name)
			}
		})
	}
}

func TestScene3DPrepareOverMCPRefusesAssetAlias(t *testing.T) {
	root := scene3dFixtureProject(t, false)
	draft := prepareDraft(t, root)
	hero := filepath.Join(root, "fixtures", "human-motion", "hero.gltf")
	before, err := os.ReadFile(hero)
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, Options{Root: root}, nil)
	_, env := call(t, cs, "scene3d_prepare", map[string]any{
		"draft_path": draft, "project_dir": root, "out_path": hero,
	})
	if env.OK {
		t.Fatalf("asset-alias destination accepted: %+v", env)
	}
	after, err := os.ReadFile(hero)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("referenced asset bytes changed")
	}
}

// In-place preparation inside the root stays valid under every
// spelling of "no destination given": the draft is prepared where
// it lives, and the result inspects clean.
func TestScene3DPrepareOverMCPInPlaceInRoot(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(map[string]any)
	}{
		{"absent", func(m map[string]any) {}},
		{"empty", func(m map[string]any) { m["out_path"] = "" }},
		{"null", func(m map[string]any) { m["out_path"] = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := scene3dFixtureProject(t, false)
			draft := prepareDraft(t, root)
			cs := connect(t, Options{Root: root}, nil)
			args := map[string]any{"draft_path": draft, "project_dir": root}
			tc.set(args)
			_, env := call(t, cs, "scene3d_prepare", args)
			if !env.OK {
				t.Fatalf("in-root in-place preparation (%s) refused: %+v", tc.name, env)
			}
			_, env = call(t, cs, "scene3d_inspect", map[string]any{
				"scene_path": draft, "project_dir": root,
			})
			if !env.OK {
				t.Fatalf("in-place prepared draft (%s) does not inspect: %+v", tc.name, env)
			}
		})
	}
}

func TestScene3DPrepareOverMCPInRootOutputInspects(t *testing.T) {
	root := scene3dFixtureProject(t, false)
	draft := prepareDraft(t, root)
	out := filepath.Join(root, "fixtures", "human-motion", "prepared.json")
	cs := connect(t, Options{Root: root}, nil)
	_, env := call(t, cs, "scene3d_prepare", map[string]any{
		"draft_path": draft, "project_dir": root, "out_path": out,
	})
	if !env.OK {
		t.Fatalf("in-root preparation refused: %+v", env)
	}
	// The published record inspects clean through the same server.
	_, env = call(t, cs, "scene3d_inspect", map[string]any{
		"scene_path": out, "project_dir": root,
	})
	if !env.OK {
		t.Fatalf("prepared record does not inspect: %+v", env)
	}
}
