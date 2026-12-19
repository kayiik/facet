package scene3d

import (
	"bytes"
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

// #126 follow-up: the contact correction must travel in the delivered
// action file the player consumes, measured by re-parsing that file —
// not by adding ContactLock offsets to measured poses in the test.

func contactBakeOptions() ContactBakeOptions {
	return ContactBakeOptions{
		Clip: "kick_retargeted", Joint: "foot_L",
		Start: 0, End: 1.0, GroundY: 0.05, Samples: 31,
	}
}

// measureFoot samples foot_L at the given frames (30 fps) and returns
// max horizontal drift from frame 0 and signed separation range.
func measureFoot(t *testing.T, m *Motion, frames []int) (drift, sepMin, sepMax float64, feet map[int]Vec3) {
	t.Helper()
	feet = map[int]Vec3{}
	var anchor Vec3
	sepMin, sepMax = math.Inf(1), math.Inf(-1)
	for _, f := range frames {
		poses, err := m.Sample("kick_retargeted", float64(f)/30)
		if err != nil {
			t.Fatal(err)
		}
		foot := poses["foot_L"].Position
		feet[f] = foot
		if f == 0 {
			anchor = foot
		}
		drift = math.Max(drift, math.Hypot(foot[0]-anchor[0], foot[2]-anchor[2]))
		sep := foot[1] - 0.05
		sepMin = math.Min(sepMin, sep)
		sepMax = math.Max(sepMax, sep)
	}
	return drift, sepMin, sepMax, feet
}

func TestContactBakeDeliveredFilePassesTolerance(t *testing.T) {
	dir := filepath.Join("..", "..", "fixtures", "motion-bake")
	rawData, err := os.ReadFile(filepath.Join(dir, "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	sourceCopy := append([]byte(nil), rawData...)
	rawSum := sha256.Sum256(rawData)

	corrected, report, err := BakeContactLock(rawData, contactBakeOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("report: %+v", *report)

	// Source intact: bytes and digest unchanged by the bake.
	if !bytes.Equal(rawData, sourceCopy) {
		t.Fatal("BakeContactLock mutated its input bytes")
	}
	if report.SourceSHA256 != hex.EncodeToString(rawSum[:]) {
		t.Fatalf("source sha %s, want %s", report.SourceSHA256, hex.EncodeToString(rawSum[:]))
	}
	// Raw negative control: the uncorrected bake still fails, at the
	// independently measured values (0.06182 m over frames 0-30).
	if report.RawDrift < 0.05 || math.Abs(report.RawDrift-0.061821) > 0.001 {
		t.Fatalf("raw drift %.6fm, want ~0.061821 and over tolerance", report.RawDrift)
	}
	if report.RawSeparationMax < 0.08 {
		t.Fatalf("raw separation max %.6fm, want flagged-large", report.RawSeparationMax)
	}
	// Corrected, measured on the re-parsed delivered bytes.
	if report.CorrectedDrift > 0.02 {
		t.Fatalf("corrected drift %.6fm over 0.02 tolerance", report.CorrectedDrift)
	}
	if report.CorrectedSeparationMin < -0.02 || report.CorrectedSeparationMax > 0.02 {
		t.Fatalf("corrected separation [%.6f, %.6f] outside ±0.02",
			report.CorrectedSeparationMin, report.CorrectedSeparationMax)
	}
	if len(report.CorrectedNodes) != 16 || report.Keys != 31 {
		t.Fatalf("corrected %d nodes / %d keys, want flat bake's 16 joints / 31 keys",
			len(report.CorrectedNodes), report.Keys)
	}
	if math.Abs(report.MaxOffset-0.126505) > 0.001 {
		t.Fatalf("max offset %.6fm, want ~0.126505", report.MaxOffset)
	}

	// The committed corrected fixture is exactly what the code
	// regenerates from the raw bake.
	committed, err := os.ReadFile(filepath.Join(dir, "retargeted-kick-contact-locked.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(corrected, committed) {
		committedSum := sha256.Sum256(committed)
		t.Fatalf("regenerated corrected fixture sha %s != committed %s",
			report.CorrectedSHA256, hex.EncodeToString(committedSum[:]))
	}
	// Only the embedded buffer differs from the raw file: same JSON
	// document outside buffers, same buffer length.
	var rawDoc, corrDoc map[string]json.RawMessage
	if err := json.Unmarshal(rawData, &rawDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(committed, &corrDoc); err != nil {
		t.Fatal(err)
	}
	for key, rawVal := range rawDoc {
		if key == "buffers" {
			continue
		}
		if !bytes.Equal(rawVal, corrDoc[key]) {
			t.Fatalf("corrected fixture changed JSON field %q outside the buffer", key)
		}
	}

	// Sequential frames 0-30 and shuffled seeks on the delivered
	// file: identical poses, contact within tolerance.
	frames := make([]int, 31)
	for i := range frames {
		frames[i] = i
	}
	delivered := loadMotion(t, filepath.Join(dir, "retargeted-kick-contact-locked.gltf"))
	drift, sepMin, sepMax, sequential := measureFoot(t, delivered, frames)
	t.Logf("delivered sequential: drift %.6f separation [%.6f, %.6f]", drift, sepMin, sepMax)
	if drift > 0.02 || sepMin < -0.02 || sepMax > 0.02 {
		t.Fatalf("delivered contact drift %.6f separation [%.6f, %.6f] outside 0.02", drift, sepMin, sepMax)
	}
	for _, f := range []int{22, 0, 15, 7, 29} {
		poses, err := delivered.Sample("kick_retargeted", float64(f)/30)
		if err != nil {
			t.Fatal(err)
		}
		if poses["foot_L"].Position != sequential[f] {
			t.Fatalf("shuffled frame %d foot %v, want sequential %v", f, poses["foot_L"].Position, sequential[f])
		}
	}
	// Raw file at the player's frames 0-29: the 0.056972 m slide the
	// independent player check measured, still failing.
	raw := loadMotion(t, filepath.Join(dir, "retargeted-kick.gltf"))
	rawDrift29, _, _, _ := measureFoot(t, raw, frames[:30])
	t.Logf("raw frames 0-29 drift %.6f", rawDrift29)
	if math.Abs(rawDrift29-0.056972) > 0.001 || rawDrift29 <= 0.02 {
		t.Fatalf("raw frames 0-29 drift %.6fm, want ~0.056972 failing control", rawDrift29)
	}
	// Inspection of the delivered file raises no contact flag.
	rep, err := delivered.Inspect("kick_retargeted", kickOptions(0.05))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("delivered file inspection flags: %v", rep.Flags)
	}
}

func TestContactBakeGLBAndRefusals(t *testing.T) {
	dir := filepath.Join("..", "..", "fixtures", "motion-bake")
	data, err := os.ReadFile(filepath.Join(dir, "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	// Re-wrap as GLB (the shape BoneDry exports) and bake that.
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
	glb := append([]byte("glTF"), binary.LittleEndian.AppendUint32(nil, 2)...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(12+8+len(js)+8+len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(js)))
	glb = append(glb, []byte("JSON")...)
	glb = append(glb, js...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = append(glb, []byte("BIN\x00")...)
	glb = append(glb, bin...)

	corrected, report, err := BakeContactLock(glb, contactBakeOptions())
	if err != nil {
		t.Fatal(err)
	}
	if string(corrected[:4]) != "glTF" {
		t.Fatal("GLB in, GLB out: corrected file lost its GLB header")
	}
	if report.CorrectedDrift > 0.02 || report.RawDrift < 0.05 {
		t.Fatalf("GLB bake raw %.6f corrected %.6f", report.RawDrift, report.CorrectedDrift)
	}
	m, err := ParseMotion(corrected)
	if err != nil {
		t.Fatal(err)
	}
	drift, _, _, _ := measureFoot(t, m, []int{0, 7, 15, 22, 29, 30})
	if drift > 0.02 {
		t.Fatalf("corrected GLB drift %.6f over tolerance", drift)
	}

	opts := contactBakeOptions()
	opts.Joint = "toe_L"
	if _, _, err := BakeContactLock(data, opts); err == nil {
		t.Fatal("unknown contact joint must be refused")
	}
	opts = contactBakeOptions()
	opts.Clip = "kick"
	if _, _, err := BakeContactLock(data, opts); err == nil {
		t.Fatal("unknown clip must be refused")
	}
	opts = contactBakeOptions()
	opts.Start, opts.End = 0.8, 0.2
	if _, _, err := BakeContactLock(data, opts); err == nil {
		t.Fatal("empty contact window must be refused")
	}
}

// A hierarchical rig: only the root joint is topmost, so only its
// keys shift and the descendant foot inherits the correction once.
func TestContactBakeHierarchicalRig(t *testing.T) {
	// hips translation keys [0,0.9,0] -> [0.1,0.85,0]; foot_L rest
	// [0,-0.8,0] under hips, so the foot slides 0.1 m and rests at
	// 0.05 m only at the end. Ground 0.05, anchor x=0.
	floats := []float32{0, 1, 0, 0.9, 0, 0.1, 0.85, 0}
	bin := make([]byte, 4*len(floats))
	for i, f := range floats {
		binary.LittleEndian.PutUint32(bin[4*i:], math.Float32bits(f))
	}
	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"nodes": []any{
			map[string]any{"name": "hips", "children": []int{1}, "translation": []float64{0, 0.9, 0}},
			map[string]any{"name": "foot_L", "translation": []float64{0, -0.8, 0}},
		},
		"animations": []any{map[string]any{
			"name": "move",
			"channels": []any{map[string]any{
				"sampler": 0,
				"target":  map[string]any{"node": 0, "path": "translation"},
			}},
			"samplers": []any{map[string]any{"input": 0, "output": 1, "interpolation": "LINEAR"}},
		}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 2, "type": "SCALAR"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 8, "byteLength": 24},
		},
		"buffers": []any{map[string]any{
			"byteLength": len(bin),
			"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin),
		}},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	corrected, report, err := BakeContactLock(data, ContactBakeOptions{
		Clip: "move", Joint: "foot_L", Start: 0, End: 1, GroundY: 0.05, Samples: 11,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.CorrectedNodes) != 1 || report.CorrectedNodes[0] != "hips" {
		t.Fatalf("corrected nodes %v, want [hips] only", report.CorrectedNodes)
	}
	if report.RawDrift < 0.09 || report.CorrectedDrift > 0.001 {
		t.Fatalf("hierarchical raw %.6f corrected %.6f", report.RawDrift, report.CorrectedDrift)
	}
	m, err := ParseMotion(corrected)
	if err != nil {
		t.Fatal(err)
	}
	poses, err := m.Sample("move", 1)
	if err != nil {
		t.Fatal(err)
	}
	foot := poses["foot_L"].Position
	if math.Abs(foot[0]) > 0.001 || math.Abs(foot[1]-0.05) > 0.001 {
		t.Fatalf("corrected foot at t=1 is %v, want x~0 y~0.05", foot)
	}
}

// Shared output accessors: duplicating the animation under another name
// (valid shared data) must refuse the bake instead of mutating the
// unselected take. Nonidentity scale / non-LINEAR refuse at parse.
func TestContactBakeSharedAccessorRefused(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	anims := doc["animations"].([]any)
	dup, _ := json.Marshal(anims[0])
	var other map[string]any
	_ = json.Unmarshal(dup, &other)
	other["name"] = "other_take"
	doc["animations"] = append(anims, other)
	shared, _ := json.Marshal(doc)
	if _, _, err := BakeContactLock(shared, contactBakeOptions()); err == nil ||
		!strings.Contains(err.Error(), "shared") {
		t.Fatalf("shared-accessor bake err = %v, want explicit refusal", err)
	}
}

func TestParseMotionRejectsScaleAndStep(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func(map[string]any)) []byte {
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		fn(doc)
		out, _ := json.Marshal(doc)
		return out
	}
	scaled := mutate(func(doc map[string]any) {
		doc["nodes"].([]any)[0].(map[string]any)["scale"] = []float64{2, 2, 2}
	})
	if _, err := ParseMotion(scaled); err == nil || !strings.Contains(err.Error(), "scale") {
		t.Fatalf("scaled parse err = %v", err)
	}
	step := mutate(func(doc map[string]any) {
		samplers := doc["animations"].([]any)[0].(map[string]any)["samplers"].([]any)
		samplers[0].(map[string]any)["interpolation"] = "STEP"
	})
	if _, err := ParseMotion(step); err == nil || !strings.Contains(err.Error(), "STEP") {
		t.Fatalf("STEP parse err = %v", err)
	}
}

// One shared rigid-bake policy: ParseMotion (bake/inspection entry)
// and CheckRigidBake (measurement entry) must give the same verdict
// on the same bake — identity-noise scale passes both, and real
// scale, matrix nodes, animated scale and STEP interpolation refuse
// at both. Before this pin the parser demanded exact scale identity
// (refusing the float32-noise bake the measurement accepted) and
// allowed identity matrices the measurement refused.
func TestRigidBakePolicyAgreesAcrossRoutes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func(map[string]any)) []byte {
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		fn(doc)
		out, _ := json.Marshal(doc)
		return out
	}
	node0 := func(doc map[string]any) map[string]any {
		return doc["nodes"].([]any)[0].(map[string]any)
	}
	cases := []struct {
		name string
		fn   func(map[string]any)
		pass bool
	}{
		{"identity-noise scale", func(doc map[string]any) {
			node0(doc)["scale"] = []float64{0.99999994, 1.0000002, 1}
		}, true},
		{"scale inside tolerance", func(doc map[string]any) {
			node0(doc)["scale"] = []float64{1.00009, 0.99991, 1}
		}, true},
		{"scale beyond tolerance", func(doc map[string]any) {
			node0(doc)["scale"] = []float64{1.0002, 1, 1}
		}, false},
		{"1.01 scale", func(doc map[string]any) {
			node0(doc)["scale"] = []float64{1.01, 1.01, 1.01}
		}, false},
		{"identity matrix node", func(doc map[string]any) {
			node0(doc)["matrix"] = []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
		}, false},
		{"animated scale", func(doc map[string]any) {
			ch := doc["animations"].([]any)[0].(map[string]any)["channels"].([]any)[0].(map[string]any)
			ch["target"].(map[string]any)["path"] = "scale"
		}, false},
		{"STEP interpolation", func(doc map[string]any) {
			s := doc["animations"].([]any)[0].(map[string]any)["samplers"].([]any)[0].(map[string]any)
			s["interpolation"] = "STEP"
		}, false},
	}
	for _, tc := range cases {
		bake := mutate(tc.fn)
		_, parseErr := ParseMotion(bake)
		guardErr := CheckRigidBake(bake)
		if tc.pass && (parseErr != nil || guardErr != nil) {
			t.Fatalf("%s: must pass both routes, parse=%v guard=%v", tc.name, parseErr, guardErr)
		}
		if !tc.pass && (parseErr == nil || guardErr == nil) {
			t.Fatalf("%s: must refuse at both routes, parse=%v guard=%v", tc.name, parseErr, guardErr)
		}
	}
}
