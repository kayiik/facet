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

// duplicateTake appends the fixture's kick animation as other_take.
// distinctOutputs controls whether output accessors are given distinct
// descriptors: false shares the output accessor indices, true deep-copies
// each output accessor descriptor (same bufferView/range, distinct index)
// as in the exact-head retest. separateRanges additionally copies each
// output bufferView's bytes to a fresh appended range so the selected
// bake can safely write its own bytes without touching other_take.
func duplicateTake(t *testing.T, data []byte, distinctOutputs, separateRanges bool) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	anims := doc["animations"].([]any)
	dup, err := json.Marshal(anims[0])
	if err != nil {
		t.Fatal(err)
	}
	var other map[string]any
	if err := json.Unmarshal(dup, &other); err != nil {
		t.Fatal(err)
	}
	other["name"] = "other_take"
	if distinctOutputs {
		accessors := doc["accessors"].([]any)
		remap := map[int]int{}
		if separateRanges {
			uri := doc["buffers"].([]any)[0].(map[string]any)["uri"].(string)
			bin, err := base64.StdEncoding.DecodeString(strings.SplitN(uri, ",", 2)[1])
			if err != nil {
				t.Fatal(err)
			}
			newBin := append([]byte(nil), bin...)
			views := doc["bufferViews"].([]any)
			samplers := anims[0].(map[string]any)["samplers"].([]any)
			for _, s := range samplers {
				old := int(s.(map[string]any)["output"].(float64))
				if _, done := remap[old]; done {
					continue
				}
				acc := accessors[old].(map[string]any)
				viewIdx := int(acc["bufferView"].(float64))
				oldView := views[viewIdx].(map[string]any)
				viewOff, _ := oldView["byteOffset"].(float64)
				viewLen := int(oldView["byteLength"].(float64))
				start := int(viewOff)
				if start < 0 || start+viewLen > len(bin) {
					t.Fatalf("output bufferView %d out of range", viewIdx)
				}
				for len(newBin)%4 != 0 {
					newBin = append(newBin, 0)
				}
				newOff := len(newBin)
				newBin = append(newBin, bin[start:start+viewLen]...)
				newView := map[string]any{}
				for k, v := range oldView {
					newView[k] = v
				}
				newView["byteOffset"] = newOff
				newViewIdx := len(views)
				views = append(views, newView)
				newAcc := map[string]any{}
				for k, v := range acc {
					newAcc[k] = v
				}
				newAcc["bufferView"] = newViewIdx
				newAccIdx := len(accessors)
				accessors = append(accessors, newAcc)
				remap[old] = newAccIdx
			}
			doc["bufferViews"] = views
			doc["accessors"] = accessors
			doc["buffers"].([]any)[0].(map[string]any)["byteLength"] = len(newBin)
			doc["buffers"].([]any)[0].(map[string]any)["uri"] = "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(newBin)
		} else {
			samplers := anims[0].(map[string]any)["samplers"].([]any)
			for _, s := range samplers {
				old := int(s.(map[string]any)["output"].(float64))
				if _, done := remap[old]; done {
					continue
				}
				raw, err := json.Marshal(accessors[old])
				if err != nil {
					t.Fatal(err)
				}
				var copied map[string]any
				if err := json.Unmarshal(raw, &copied); err != nil {
					t.Fatal(err)
				}
				remap[old] = len(accessors)
				accessors = append(accessors, copied)
			}
			doc["accessors"] = accessors
		}
		for _, s := range other["samplers"].([]any) {
			sm := s.(map[string]any)
			old := int(sm["output"].(float64))
			sm["output"] = remap[old]
		}
	}
	doc["animations"] = append(anims, other)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sampleFoot(t *testing.T, m *Motion, clip string, seconds float64) Vec3 {
	t.Helper()
	poses, err := m.Sample(clip, seconds)
	if err != nil {
		t.Fatal(err)
	}
	foot, ok := poses["foot_L"]
	if !ok {
		t.Fatalf("clip %q has no foot_L", clip)
	}
	return foot.Position
}

func samePoses(a, b map[string]Pose) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

// Shared or byte-overlapping output accessors: duplicating the animation
// under another name (valid shared data, either the same accessor index
// or a distinct accessor descriptor pointing at the same buffer bytes)
// must refuse the bake instead of mutating the unselected take. Nonidentity
// scale / non-LINEAR refuse at parse.
func TestContactBakeRefusesAliasedOutputs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		distinct bool
		want     string
	}{
		{"shared accessor index", false, "shared"},
		{"distinct index same byte range", true, "overlap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mut := duplicateTake(t, data, tc.distinct, false)
			sourceCopy := append([]byte(nil), mut...)
			m, err := ParseMotion(mut)
			if err != nil {
				t.Fatal(err)
			}
			before := sampleFoot(t, m, "other_take", 0.5)
			corrected, report, bakeErr := BakeContactLock(mut, contactBakeOptions())
			if bakeErr == nil || !strings.Contains(bakeErr.Error(), tc.want) {
				t.Fatalf("bake err = %v, want refusal containing %q", bakeErr, tc.want)
			}
			if corrected != nil || report != nil {
				t.Fatal("refused bake must not return corrected bytes or a report")
			}
			if !bytes.Equal(mut, sourceCopy) {
				t.Fatal("refused bake mutated its input bytes")
			}
			afterM, err := ParseMotion(mut)
			if err != nil {
				t.Fatal(err)
			}
			after := sampleFoot(t, afterM, "other_take", 0.5)
			if after != before {
				t.Fatalf("unselected take changed on refusal: %v -> %v", before, after)
			}
			t.Logf("%s: refused (%v); source sha unchanged; other_take foot_L at 0.5s preserved %v", tc.name, bakeErr, before)
		})
	}
}

