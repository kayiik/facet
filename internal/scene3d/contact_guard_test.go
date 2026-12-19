package scene3d

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

// Accuracy controls for the contact measurement (facet #127,
// Codex retest of PR #168): the float32 frame boundary and the
// rigid-bake guard, both exercised on the committed partner fixture
// modified exactly the way the retest modified it.

func partnerDoc(t *testing.T) (map[string]any, []byte) {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/human-motion/partner.gltf")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	uri := doc["buffers"].([]any)[0].(map[string]any)["uri"].(string)
	bin, err := base64.StdEncoding.DecodeString(strings.SplitN(uri, ",", 2)[1])
	if err != nil {
		t.Fatal(err)
	}
	return doc, bin
}

func partnerBytes(t *testing.T, doc map[string]any, bin []byte) []byte {
	t.Helper()
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)
	doc["buffers"].([]any)[0].(map[string]any)["uri"] = uri
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// retimePlant scales every plant sampler input time by factor,
// once per distinct accessor (channels share input accessors).
func retimePlant(doc map[string]any, bin []byte, factor float32) {
	accessors := doc["accessors"].([]any)
	views := doc["bufferViews"].([]any)
	scaled := map[int]bool{}
	for _, a := range doc["animations"].([]any) {
		anim := a.(map[string]any)
		if anim["name"] != "plant" {
			continue
		}
		samplers := anim["samplers"].([]any)
		for _, c := range anim["channels"].([]any) {
			s := samplers[int(c.(map[string]any)["sampler"].(float64))].(map[string]any)
			idx := int(s["input"].(float64))
			if scaled[idx] {
				continue
			}
			scaled[idx] = true
			acc := accessors[idx].(map[string]any)
			bv := views[int(acc["bufferView"].(float64))].(map[string]any)
			num := func(m map[string]any, k string) int {
				if v, ok := m[k].(float64); ok {
					return int(v)
				}
				return 0
			}
			off := num(bv, "byteOffset") + num(acc, "byteOffset")
			for k := 0; k < int(acc["count"].(float64)); k++ {
				bits := binary.LittleEndian.Uint32(bin[off+4*k:])
				v := math.Float32frombits(bits) * factor
				binary.LittleEndian.PutUint32(bin[off+4*k:], math.Float32bits(v))
			}
		}
	}
}

func TestContactFrameBoundaryAtFloat32Precision(t *testing.T) {
	doc, bin := partnerDoc(t)
	retimePlant(doc, bin, 1.4) // plant: 0.5 s -> float32 0.7 s
	m, err := ParseMotion(partnerBytes(t, doc, bin))
	if err != nil {
		t.Fatal(err)
	}
	if d, err := m.Duration("plant"); err != nil || math.Abs(d-0.7) > 1e-6 {
		t.Fatalf("retimed plant duration = %v, %v", d, err)
	}
	q := ContactQuery{
		Take: "plant", FPS: 30,
		SupportJoint: "foot_L", SupportStartFrame: 0, SupportEndFrame: 21,
		FootJoint: "foot_R", BallJoint: "toe_R",
		FootRadius: 0, BallRadius: 0,
		ImpactFrame: 21, Tolerance: 0.005,
	}
	if _, err := MeasureContact(m, q); err != nil {
		t.Fatalf("frame 21 at the float32 endpoint must be accepted: %v", err)
	}
	q.SupportEndFrame, q.ImpactFrame = 22, 22
	if _, err := MeasureContact(m, q); err == nil || !strings.Contains(err.Error(), "outside take") {
		t.Fatalf("frame 22 must be refused as outside the take, got %v", err)
	}
}

func TestCheckRigidBakeGuard(t *testing.T) {
	doc, bin := partnerDoc(t)
	if err := CheckRigidBake(partnerBytes(t, doc, bin)); err != nil {
		t.Fatalf("unmodified partner must stay measurable: %v", err)
	}

	doc, bin = partnerDoc(t)
	doc["nodes"].([]any)[0].(map[string]any)["scale"] = []any{2.0, 2.0, 2.0}
	err := CheckRigidBake(partnerBytes(t, doc, bin))
	if err == nil || !strings.Contains(err.Error(), `"hips"`) || !strings.Contains(err.Error(), "scale") {
		t.Fatalf("scaled root must be refused naming the node, got %v", err)
	}

	// Float32 export noise around identity (the private #127 bake
	// carries up to ~2e-6) stays measurable; a real 1% scale does not.
	doc, bin = partnerDoc(t)
	doc["nodes"].([]any)[0].(map[string]any)["scale"] = []any{0.99999994, 1.0000002, 1.0}
	if err := CheckRigidBake(partnerBytes(t, doc, bin)); err != nil {
		t.Fatalf("identity-noise scale must stay measurable: %v", err)
	}
	doc, bin = partnerDoc(t)
	doc["nodes"].([]any)[0].(map[string]any)["scale"] = []any{1.01, 1.01, 1.01}
	if err := CheckRigidBake(partnerBytes(t, doc, bin)); err == nil || !strings.Contains(err.Error(), "scale") {
		t.Fatalf("1.01 scale must be refused, got %v", err)
	}

	doc, bin = partnerDoc(t)
	doc["nodes"].([]any)[0].(map[string]any)["matrix"] = []any{1.0, 0.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.0, 1.0}
	if err := CheckRigidBake(partnerBytes(t, doc, bin)); err == nil || !strings.Contains(err.Error(), "matrix") {
		t.Fatalf("matrix node must be refused, got %v", err)
	}

	doc, bin = partnerDoc(t)
	anim := doc["animations"].([]any)[0].(map[string]any)
	anim["samplers"].([]any)[0].(map[string]any)["interpolation"] = "STEP"
	if err := CheckRigidBake(partnerBytes(t, doc, bin)); err == nil || !strings.Contains(err.Error(), "STEP") {
		t.Fatalf("STEP interpolation must be refused, got %v", err)
	}
}
