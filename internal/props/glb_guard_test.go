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

// Normal transformation: rotation, nonuniform scale and reflection all
// go through the inverse-transpose. Compared against independently
// transformed original geometry, not just the parsed record.
func TestParseGLBNormalTransform(t *testing.T) {
	orig := KnownBox()
	cases := []struct {
		name  string
		node  func(map[string]any)
		xform func(Vec3) Vec3 // position transform
		norm  func(Vec3) Vec3 // expected normal transform
	}{
		{"rotate90z", func(n map[string]any) {
			n["rotation"] = []float64{0, 0, math.Sqrt(0.5), math.Sqrt(0.5)}
		}, func(p Vec3) Vec3 { return Vec3{-p[1], p[0], p[2]} },
			func(n Vec3) Vec3 { return Vec3{-n[1], n[0], n[2]} }},
		{"nonuniform", func(n map[string]any) {
			n["scale"] = []float64{2, 1, 1}
		}, func(p Vec3) Vec3 { return Vec3{2 * p[0], p[1], p[2]} },
			func(n Vec3) Vec3 {
				v := Vec3{n[0] / 2, n[1], n[2]}
				l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
				return Vec3{v[0] / l, v[1] / l, v[2] / l}
			}},
		{"reflectx", func(n map[string]any) {
			n["scale"] = []float64{-1, 1, 1}
		}, func(p Vec3) Vec3 { return Vec3{-p[0], p[1], p[2]} },
			func(n Vec3) Vec3 { return Vec3{-n[0], n[1], n[2]} }},
	}
	for _, tc := range cases {
		data := mutateGLB(t, buildGLB(t, orig, false, nil), func(doc map[string]any) {
			tc.node(doc["nodes"].([]any)[0].(map[string]any))
		})
		mesh, err := ParseGLB(data, "")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for i := range orig.Triangles {
			for j := range orig.Triangles[i] {
				a, b := orig.Triangles[i][j], mesh.Triangles[i][j]
				wantP, gotP := tc.xform(orig.Positions[a.Vertex]), mesh.Positions[b.Vertex]
				wantN := tc.norm(a.Normal)
				for k := 0; k < 3; k++ {
					if math.Abs(wantP[k]-gotP[k]) > 1e-6 {
						t.Fatalf("%s corner %d/%d position %v, want %v", tc.name, i, j, gotP, wantP)
					}
					if math.Abs(wantN[k]-b.Normal[k]) > 1e-6 {
						t.Fatalf("%s corner %d/%d normal %v, want %v", tc.name, i, j, b.Normal, wantN)
					}
				}
			}
		}
		// Welded re-export keeps the transformed normals exact.
		res, err := Weld(mesh, WeldOptions{ExplicitlySelected: true})
		if err != nil {
			t.Fatalf("%s weld: %v", tc.name, err)
		}
		glb, err := WriteGLB(res.Mesh)
		if err != nil {
			t.Fatalf("%s WriteGLB: %v", tc.name, err)
		}
		back, err := ParseGLB(glb, "")
		if err != nil {
			t.Fatalf("%s reparse: %v", tc.name, err)
		}
		for i := range mesh.Triangles {
			for j := range mesh.Triangles[i] {
				for k := 0; k < 3; k++ {
					if math.Abs(mesh.Triangles[i][j].Normal[k]-back.Triangles[i][j].Normal[k]) > 1e-6 {
						t.Fatalf("%s corner %d/%d normal changed on re-export", tc.name, i, j)
					}
				}
			}
		}
	}
}

// Material bindings: a supported single material survives weld and
// re-export; an unsupported (textured) material stays inspectable but
// export is explicitly refused, welded or not.
func TestParseGLBMaterialPreservedOrRefused(t *testing.T) {
	red := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		doc["materials"] = []any{map[string]any{
			"name":                 "red",
			"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float64{1, 0, 0, 1}},
		}}
		firstPrimitive(doc)["material"] = 0
	})
	mesh, err := ParseGLB(red, "")
	if err != nil {
		t.Fatal(err)
	}
	if mesh.Material == nil || mesh.Material.BaseColorFactor != [4]float64{1, 0, 0, 1} || mesh.LossyExport != "" {
		t.Fatalf("material = %+v lossy=%q", mesh.Material, mesh.LossyExport)
	}
	res, err := Weld(mesh, WeldOptions{ExplicitlySelected: true})
	if err != nil {
		t.Fatal(err)
	}
	glb, err := WriteGLB(res.Mesh)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseGLB(glb, "")
	if err != nil {
		t.Fatal(err)
	}
	if back.Material == nil || back.Material.BaseColorFactor != [4]float64{1, 0, 0, 1} {
		t.Fatalf("round-trip material = %+v, want red preserved", back.Material)
	}

	textured := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
		doc["materials"] = []any{map[string]any{
			"pbrMetallicRoughness": map[string]any{
				"baseColorTexture": map[string]any{"index": 0},
			},
		}}
		firstPrimitive(doc)["material"] = 0
	})
	mesh, err = ParseGLB(textured, "")
	if err != nil {
		t.Fatal(err)
	}
	if mesh.LossyExport == "" {
		t.Fatal("textured material must mark lossy export")
	}
	if _, err := Inspect(mesh); err != nil {
		t.Fatalf("lossy mesh must stay inspectable: %v", err)
	}
	if _, err := WriteGLB(mesh); err == nil {
		t.Fatal("lossy export must be refused, not silently stripped")
	}
}

// Mixed bound/unbound primitives refuse export in either order.
func TestParseGLBMixedMaterialOrderRefused(t *testing.T) {
	for _, boundFirst := range []bool{true, false} {
		data := mutateGLB(t, buildGLB(t, KnownBox(), false, nil), func(doc map[string]any) {
			doc["materials"] = []any{map[string]any{
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float64{1, 0, 0, 1}},
			}}
			prims := doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)
			clone := map[string]any{}
			for k, v := range prims[0].(map[string]any) {
				clone[k] = v
			}
			bound := map[string]any{}
			for k, v := range clone {
				bound[k] = v
			}
			bound["material"] = 0
			if boundFirst {
				doc["meshes"].([]any)[0].(map[string]any)["primitives"] = []any{bound, clone}
			} else {
				doc["meshes"].([]any)[0].(map[string]any)["primitives"] = []any{clone, bound}
			}
		})
		mesh, err := ParseGLB(data, "")
		if err != nil {
			t.Fatal(err)
		}
		if mesh.LossyExport == "" {
			t.Fatalf("boundFirst=%v: mixed primitives must refuse export", boundFirst)
		}
		if _, err := WriteGLB(mesh); err == nil {
			t.Fatalf("boundFirst=%v: no-weld export must refuse", boundFirst)
		}
		res, err := Weld(mesh, WeldOptions{ExplicitlySelected: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := WriteGLB(res.Mesh); err == nil {
			t.Fatalf("boundFirst=%v: welded export must refuse", boundFirst)
		}
	}
}
