package props

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// WriteGLB serializes a mesh record as a binary glTF prop that downstream
// GLB consumers (the scene player, Hullyeah, prop_inspect itself) can
// load directly. Corners are expanded to render vertices: corners that
// share position, UV, normal and seam flag share one serialized vertex,
// split corners stay split, so per-face normals and UV seams survive
// exactly. That means a welded box serializes as 24 render vertices over
// 8 topology positions — the topology count lives in the mesh record and
// Report, and is never claimed as a render-vertex count.
func WriteGLB(m Mesh) ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	if m.Skinned {
		return nil, fmt.Errorf("%w: %q", ErrSkinned, m.Name)
	}
	if m.Deforming {
		return nil, fmt.Errorf("%w: %q", ErrDeforming, m.Name)
	}
	if m.LossyExport != "" {
		return nil, fmt.Errorf("props: refusing lossy GLB export of %q: %s", m.Name, m.LossyExport)
	}
	type renderVertex struct {
		pos    Vec3
		normal Vec3
		uv     Vec2
	}
	index := map[Corner]int{}
	var verts []renderVertex
	var indices []uint32
	for _, tri := range m.Triangles {
		for _, corner := range tri {
			id, ok := index[corner]
			if !ok {
				id = len(verts)
				index[corner] = id
				verts = append(verts, renderVertex{
					pos: m.Positions[corner.Vertex], normal: corner.Normal, uv: corner.UV,
				})
			}
			indices = append(indices, uint32(id))
		}
	}
	var bin bytes.Buffer
	write := func(v any) { _ = binary.Write(&bin, binary.LittleEndian, v) }
	posOff := bin.Len()
	min, max := verts[0].pos, verts[0].pos
	for _, v := range verts {
		for i := 0; i < 3; i++ {
			write(float32(v.pos[i]))
			min[i] = math.Min(min[i], v.pos[i])
			max[i] = math.Max(max[i], v.pos[i])
		}
	}
	posLen := bin.Len() - posOff
	normOff := bin.Len()
	for _, v := range verts {
		for i := 0; i < 3; i++ {
			write(float32(v.normal[i]))
		}
	}
	normLen := bin.Len() - normOff
	uvOff := bin.Len()
	for _, v := range verts {
		write(float32(v.uv[0]))
		write(float32(v.uv[1]))
	}
	uvLen := bin.Len() - uvOff
	idxOff := bin.Len()
	for _, id := range indices {
		write(id)
	}
	idxLen := bin.Len() - idxOff

	name := m.Name
	if name == "" {
		name = "prop"
	}
	primitive := map[string]any{
		"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
		"indices":    3, "mode": 4,
	}
	doc := map[string]any{
		"asset":   map[string]any{"version": "2.0", "generator": "facet props"},
		"scene":   0,
		"scenes":  []any{map[string]any{"nodes": []int{0}}},
		"nodes":   []any{map[string]any{"mesh": 0, "name": name}},
		"meshes":  []any{map[string]any{"name": name, "primitives": []any{primitive}}},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": posOff, "byteLength": posLen},
			map[string]any{"buffer": 0, "byteOffset": normOff, "byteLength": normLen},
			map[string]any{"buffer": 0, "byteOffset": uvOff, "byteLength": uvLen},
			map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": idxLen},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": len(verts), "type": "VEC3",
				"min": []float64{min[0], min[1], min[2]}, "max": []float64{max[0], max[1], max[2]}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": len(verts), "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": len(verts), "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5125, "count": len(indices), "type": "SCALAR"},
		},
	}
	if m.Material != nil {
		pbr := map[string]any{"baseColorFactor": m.Material.BaseColorFactor}
		if m.Material.MetallicFactor != nil {
			pbr["metallicFactor"] = *m.Material.MetallicFactor
		}
		if m.Material.RoughnessFactor != nil {
			pbr["roughnessFactor"] = *m.Material.RoughnessFactor
		}
		material := map[string]any{"pbrMetallicRoughness": pbr}
		if m.Material.Name != "" {
			material["name"] = m.Material.Name
		}
		if m.Material.DoubleSided {
			material["doubleSided"] = true
		}
		doc["materials"] = []any{material}
		primitive["material"] = 0
	}
	jsonChunk, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := bin.Bytes()
	for len(binChunk)%4 != 0 {
		binChunk = append(binChunk, 0)
	}
	var out bytes.Buffer
	for _, v := range []uint32{0x46546C67, 2,
		uint32(12 + 8 + len(jsonChunk) + 8 + len(binChunk)),
		uint32(len(jsonChunk)), 0x4E4F534A} {
		_ = binary.Write(&out, binary.LittleEndian, v)
	}
	out.Write(jsonChunk)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(binChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942))
	out.Write(binChunk)
	return out.Bytes(), nil
}
