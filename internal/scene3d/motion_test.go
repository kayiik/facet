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
	"strings"
	"testing"
)

// #126 motion bake: BoneDry 0.2.0 retarget of the prepared #121 kick,
// imported and inspected. Author MuseD, reviewer MuseX.

var coreBones = []string{
	"hips", "spine", "chest", "head",
	"upperArm_L", "forearm_L", "upperArm_R", "forearm_R",
	"thigh_L", "shin_L", "foot_L", "thigh_R", "shin_R", "foot_R",
}

func loadMotion(t *testing.T, path string) *Motion {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseMotion(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func kickOptions(groundY float64) InspectOptions {
	return InspectOptions{
		ExpectedDuration: 1.0,
		ExpectedBones:    coreBones,
		ContactJoint:     "foot_L",
		ContactStart:     0,
		ContactEnd:       1.0,
		GroundY:          groundY,
		Tolerance:        0.02,
		Samples:          31,
	}
}

func TestMotionBakeCompare(t *testing.T) {
	prepared := loadMotion(t, filepath.Join(fixtureDir(), "hero.gltf"))
	retargeted := loadMotion(t, filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))

	cmp, err := CompareMotion(prepared, "kick", retargeted, "kick_retargeted", "foot_R", kickOptions(0.05))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("prepared: %+v", cmp.Prepared)
	t.Logf("retargeted: %+v", cmp.Retargeted)
	t.Logf("foot travel prepared %.3f retargeted %.3f", cmp.PreparedFootTravel, cmp.RetargetedFootTravel)

	if math.Abs(cmp.DurationDelta) > 1e-6 {
		t.Fatalf("duration delta %.6fs, want 0", cmp.DurationDelta)
	}
	if cmp.Retargeted.Keys != 31 {
		t.Fatalf("retargeted keys %d, want 31 baked frames at 30fps", cmp.Retargeted.Keys)
	}
	// Bone mapping: hips->pelvis, upperArm->upper_arm, rest identity;
	// BoneDry's tail is extra, nothing core is missing.
	if cmp.Retargeted.BoneMap["hips"] != "pelvis" || cmp.Retargeted.BoneMap["upperArm_L"] != "upper_arm_L" {
		t.Fatalf("bone map wrong: %v", cmp.Retargeted.BoneMap)
	}
	if len(cmp.Retargeted.MissingBones) != 0 {
		t.Fatalf("missing core bones: %v", cmp.Retargeted.MissingBones)
	}
	// Root motion: both clips are in place.
	for _, r := range []*MotionReport{cmp.Prepared, cmp.Retargeted} {
		for a := 0; a < 3; a++ {
			if r.RootRange[a] > 0.001 {
				t.Fatalf("%s root range axis %d = %.3fm, want in place", r.Clip, a, r.RootRange[a])
			}
		}
	}
	// The retarget preserves the action: kicking-foot travel within
	// 15% of prepared (partner proportions differ slightly).
	if ratio := cmp.RetargetedFootTravel / cmp.PreparedFootTravel; ratio < 0.85 || ratio > 1.15 {
		t.Fatalf("foot travel ratio %.3f, want within 15%%", ratio)
	}
	// No joint over its limit in either clip.
	for _, r := range []*MotionReport{cmp.Prepared, cmp.Retargeted} {
		for _, flag := range r.Flags {
			if strings.Contains(flag, "rotates") || strings.Contains(flag, "truncated") || strings.Contains(flag, "wrong skeleton") {
				t.Fatalf("%s unexpected flag: %s", r.Clip, flag)
			}
		}
	}
	// Raw contact residual is honestly over tolerance in both clips:
	// the prepared kick is stylised (plant foot floats/drifts) and the
	// retarget inherits it. Inspection must flag, not hide, that.
	if cmp.Retargeted.ContactDrift < 0.04 || cmp.Retargeted.ContactSeparation < 0.08 {
		t.Fatalf("retargeted raw residual drift %.3f separation %.3f, want flagged-large",
			cmp.Retargeted.ContactDrift, cmp.Retargeted.ContactSeparation)
	}
	if cmp.Retargeted.OK() {
		t.Fatal("raw retargeted bake must flag contact residual")
	}
}

func TestMotionContactLockPassesTolerance(t *testing.T) {
	retargeted := loadMotion(t, filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	times, offsets, maxOffset, err := retargeted.ContactLock("kick_retargeted", "foot_L", 0, 1.0, 0.05, 31)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("contact lock max root offset %.3fm", maxOffset)
	if maxOffset > 0.20 {
		t.Fatalf("contact lock moves root %.3fm, want a correction not a rewrite", maxOffset)
	}
	var anchor *Vec3
	for i, tm := range times {
		poses, err := retargeted.Sample("kick_retargeted", tm)
		if err != nil {
			t.Fatal(err)
		}
		foot := poses["foot_L"].Position
		for a := 0; a < 3; a++ {
			foot[a] += offsets[i][a]
		}
		if anchor == nil {
			p := foot
			anchor = &p
		}
		if drift := math.Hypot(foot[0]-anchor[0], foot[2]-anchor[2]); drift > 0.02 {
			t.Fatalf("locked drift %.3fm at t=%.2f over 0.02 tolerance", drift, tm)
		}
		if sep := foot[1] - 0.05; math.Abs(sep) > 0.02 {
			t.Fatalf("locked separation %.3fm at t=%.2f over 0.02 tolerance", sep, tm)
		}
	}
}

func TestMotionShuffledReplayStable(t *testing.T) {
	retargeted := loadMotion(t, filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	times := []float64{0, 0.1, 0.35, 0.55, 0.8, 1.0}
	sequential := map[float64]map[string]Pose{}
	for _, tm := range times {
		poses, err := retargeted.Sample("kick_retargeted", tm)
		if err != nil {
			t.Fatal(err)
		}
		sequential[tm] = poses
	}
	for _, tm := range []float64{0.55, 0, 1.0, 0.35, 0.8, 0.1, 0.55} {
		poses, err := retargeted.Sample("kick_retargeted", tm)
		if err != nil {
			t.Fatal(err)
		}
		for joint, want := range sequential[tm] {
			if poses[joint] != want {
				t.Fatalf("shuffled replay t=%.2f joint %s pose %+v, want %+v", tm, joint, poses[joint], want)
			}
		}
	}
	// The kick actually moves: foot_R at contact is far from t=0.
	start := sequential[0]["foot_R"].Position
	contact := sequential[0.55]["foot_R"].Position
	d := math.Sqrt(math.Pow(contact[0]-start[0], 2) + math.Pow(contact[1]-start[1], 2) + math.Pow(contact[2]-start[2], 2))
	if d < 0.5 {
		t.Fatalf("kicking foot moved only %.3fm to contact, want a real kick", d)
	}
}

func TestMotionFlagsWrongSkeletonAndTruncated(t *testing.T) {
	retargeted := loadMotion(t, filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))

	// Expecting the full prepared skeleton (neck/hand/toe included)
	// flags the BoneDry biped as the wrong skeleton, by name.
	opts := kickOptions(0.05)
	opts.ExpectedBones = append(append([]string{}, coreBones...), "neck", "hand_L", "toe_R")
	report, err := retargeted.Inspect("kick_retargeted", opts)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(report.Flags, "; ")
	if !strings.Contains(joined, "wrong skeleton") || !strings.Contains(joined, "neck") {
		t.Fatalf("want wrong-skeleton flag naming neck, got %q", joined)
	}

	// A clip expected to run 2s but ending at 1s is truncated.
	opts = kickOptions(0.05)
	opts.ExpectedDuration = 2.0
	report, err = retargeted.Inspect("kick_retargeted", opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(report.Flags, "; "), "truncated clip") {
		t.Fatalf("want truncated flag, got %v", report.Flags)
	}

	// The ball has no skeleton and no kick: wrong skeleton, and
	// sampling a missing clip is an error, not a silent pose.
	ball := loadMotion(t, filepath.Join(fixtureDir(), "ball.gltf"))
	if _, err := ball.Sample("kick", 0); err == nil {
		t.Fatal("ball sampling kick must error")
	}
}

func TestMotionBakeManifest(t *testing.T) {
	dir := filepath.Join("..", "..", "fixtures", "motion-bake")
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Tool struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"tool"`
		Assets []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Tool.Name != "bonedry" || manifest.Tool.Version != "0.2.0" {
		t.Fatalf("manifest tool %+v, want bonedry 0.2.0 pin", manifest.Tool)
	}
	for _, asset := range manifest.Assets {
		b, err := os.ReadFile(filepath.Join(dir, asset.Path))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != asset.SHA256 {
			t.Fatalf("hash mismatch for %s", asset.Path)
		}
		if len(b) < 500 {
			t.Fatalf("asset %s trivial: %d bytes", asset.Path, len(b))
		}
	}
	// External buffers are refused: a bake must be self-contained.
	if _, err := ParseMotion([]byte(`{"nodes":[],"buffers":[{"uri":"bake.bin","byteLength":4}]}`)); err == nil {
		t.Fatal("external buffer URI must be refused")
	}
}

// BoneDry exports binary GLB; the committed fixture is the same bake
// as text glTF. Both shapes must parse to identical poses.
func TestMotionParseGLB(t *testing.T) {
	dir := filepath.Join("..", "..", "fixtures", "motion-bake")
	data, err := os.ReadFile(filepath.Join(dir, "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Buffers []struct {
			URI string `json:"uri"`
		} `json:"buffers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	uri := doc.Buffers[0].URI
	bin, err := base64.StdEncoding.DecodeString(uri[strings.Index(uri, ",")+1:])
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["buffers"] = []any{map[string]any{"byteLength": len(bin)}}
	js, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	glb := make([]byte, 0, 12+8+len(js)+8+len(bin))
	glb = append(glb, []byte("glTF")...)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(12+8+len(js)+8+len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(js)))
	glb = append(glb, []byte("JSON")...)
	glb = append(glb, js...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = append(glb, []byte("BIN\x00")...)
	glb = append(glb, bin...)

	fromGLB, err := ParseMotion(glb)
	if err != nil {
		t.Fatal(err)
	}
	fromGLTF := loadMotion(t, filepath.Join(dir, "retargeted-kick.gltf"))
	a, err := fromGLB.Sample("kick_retargeted", 0.55)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fromGLTF.Sample("kick_retargeted", 0.55)
	if err != nil {
		t.Fatal(err)
	}
	if a["foot_R"] != b["foot_R"] || a["pelvis"] != b["pelvis"] {
		t.Fatalf("GLB pose %+v != glTF pose %+v", a["foot_R"], b["foot_R"])
	}
}

// #126 false-pass controls: a foot below its target, a contact window
// falling between regular samples, and a missing marker must all be
// rejected, not skipped. GroundY is set from the foot's height at the
// window start so the intended signed gap is exact.
func TestMotionContactInspectionControls(t *testing.T) {
	m := loadMotion(t, filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	cases := []struct {
		name       string
		start, end float64
		samples    int
		joint      string
		gap        float64 // intended signed separation at start
		wantOK     bool
	}{
		{"zero gap at start", 0, 0, 31, "foot_L", 0, true},
		{"above target at start", 0, 0, 31, "foot_L", 0.05, false},
		{"below target at start", 0, 0, 31, "foot_L", -0.05, false},
		{"above target between samples", 1.0 / 60, 1.0 / 60, 31, "foot_L", 0.05, false},
		{"below target between samples", 1.0 / 60, 1.0 / 60, 31, "foot_L", -0.05, false},
		{"narrow missed window", 0.015, 0.018, 31, "foot_L", 0.05, false},
		{"missing marker between samples", 1.0 / 60, 1.0 / 60, 31, "nonexistent_marker", 0.05, false},
		{"missing marker on sample", 1.0 / 60, 1.0 / 60, 61, "nonexistent_marker", 0.05, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			poses, err := m.Sample("kick_retargeted", tc.start)
			if err != nil {
				t.Fatal(err)
			}
			opts := kickOptions(poses["foot_L"].Position[1] - tc.gap)
			opts.ContactJoint = tc.joint
			opts.ContactStart, opts.ContactEnd = tc.start, tc.end
			opts.Samples = tc.samples
			rep, err := m.Inspect("kick_retargeted", opts)
			if err != nil {
				t.Fatal(err)
			}
			if rep.OK() != tc.wantOK {
				t.Fatalf("OK=%v flags=%v separation=%+.6f samples=%d, want OK=%v",
					rep.OK(), rep.Flags, rep.ContactSeparation, rep.ContactSamples, tc.wantOK)
			}
			if tc.joint == "foot_L" {
				if rep.ContactSamples == 0 {
					t.Fatal("contact window was not measured")
				}
				if math.Abs(rep.ContactSeparation-tc.gap) > 0.001 {
					t.Fatalf("signed separation %+.6fm, want %+.3fm", rep.ContactSeparation, tc.gap)
				}
			} else if !strings.Contains(strings.Join(rep.Flags, "; "), "not in skeleton") {
				t.Fatalf("missing marker flags %v, want not-in-skeleton", rep.Flags)
			}
		})
	}
	// Invalid bounds fail explicitly instead of measuring nothing.
	for _, tc := range []struct{ start, end float64 }{{0.5, 0.4}, {-0.1, 0.5}, {0.5, 1.1}} {
		opts := kickOptions(0.05)
		opts.ContactStart, opts.ContactEnd = tc.start, tc.end
		rep, err := m.Inspect("kick_retargeted", opts)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() || rep.ContactSamples != 0 ||
			!strings.Contains(strings.Join(rep.Flags, "; "), "outside clip") {
			t.Fatalf("window [%v,%v]: flags=%v samples=%d, want explicit outside-clip flag",
				tc.start, tc.end, rep.Flags, rep.ContactSamples)
		}
	}
}
