package scene3d

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	// Byte verification and playback readiness are separate claims;
	// the fixture selects an existing take for every clip, so both hold.
	if !report.PlaybackReady {
		t.Fatalf("report not playback ready: %+v", report.Clips)
	}
	for _, a := range report.Assets {
		if !a.Verified || a.SizeBytes == 0 {
			t.Fatalf("asset not verified: %+v", a)
		}
	}
	// The selected take's duration is reported, not the longest take
	// in the asset: run is 0.8s while kick (also in hero.gltf) is 1.0s.
	for _, c := range report.Clips {
		if c.ID == "run-clip" {
			if c.Take != "run" || c.MotionDurationSeconds < 0.79 || c.MotionDurationSeconds > 0.81 {
				t.Fatalf("run-clip = %+v, want take run at 0.8s", c)
			}
			if !c.PlaybackReady {
				t.Fatalf("run-clip not playback ready: %+v", c)
			}
		}
	}
	// partner-idle: span aligned with its take — 15 frames at 30 fps
	// is exactly the 0.5s plant take, so it is playback-ready with no
	// source interval and no implicit loop or hold.
	for _, c := range report.Clips {
		if c.ID == "partner-idle" {
			if c.Take != "plant" || !c.PlaybackReady || c.EndFrame-c.StartFrame != 15 || c.MotionDurationSeconds < 0.49 || c.MotionDurationSeconds > 0.51 {
				t.Fatalf("partner-idle = %+v, want plant take, 15-frame span, ready", c)
			}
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

// Playback validation is separate from byte verification: an asset
// whose animations were removed still verifies byte-for-byte once the
// scene digest is refreshed, but a clip that plays motion from it
// cannot be played. InspectProject must refuse it — the control the
// independent review ran on the earlier head, where both routes
// reported verified:true for a hero with zero takes.
func TestInspectProjectRefusesAssetWithNoAnimations(t *testing.T) {
	root := copyFixtureProject(t)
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
	// Refresh the scene digest so byte verification passes on the
	// stripped bytes: only playback validation can refuse this.
	sum := sha256.Sum256(stripped)
	scenePath := filepath.Join(dir, "scene3d.json")
	sb, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	refreshed := strings.Replace(string(sb),
		"40746ca6c8ebc6560137ca7a31e486df5f2faba0dd7ad31e113e91706ea3d0a8",
		hex.EncodeToString(sum[:]), 1)
	if refreshed == string(sb) {
		t.Fatal("fixture digest not found to refresh")
	}
	if err := os.WriteFile(scenePath, []byte(refreshed), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = InspectProject(scenePath, root)
	if err == nil || !strings.HasPrefix(err.Error(), "clips[0].asset_id:") || !strings.Contains(err.Error(), "no animations") {
		t.Fatalf("want no-animations refusal at clips[0].asset_id, got %v", err)
	}
}

// A selected take that is not in the asset is refused at clips[i].take.
// The take is the scene record's explicit selection; nothing is
// guessed from the clip ID (kick-clip selecting a missing take must
// fail even though a "kick" animation exists).
func TestInspectProjectRefusesMissingSelectedTake(t *testing.T) {
	root := copyFixtureProject(t)
	scenePath := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
	b, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), `"take": "kick"`, `"take": "somersault"`, 1)
	if edited == string(b) {
		t.Fatal("fixture take not found to edit")
	}
	if err := os.WriteFile(scenePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = InspectProject(scenePath, root)
	if err == nil || !strings.HasPrefix(err.Error(), "clips[2].take:") || !strings.Contains(err.Error(), `"somersault"`) {
		t.Fatalf("want missing-take refusal at clips[2].take, got %v", err)
	}
}

// The declared source interval is validated against the selected take:
// run is 0.8s, so source frames [0, 45) at the delivery 30 fps (1.5s)
// overrun it and are refused.
func TestInspectProjectRefusesSourceIntervalBeyondSelectedTake(t *testing.T) {
	root := copyFixtureProject(t)
	scenePath := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
	b, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), `"take": "run",`,
		`"take": "run", "source_start_frame": 0, "source_end_frame": 45,`, 1)
	if edited == string(b) {
		t.Fatal("fixture take not found to edit")
	}
	if err := os.WriteFile(scenePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = InspectProject(scenePath, root)
	if err == nil || !strings.HasPrefix(err.Error(), "clips[0].source_end_frame:") {
		t.Fatalf("want source-interval refusal at clips[0].source_end_frame, got %v", err)
	}
}

// A clip with no selected take is byte-verified but not
// playback-ready, and no duration is guessed for it from the asset's
// longest take.
func TestInspectProjectUnselectedTakeIsVerifiedButNotPlaybackReady(t *testing.T) {
	root := copyFixtureProject(t)
	scenePath := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
	b, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), "      \"take\": \"kick\",\n", "", 1)
	if edited == string(b) {
		t.Fatal("fixture take not found to remove")
	}
	if err := os.WriteFile(scenePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := InspectProject(scenePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Verified {
		t.Fatal("bytes still verify; Verified must stay true")
	}
	if report.PlaybackReady {
		t.Fatal("unselected take must not be playback ready")
	}
	for _, c := range report.Clips {
		if c.ID == "kick-clip" {
			if c.PlaybackReady || c.MotionDurationSeconds != 0 {
				t.Fatalf("kick-clip = %+v, want not ready and no guessed duration", c)
			}
		}
	}
}

// Duration mapping, pinned (review observation on fe90630): without a
// source interval a clip plays its take from the start for the clip's
// canvas span, so a span longer than the take — with no implicit loop
// or hold — is refused. partner-idle was exactly this case (69 frames
// at 30 fps against a 0.5s plant take); its fixture span is now 15
// frames, matching the take, and the valid control above covers it.
func TestInspectProjectRefusesCanvasSpanBeyondTakeWithoutSourceInterval(t *testing.T) {
	root := copyFixtureProject(t)
	scenePath := filepath.Join(root, "fixtures", "human-motion", "scene3d.json")
	b, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	// kick-clip canvas span 39..100 = 61 frames = 2.03s > kick 1.0s.
	edited := strings.Replace(string(b), `"take": "kick",
      "start_frame": 39,
      "end_frame": 69`, `"take": "kick",
      "start_frame": 39,
      "end_frame": 100`, 1)
	if edited == string(b) {
		t.Fatal("fixture kick-clip span not found to extend")
	}
	if err := os.WriteFile(scenePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = InspectProject(scenePath, root)
	if err == nil || !strings.HasPrefix(err.Error(), "clips[2].end_frame:") || !strings.Contains(err.Error(), "no implicit loop or hold") {
		t.Fatalf("want canvas-span refusal at clips[2].end_frame, got %v", err)
	}
}
