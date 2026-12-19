package scene3d

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// #127 regression (review on fe90630): the fixture generator emitted
// the pre-take scene record, so regenerating the fixture stripped all
// four take selections — the asset digests still verified, but
// playback_ready flipped to false and the valid inspection control
// failed. This check regenerates the fixture in a temporary directory
// (never in the working tree) and pins what regeneration must
// preserve: the take selections, byte-identical scene output, and a
// verified, playback-ready inspection of the regenerated project.
func TestFixtureRegenerationPreservesTakesAndReadiness(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
		if err != nil {
			t.Skip("no python interpreter available for the fixture generator")
		}
	}
	root := t.TempDir()
	dst := filepath.Join(root, "fixtures", "human-motion")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	gen, err := os.ReadFile(filepath.Join(fixtureDir(), "generate.py"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "generate.py"), gen, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, filepath.Join(dst, "generate.py"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture generator failed: %v\n%s", err, out)
	}

	regenScene := filepath.Join(dst, "scene3d.json")
	regen, err := os.ReadFile(regenScene)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile(filepath.Join(fixtureDir(), "scene3d.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(regen) != string(committed) {
		t.Fatal("regenerated scene3d.json differs from the committed fixture; update the generator and the checked-in scene together")
	}

	scene, err := Parse(regen)
	if err != nil {
		t.Fatal(err)
	}
	wantTakes := map[string]string{
		"run-clip": "run", "plant-clip": "plant", "kick-clip": "kick", "partner-idle": "plant",
	}
	for _, c := range scene.Clips {
		if wantTakes[c.ID] != c.Take {
			t.Fatalf("clip %q take = %q, want %q — the generator dropped or changed a take selection", c.ID, c.Take, wantTakes[c.ID])
		}
	}

	report, err := InspectProject(regenScene, root)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Verified || !report.PlaybackReady {
		t.Fatalf("regenerated fixture: verified=%v playback_ready=%v, want both true", report.Verified, report.PlaybackReady)
	}
}