// Positive control: a distinct other_take over separate, non-overlapping
// copy ranges is safely preserved byte-for-byte while the selected take is
// corrected in its own bytes.
func TestContactBakePreservesSeparateOtherTake(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	mut := duplicateTake(t, data, true, true)
	sourceCopy := append([]byte(nil), mut...)
	m, err := ParseMotion(mut)
	if err != nil {
		t.Fatal(err)
	}
	beforePoses, err := m.Sample("other_take", 0.5)
	if err != nil {
		t.Fatal(err)
	}
	beforeFoot := sampleFoot(t, m, "other_take", 0.5)
	corrected, report, err := BakeContactLock(mut, contactBakeOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mut, sourceCopy) {
		t.Fatal("BakeContactLock mutated its input bytes")
	}
	if report.CorrectedDrift > 0.02 {
		t.Fatalf("selected take corrected drift %.6f over tolerance", report.CorrectedDrift)
	}
	cm, err := ParseMotion(corrected)
	if err != nil {
		t.Fatal(err)
	}
	afterPoses, err := cm.Sample("other_take", 0.5)
	if err != nil {
		t.Fatal(err)
	}
	afterFoot := sampleFoot(t, cm, "other_take", 0.5)
	if afterFoot != beforeFoot || !samePoses(beforePoses, afterPoses) {
		t.Fatalf("unselected take changed: foot %v -> %v", beforeFoot, afterFoot)
	}
	t.Logf("separate other_take foot_L at 0.5s preserved %v; selected corrected drift %.6f", beforeFoot, report.CorrectedDrift)
}

// Input/stride overlap on the public fixture: another take's sampler input
// accessor that is a distinct descriptor over bytes inside a written output
// range (scalar stride reading the VEC3 output bytes) must refuse before
// altering bytes, even though no accessor index is shared.
func TestContactBakeRefusesOverlappingInputAccessor(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	mut := duplicateTake(t, data, true, true)
	var doc map[string]any
	if err := json.Unmarshal(mut, &doc); err != nil {
		t.Fatal(err)
	}
	nodes := doc["nodes"].([]any)
	pelvis := -1
	for i, n := range nodes {
		if n.(map[string]any)["name"] == "pelvis" {
			pelvis = i
			break
		}
	}
	if pelvis < 0 {
		t.Fatal("fixture has no pelvis node")
	}
	anims := doc["animations"].([]any)
	selected := anims[0].(map[string]any)
	outAcc := -1
	for _, ch := range selected["channels"].([]any) {
		cm := ch.(map[string]any)
		target := cm["target"].(map[string]any)
		if int(target["node"].(float64)) == pelvis && target["path"] == "translation" {
			sampler := selected["samplers"].([]any)[int(cm["sampler"].(float64))].(map[string]any)
			outAcc = int(sampler["output"].(float64))
			break
		}
	}
	if outAcc < 0 {
		t.Fatal("fixture pelvis has no translation output")
	}
	accessors := doc["accessors"].([]any)
	output := accessors[outAcc].(map[string]any)
	overlapping := map[string]any{}
	for _, k := range []string{"bufferView", "byteOffset", "componentType", "count"} {
		if v, ok := output[k]; ok {
			overlapping[k] = v
		}
	}
	overlapping["type"] = "SCALAR"
	newAcc := len(accessors)
	doc["accessors"] = append(accessors, overlapping)
	other := anims[1].(map[string]any)
	other["samplers"].([]any)[0].(map[string]any)["input"] = newAcc
	mut, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	sourceCopy := append([]byte(nil), mut...)
	corrected, report, err := BakeContactLock(mut, contactBakeOptions())
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlapping input accessor bake err = %v, want overlap refusal", err)
	}
	if corrected != nil || report != nil {
		t.Fatal("refused bake must not return corrected bytes or a report")
	}
	if !bytes.Equal(mut, sourceCopy) {
		t.Fatal("overlap refusal mutated input bytes")
	}
	t.Logf("overlapping scalar input accessor %d over written output %d refused: %v; source bytes unchanged", newAcc, outAcc, err)
}

