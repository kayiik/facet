package scene3d

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #127: Parse validates with no bytes, so a correctly formatted but
// wrong digest passes it. InspectProject must refuse that record — and
// a record whose asset bytes were tampered with — at the same field
// path TestRejectionsCarryFieldPaths pins for Validate with bytes:
// assets[0].sha256. The valid fixture control passes.

func copyFixtureProject(t *testing.T) string {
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
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestInspectProjectValidControlPasses(t *testing.T) {
	root := copyFixtureProject(t)
	scenePath := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
	report, err := InspectProject(scenePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Verified || len(report.Assets) != 3 {
		t.Fatalf("report = %+v", report)
	}
	for _, a := range report.Assets {
		if !a.Verified || a.SizeBytes == 0 {
			t.Fatalf("asset not verified: %+v", a)
		}
	}
	// The embedded clip was parsed, not just digest-checked.
	found := false
	for _, c := range report.Clips {
		if c.ID == "kick-clip" {
			found = true
			for _, name := range c.MotionClips {
				if name == "kick" {
					goto kickFound
				}
			}
			t.Fatalf("kick clip motion clips = %v, want kick among them", c.MotionClips)
		kickFound:
		}
	}
	if !found {
		t.Fatal("kick-clip missing from report")
	}
}

func TestInspectProjectRefusesTamperedAssetBytes(t *testing.T) {
	root := copyFixtureProject(t)
	hero := filepath.Join(root, "fixtures", "human-motion", "hero.gltf")
	b, err := os.ReadFile(hero)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hero, append(b, 'x'), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = InspectProject(filepath.Join(root, "fixtures", "human-motion", "scene3d.json"), root)
	if err == nil || !strings.HasPrefix(err.Error(), "assets[0].sha256:") {
		t.Fatalf("want digest mismatch at assets[0].sha256, got %v", err)
	}
}

func TestInspectProjectRefusesWrongButWellFormedDigest(t *testing.T) {
	root := copyFixtureProject(t)
	scenePath := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
	b, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(b),
		"40746ca6c8ebc6560137ca7a31e486df5f2faba0dd7ad31e113e91706ea3d0a8",
		digest("different"), 1)
	if tampered == string(b) {
		t.Fatal("fixture digest not found to tamper")
	}
	// The shortcut: Parse alone accepts this record.
	if _, err := Parse([]byte(tampered)); err != nil {
		t.Fatalf("Parse should accept the well-formed record structurally, got %v", err)
	}
	if err := os.WriteFile(scenePath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = InspectProject(scenePath, root)
	if err == nil || !strings.HasPrefix(err.Error(), "assets[0].sha256:") {
		t.Fatalf("want digest mismatch at assets[0].sha256, got %v", err)
	}
}

func TestInspectProjectRefusesMissingAssetBytes(t *testing.T) {
	root := copyFixtureProject(t)
	if err := os.Remove(filepath.Join(root, "fixtures", "human-motion", "hero.gltf")); err != nil {
		t.Fatal(err)
	}
	_, err := InspectProject(filepath.Join(root, "fixtures", "human-motion", "scene3d.json"), root)
	if err == nil || !strings.HasPrefix(err.Error(), "assets[0].path:") {
		t.Fatalf("want missing-bytes refusal at assets[0].path, got %v", err)
	}
}
