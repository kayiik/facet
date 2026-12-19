package props

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"testing"
)

// mutateGLB rewrites a built GLB's JSON document, keeping its binary chunk.
func mutateGLB(t *testing.T, data []byte, mutate func(doc map[string]any)) []byte {
	t.Helper()
	jsonLen := int(binary.LittleEndian.Uint32(data[12:16]))
	var doc map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(data[20:20+jsonLen]), &doc); err != nil {
		t.Fatal(err)
	}
	binChunk := data[20+jsonLen:]
	mutate(doc)
	jsonChunk, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	var out bytes.Buffer
	for _, v := range []uint32{0x46546C67, 2,
		uint32(12 + 8 + len(jsonChunk) + len(binChunk)),
		uint32(len(jsonChunk)), 0x4E4F534A} {
		_ = binary.Write(&out, binary.LittleEndian, v)
	}
	out.Write(jsonChunk)
	out.Write(binChunk)
	return out.Bytes()
}

func firstPrimitive(doc map[string]any) map[string]any {
	return doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)
}

// Static-only scope: a morph target or an animation makes the input
// deforming — inspectable as a base shape, never weldable into a plain
// static record.
func TestParseGLBDeformingWeldRefused(t *testing.T) {
	morph := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		firstPrimitive(doc)["targets"] = []any{map[string]any{"POSITION": 0}}
	})
	mesh, err := ParseGLB(morph, "")
	if err != nil {
		t.Fatal(err)
	}
	if !mesh.Deforming {
		t.Fatal("morph-target GLB must parse as Deforming")
	}
	if _, err := Inspect(mesh); err != nil {
		t.Fatal(err)
	}
	if _, err := Weld(mesh, WeldOptions{ExplicitlySelected: true}); !errors.Is(err, ErrDeforming) {
		t.Fatalf("morph weld error = %v, want ErrDeforming", err)
	}
	if _, err := WriteGLB(mesh); !errors.Is(err, ErrDeforming) {
		t.Fatalf("morph WriteGLB error = %v, want ErrDeforming", err)
	}

	animated := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		doc["animations"] = []any{map[string]any{"channels": []any{}, "samplers": []any{}}}
	})
	mesh, err = ParseGLB(animated, "")
	if err != nil {
		t.Fatal(err)
	}
	if !mesh.Deforming {
		t.Fatal("animated GLB must parse as Deforming")
	}
	if _, err := Weld(mesh, WeldOptions{ExplicitlySelected: true}); !errors.Is(err, ErrDeforming) {
		t.Fatalf("animated weld error = %v, want ErrDeforming", err)
	}
}

// Scene selection is never silent: one scene with no selector applies
// its node transforms; several scenes with no selector, or a selector
// out of range, are refused instead of measuring raw positions.
func TestParseGLBSceneSelection(t *testing.T) {
	scaled := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		delete(doc, "scene")
		doc["nodes"].([]any)[0].(map[string]any)["scale"] = []float64{2, 2, 2}
	})
	mesh, err := ParseGLB(scaled, "")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Inspect(mesh)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(report.Volume-8) > 1e-6 {
		t.Fatalf("single-scene no-selector volume = %v, want 8 (node scale applied)", report.Volume)
	}

	ambiguous := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		delete(doc, "scene")
		doc["scenes"] = []any{
			map[string]any{"nodes": []int{0}},
			map[string]any{"nodes": []int{0}},
		}
	})
	if _, err := ParseGLB(ambiguous, ""); err == nil {
		t.Fatal("multiple scenes with no selector must be refused")
	}

	outOfRange := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		doc["scene"] = 3
	})
	if _, err := ParseGLB(outOfRange, ""); err == nil {
		t.Fatal("out-of-range scene selector must be refused")
	}
}

// Topology and render counts are distinct, and a welded mesh written as
// GLB re-enters the GLB pipeline with every corner UV/normal preserved.
func TestWriteGLBWeldedRoundTrip(t *testing.T) {
	mesh, err := ParseGLB(buildGLB(t, KnownBox(), false, nil), "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Weld(mesh, WeldOptions{ExplicitlySelected: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.After.TopologyVertices != 8 || res.After.RenderVertices != 24 ||
		res.After.Corners != 36 || res.After.BoundaryEdges != 0 {
		t.Fatalf("after = %+v, want topology 8 / render 24 / corners 36 / boundary 0", res.After)
	}
	glb, err := WriteGLB(res.Mesh)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseGLB(glb, "")
	if err != nil {
		t.Fatal(err)
	}
	backReport, err := Inspect(back)
	if err != nil {
		t.Fatal(err)
	}
	// Serialized GLB vertices are render vertices: 24 positions, split
	// again on re-parse, volume and triangles unchanged.
	if backReport.TopologyVertices != 24 || backReport.RenderVertices != 24 ||
		backReport.Triangles != 12 || math.Abs(backReport.Volume-1) > 1e-6 {
		t.Fatalf("round-trip report = %+v, want 24/24/12/volume 1", backReport)
	}
	for i := range mesh.Triangles {
		for j := range mesh.Triangles[i] {
			a, b := mesh.Triangles[i][j], back.Triangles[i][j]
			if a.Normal != b.Normal || a.UV != b.UV {
				t.Fatalf("corner %d/%d normal/UV changed across GLB round trip: %+v -> %+v", i, j, a, b)
			}
			if mesh.Positions[a.Vertex] != back.Positions[b.Vertex] {
				t.Fatalf("corner %d/%d position changed: %v -> %v", i, j,
					mesh.Positions[a.Vertex], back.Positions[b.Vertex])
			}
		}
	}
}