// Other referenced data: if a written output accessor is also referenced by
// mesh attributes, the bake must refuse before altering bytes.
func TestContactBakeRefusesMeshReferencedOutput(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "motion-bake", "retargeted-kick.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	nodes := doc["nodes"].([]any)
	pelvis := -1
	for i, n := range nodes {
		if n.(map[string]any)["name"] == "pelvis" {
			pelvis = i
			break
		}
	}
	if pelvis < 0 {
		t.Fatal("fixture has no pelvis node")
	}
	anim := doc["animations"].([]any)[0].(map[string]any)
	outAcc := -1
	for _, ch := range anim["channels"].([]any) {
		cm := ch.(map[string]any)
		target := cm["target"].(map[string]any)
		if int(target["node"].(float64)) == pelvis && target["path"] == "translation" {
			sampler := anim["samplers"].([]any)[int(cm["sampler"].(float64))].(map[string]any)
			outAcc = int(sampler["output"].(float64))
			break
		}
	}
	if outAcc < 0 {
		t.Fatal("fixture pelvis has no translation output")
	}
	doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)["POSITION"] = outAcc
	mut, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	sourceCopy := append([]byte(nil), mut...)
	if _, _, err := BakeContactLock(mut, contactBakeOptions()); err == nil ||
		!strings.Contains(err.Error(), "mesh") {
		t.Fatalf("mesh-referenced output bake err = %v, want mesh refusal", err)
	}
	if !bytes.Equal(mut, sourceCopy) {
		t.Fatal("mesh refusal mutated input bytes")
	}
}

// Byte ranges follow bufferView stride and accessor byteOffset, and an
// output accessor overlapping an unrelated input accessor (or strided
// element) is refused even when the descriptor index is distinct.
func TestAccessorByteSpansStrideAndIsolation(t *testing.T) {
	doc := []byte(`{
		"bufferViews": [
			{"buffer": 0, "byteOffset": 100, "byteLength": 64, "byteStride": 24},
			{"buffer": 0, "byteOffset": 200, "byteLength": 16}
		],
		"accessors": [
			{"bufferView": 0, "byteOffset": 4, "componentType": 5126, "count": 2, "type": "VEC3"},
			{"bufferView": 0, "byteOffset": 16, "componentType": 5126, "count": 2, "type": "VEC3"},
			{"bufferView": 0, "byteOffset": 16, "componentType": 5126, "count": 2, "type": "SCALAR"},
			{"bufferView": 1, "byteOffset": 0, "componentType": 5126, "count": 2, "type": "VEC3"}
		]
	}`)
	var g gltfFile
	if err := json.Unmarshal(doc, &g); err != nil {
		t.Fatal(err)
	}
	wSpans, err := accessorByteSpans(&g, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(wSpans) != 2 || wSpans[0] != (byteSpan{104, 116}) || wSpans[1] != (byteSpan{128, 140}) {
		t.Fatalf("strided spans = %v, want [{104 116} {128 140}]", wSpans)
	}
	// Touching-but-disjoint element at offset 16 in the same strided view
	// starts exactly at the first element's end: safe.
	disjoint, err := accessorByteSpans(&g, 1)
	if err != nil {
		t.Fatal(err)
	}
	if spansOverlap(wSpans, disjoint) {
		t.Fatalf("disjoint strided spans reported overlap: %v vs %v", wSpans, disjoint)
	}
	// An input/other accessor whose range overlaps the written bytes refuses.
	isoDoc := []byte(`{
		"animations": [
			{"name": "clip", "channels": [{"sampler": 0, "target": {"node": 0, "path": "translation"}}],
			 "samplers": [{"input": 3, "output": 0}]},
			{"name": "other", "channels": [{"sampler": 0, "target": {"node": 0, "path": "translation"}}],
			 "samplers": [{"input": 2, "output": 3}]}
		],
		"bufferViews": [
			{"buffer": 0, "byteOffset": 100, "byteLength": 64, "byteStride": 24},
			{"buffer": 0, "byteOffset": 200, "byteLength": 32}
		],
		"accessors": [
			{"bufferView": 0, "byteOffset": 4, "componentType": 5126, "count": 2, "type": "VEC3"},
			{"bufferView": 0, "byteOffset": 16, "componentType": 5126, "count": 2, "type": "VEC3"},
			{"bufferView": 0, "byteOffset": 8, "componentType": 5126, "count": 2, "type": "SCALAR"},
			{"bufferView": 1, "byteOffset": 0, "componentType": 5126, "count": 2, "type": "VEC3"}
		]
	}`)
	var isoG gltfFile
	if err := json.Unmarshal(isoDoc, &isoG); err != nil {
		t.Fatal(err)
	}
	err = checkContactBakeIsolation(&isoG, 0, map[int]int{0: 0}, map[int]int{0: 0}, []int{0})
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("input-accessor overlap err = %v, want byte-range refusal", err)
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
	noise := mutate(func(doc map[string]any) {
		doc["nodes"].([]any)[0].(map[string]any)["scale"] = []float64{1.000002, 0.999998, 1}
	})
	if _, err := ParseMotion(noise); err != nil {
		t.Fatalf("export-noise scale must parse as identity: %v", err)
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
