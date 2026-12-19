package props

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"testing"
)

// buildGLB packs a Mesh as a binary glTF with POSITION/NORMAL/TEXCOORD_0
// and uint16 indices, the shape forma exports (plus UVs). Options add a
// skin or a node translation.
func buildGLB(t *testing.T, m Mesh, skinned bool, translation []float64) []byte {
	t.Helper()
	var bin bytes.Buffer
	writeFloats := func(rows int, get func(i int) []float64) (offset, length int) {
		offset = bin.Len()
		for i := 0; i < rows; i++ {
			for _, v := range get(i) {
				_ = binary.Write(&bin, binary.LittleEndian, float32(v))
			}
		}
		return offset, bin.Len() - offset
	}
	// Per-vertex attributes: expand corners back to vertices by taking
	// each position vertex's first corner normal/UV (KnownBox faces own
	// their vertices, so this is exact for the test mesh).
	normals := make([]Vec3, len(m.Positions))
	uvs := make([]Vec2, len(m.Positions))
	for _, tri := range m.Triangles {
		for _, c := range tri {
			normals[c.Vertex] = c.Normal
			uvs[c.Vertex] = c.UV
		}
	}
	posOff, posLen := writeFloats(len(m.Positions), func(i int) []float64 {
		p := m.Positions[i]
		return []float64{p[0], p[1], p[2]}
	})
	normOff, normLen := writeFloats(len(normals), func(i int) []float64 {
		n := normals[i]
		return []float64{n[0], n[1], n[2]}
	})
	uvOff, uvLen := writeFloats(len(uvs), func(i int) []float64 {
		return []float64{uvs[i][0], uvs[i][1]}
	})
	idxOff := bin.Len()
	for _, tri := range m.Triangles {
		for _, c := range tri {
			_ = binary.Write(&bin, binary.LittleEndian, uint16(c.Vertex))
		}
	}
	idxLen := bin.Len() - idxOff

	node := map[string]any{"mesh": 0, "name": m.Name}
	if translation != nil {
		node["translation"] = translation
	}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{node},
		"meshes": []any{map[string]any{"name": m.Name, "primitives": []any{
			map[string]any{
				"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
				"indices":    3, "mode": 4,
			},
		}}},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": posOff, "byteLength": posLen},
			map[string]any{"buffer": 0, "byteOffset": normOff, "byteLength": normLen},
			map[string]any{"buffer": 0, "byteOffset": uvOff, "byteLength": uvLen},
			map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": idxLen},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": len(m.Positions), "type": "VEC3"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": len(normals), "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": len(uvs), "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5123, "count": len(m.Triangles) * 3, "type": "SCALAR"},
		},
	}
	if skinned {
		doc["skins"] = []any{map[string]any{"joints": []int{0}}}
		node["skin"] = 0
	}
	jsonChunk, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := bin.Bytes()
	for len(binChunk)%4 != 0 {
		binChunk = append(binChunk, 0)
	}
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x46546C67))
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(12+8+len(jsonChunk)+8+len(binChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jsonChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A))
	out.Write(jsonChunk)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(binChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942))
	out.Write(binChunk)
	return out.Bytes()
}

// The exported known box parses back to the split mesh, and a selected
// weld of the parsed record keeps every corner's normal and UV.
func TestParseGLBKnownBoxWeld(t *testing.T) {
	mesh, err := ParseGLB(buildGLB(t, KnownBox(), false, nil), "")
	if err != nil {
		t.Fatal(err)
	}
	if mesh.Name != "known-box" || mesh.Skinned {
		t.Fatalf("mesh = %+v", mesh)
	}
	before, err := Inspect(mesh)
	if err != nil {
		t.Fatal(err)
	}
	if before.Vertices != 24 || before.BoundaryEdges != 24 || before.Triangles != 12 ||
		math.Abs(before.Volume-1) > 1e-6 {
		t.Fatalf("before = %+v, want 24/24/12/volume 1", before)
	}
	// Default: unselected, the split mesh is preserved exactly.
	kept, err := Weld(mesh, WeldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if kept.Welded || kept.After != before {
		t.Fatalf("unselected weld changed the mesh: %+v", kept.After)
	}
	res, err := Weld(mesh, WeldOptions{ExplicitlySelected: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.After.Vertices != 8 || res.After.BoundaryEdges != 0 ||
		res.After.Triangles != 12 || math.Abs(res.After.Volume-1) > 1e-6 {
		t.Fatalf("after = %+v, want 8/0/12/volume 1", res.After)
	}
	for i := range mesh.Triangles {
		for j := range mesh.Triangles[i] {
			a, b := mesh.Triangles[i][j], res.Mesh.Triangles[i][j]
			if a.Normal != b.Normal || a.UV != b.UV {
				t.Fatalf("corner %d/%d normal/UV changed: %+v -> %+v", i, j, a, b)
			}
		}
	}
}

// A skinned GLB is inspectable but its weld is refused.
func TestParseGLBSkinnedRefused(t *testing.T) {
	mesh, err := ParseGLB(buildGLB(t, KnownBox(), true, nil), "")
	if err != nil {
		t.Fatal(err)
	}
	if !mesh.Skinned {
		t.Fatal("skinned GLB must parse as Skinned")
	}
	if _, err := Inspect(mesh); err != nil {
		t.Fatal(err)
	}
	if _, err := Weld(mesh, WeldOptions{ExplicitlySelected: true}); !errors.Is(err, ErrSkinned) {
		t.Fatalf("weld error = %v, want ErrSkinned", err)
	}
}

// Node translation is applied to positions; volume is unchanged.
func TestParseGLBNodeTransform(t *testing.T) {
	mesh, err := ParseGLB(buildGLB(t, KnownBox(), false, []float64{10, 0, 0}), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range mesh.Positions {
		if p[0] < 10 || p[0] > 11 {
			t.Fatalf("position %v not translated", p)
		}
	}
	report, err := Inspect(mesh)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(report.Volume-1) > 1e-6 {
		t.Fatalf("volume = %v, want 1", report.Volume)
	}
}

func TestParseGLBRefusals(t *testing.T) {
	if _, err := ParseGLB([]byte("not a glb"), ""); err == nil {
		t.Fatal("non-GLB must be refused")
	}
	good := buildGLB(t, KnownBox(), false, nil)
	if _, err := ParseGLB(good[:len(good)-10], ""); err == nil {
		t.Fatal("truncated GLB must be refused")
	}
}
