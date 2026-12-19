package scene3d

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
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

// retimePartnerPlantTake07 rewrites the partner fixture's plant take
// so its last key time is the float32 nearest 0.7s — the boundary
// case from the timing retest on c6e531f: the stored endpoint is
// 0.699999988079071 while 21 frames at 30 fps is the float64 quotient
// 21/30, slightly above 0.7. The scene digest is refreshed, so only
// the duration comparison can accept or refuse the result.
func retimePartnerPlantTake07(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "fixtures", "human-motion")
	partner := filepath.Join(dir, "partner.gltf")
	raw, err := os.ReadFile(partner)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	buffers := doc["buffers"].([]any)
	uri := buffers[0].(map[string]any)["uri"].(string)
	comma := strings.Index(uri, ",")
	bin, err := base64.StdEncoding.DecodeString(uri[comma+1:])
	if err != nil {
		t.Fatal(err)
	}
	accessors := doc["accessors"].([]any)
	views := doc["bufferViews"].([]any)
	edited := map[int]bool{}
	for _, a := range doc["animations"].([]any) {
		anim := a.(map[string]any)
		if anim["name"] != "plant" {
			continue
		}
		for _, s := range anim["samplers"].([]any) {
			idx := int(s.(map[string]any)["input"].(float64))
			if edited[idx] {
				continue
			}
			edited[idx] = true
			acc := accessors[idx].(map[string]any)
			bv := views[int(acc["bufferView"].(float64))].(map[string]any)
			num := func(m map[string]any, k string) int {
				if v, ok := m[k].(float64); ok {
					return int(v)
				}
				return 0
			}
			base := num(bv, "byteOffset") + num(acc, "byteOffset")
			count := int(acc["count"].(float64))
			// Last key time -> float32(0.7); accessor max follows.
			binary.LittleEndian.PutUint32(bin[base+(count-1)*4:], math.Float32bits(0.7))
			acc["max"] = []any{float64(float32(0.7))}
		}
	}
	if len(edited) == 0 {
		t.Fatal("plant take input accessors not found")
	}
	buffers[0].(map[string]any)["uri"] = uri[:comma+1] + base64.StdEncoding.EncodeToString(bin)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partner, out, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	scenePath := filepath.Join(dir, "scene3d.json")
	sb, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	refreshed := strings.Replace(string(sb),
		"0c960100dce81c0aa0947acf1347b16d8a0a39713567eb226619b0d9c3e259e4",
		hex.EncodeToString(sum[:]), 1)
	if refreshed == string(sb) {
		t.Fatal("partner digest not found to refresh")
	}
	if err := os.WriteFile(scenePath, []byte(refreshed), 0o644); err != nil {
		t.Fatal(err)
	}
	return scenePath
}

func setPartnerIdle(t *testing.T, scenePath, old, new string) {
	t.Helper()
	b, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), old, new, 1)
	if edited == string(b) {
		t.Fatalf("partner-idle span %q not found", old)
	}
	if err := os.WriteFile(scenePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Boundary controls for the shared precision-aware comparison: a
// float32 0.7s take at 30 fps accepts exactly 21 frames and rejects
// 22, on both duration-check paths.
func TestInspectProjectFloat32TakeBoundaryCanvasSpan(t *testing.T) {
	const span = `"start_frame": 0,
      "end_frame": 15`
	for _, tc := range []struct {
		end     string
		wantErr bool
	}{
		{`"start_frame": 0,
      "end_frame": 21`, false},
		{`"start_frame": 0,
      "end_frame": 22`, true},
	} {
		root := copyFixtureProject(t)
		scenePath := retimePartnerPlantTake07(t, root)
		setPartnerIdle(t, scenePath, span, tc.end)
		report, err := InspectProject(scenePath, root)
		if tc.wantErr {
			if err == nil || !strings.HasPrefix(err.Error(), "clips[3].end_frame:") {
				t.Fatalf("end %s: want canvas-span refusal at clips[3].end_frame, got %v", tc.end, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("end %s: exact float32 fit must be accepted, got %v", tc.end, err)
		}
		if !report.PlaybackReady {
			t.Fatalf("end %s: report not playback ready: %+v", tc.end, report.Clips)
		}
	}
}

func TestInspectProjectFloat32TakeBoundarySourceInterval(t *testing.T) {
	for _, tc := range []struct {
		srcEnd  int
		wantErr bool
	}{
		{21, false},
		{22, true},
	} {
		root := copyFixtureProject(t)
		scenePath := retimePartnerPlantTake07(t, root)
		setPartnerIdle(t, scenePath, `"asset_id": "partner-rig",
      "take": "plant",`,
			`"asset_id": "partner-rig",
      "take": "plant", "source_start_frame": 0, "source_end_frame": `+strconv.Itoa(tc.srcEnd)+`,`)
		_, err := InspectProject(scenePath, root)
		if tc.wantErr {
			if err == nil || !strings.HasPrefix(err.Error(), "clips[3].source_end_frame:") {
				t.Fatalf("source end %d: want refusal at clips[3].source_end_frame, got %v", tc.srcEnd, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("source end %d: exact float32 fit must be accepted, got %v", tc.srcEnd, err)
		}
	}
}
