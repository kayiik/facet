package props

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// Minimal binary glTF (GLB) reading for static props (facet #128 follow-up).
//
// This is deliberately not a general glTF importer: it reads the triangle
// primitives of every mesh in the default scene (or every mesh when there
// is no scene), applying node transforms, and turns them into one Mesh
// record whose corners own their UV and normal — exactly the record Weld
// and Inspect work on, so an exported asset can be measured and welded
// without losing per-face normals or UV seams. Skins (a skins array or
// JOINTS_0 attributes) mark the mesh Skinned, so Weld refuses it.
//
// Refused rather than guessed: external buffers, sparse accessors,
// non-triangle primitive modes, and attribute component types other than
// float32 positions/normals/UVs and integer indices.

type glbDocument struct {
	Scene  *int `json:"scene"`
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes []struct {
		Mesh        *int      `json:"mesh"`
		Children    []int     `json:"children"`
		Name        string    `json:"name"`
		Matrix      []float64 `json:"matrix"`
		Translation []float64 `json:"translation"`
		Rotation    []float64 `json:"rotation"`
		Scale       []float64 `json:"scale"`
		Skin        *int      `json:"skin"`
		Weights     []float64 `json:"weights"`
	} `json:"nodes"`
	Meshes []struct {
		Name       string    `json:"name"`
		Weights    []float64 `json:"weights"`
		Primitives []struct {
			Attributes map[string]int   `json:"attributes"`
			Indices    *int             `json:"indices"`
			Mode       *int             `json:"mode"`
			Targets    []map[string]int `json:"targets"`
			Material   *int             `json:"material"`
		} `json:"primitives"`
	} `json:"meshes"`
	Animations []json.RawMessage            `json:"animations"`
	Materials  []map[string]json.RawMessage `json:"materials"`
	Skins      []json.RawMessage            `json:"skins"`
	Buffers    []struct {
		URI        string `json:"uri"`
		ByteLength int    `json:"byteLength"`
	} `json:"buffers"`
	BufferViews []struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
	Accessors []struct {
		BufferView    *int            `json:"bufferView"`
		ByteOffset    int             `json:"byteOffset"`
		ComponentType int             `json:"componentType"`
		Count         int             `json:"count"`
		Type          string          `json:"type"`
		Sparse        json.RawMessage `json:"sparse"`
	} `json:"accessors"`
}

// ParseGLB reads one binary glTF asset into a Mesh record. name names the
// record; empty falls back to the first mesh or node name, then "prop".
func ParseGLB(data []byte, name string) (Mesh, error) {
	doc, bin, err := splitGLB(data)
	if err != nil {
		return Mesh{}, err
	}
	if len(doc.Buffers) > 0 && doc.Buffers[0].URI != "" {
		return Mesh{}, fmt.Errorf("props: GLB with an external buffer (%q) is not a self-contained prop", doc.Buffers[0].URI)
	}
	if len(doc.Meshes) == 0 {
		return Mesh{}, fmt.Errorf("props: GLB contains no meshes")
	}

	mesh := Mesh{Name: name, Skinned: len(doc.Skins) > 0, Deforming: len(doc.Animations) > 0}

	// Collect (mesh index, world transform) pairs from the default scene;
	// without a scene, every mesh at identity.
	type placement struct {
		mesh int
		xf   mat4
	}
	var placements []placement
	// Scene selection is never guessed silently: an explicit default
	// scene is used as declared; a single scene with no selector is
	// that scene (transforms applied); several scenes with no selector
	// is ambiguous and refused; no scenes at all means every mesh at
	// identity. An out-of-range selector is refused, not ignored.
	sceneIndex := -1
	switch {
	case doc.Scene != nil:
		if *doc.Scene < 0 || *doc.Scene >= len(doc.Scenes) {
			return Mesh{}, fmt.Errorf("props: GLB default scene %d of %d scenes", *doc.Scene, len(doc.Scenes))
		}
		sceneIndex = *doc.Scene
	case len(doc.Scenes) == 1:
		sceneIndex = 0
	case len(doc.Scenes) > 1:
		return Mesh{}, fmt.Errorf("props: GLB has %d scenes and no default scene selector; refusing to guess which transforms apply", len(doc.Scenes))
	}
	if sceneIndex >= 0 {
		var walk func(node int, parent mat4, depth int) error
		walk = func(node int, parent mat4, depth int) error {
			if depth > 64 {
				return fmt.Errorf("props: GLB node tree is deeper than 64 levels")
			}
			if node < 0 || node >= len(doc.Nodes) {
				return fmt.Errorf("props: GLB scene references node %d of %d", node, len(doc.Nodes))
			}
			n := doc.Nodes[node]
			xf := parent.mul(nodeMatrix(n.Matrix, n.Translation, n.Rotation, n.Scale))
			if n.Skin != nil {
				mesh.Skinned = true
			}
			if len(n.Weights) > 0 {
				mesh.Deforming = true
			}
			if n.Mesh != nil {
				if mesh.Name == "" {
					mesh.Name = firstNonEmpty(n.Name, doc.meshName(*n.Mesh))
				}
				placements = append(placements, placement{*n.Mesh, xf})
			}
			for _, child := range n.Children {
				if err := walk(child, xf, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		for _, root := range doc.Scenes[sceneIndex].Nodes {
			if err := walk(root, identity4(), 0); err != nil {
				return Mesh{}, err
			}
		}
	} else {
		for i := range doc.Meshes {
			placements = append(placements, placement{i, identity4()})
		}
	}
	if len(placements) == 0 {
		return Mesh{}, fmt.Errorf("props: GLB default scene contains no mesh")
	}
	if mesh.Name == "" {
		mesh.Name = firstNonEmpty(doc.meshName(placements[0].mesh), "prop")
	}

	for _, p := range placements {
		if p.mesh < 0 || p.mesh >= len(doc.Meshes) {
			return Mesh{}, fmt.Errorf("props: GLB references mesh %d of %d", p.mesh, len(doc.Meshes))
		}
		if len(doc.Meshes[p.mesh].Weights) > 0 {
			mesh.Deforming = true
		}
		for _, prim := range doc.Meshes[p.mesh].Primitives {
			if len(prim.Targets) > 0 {
				mesh.Deforming = true
			}
			if prim.Mode != nil && *prim.Mode != 4 {
				return Mesh{}, fmt.Errorf("props: GLB primitive mode %d is not triangles", *prim.Mode)
			}
			if _, ok := prim.Attributes["JOINTS_0"]; ok {
				mesh.Skinned = true
			}
			for attr := range prim.Attributes {
				switch attr {
				case "POSITION", "NORMAL", "TEXCOORD_0", "JOINTS_0", "WEIGHTS_0":
				default:
					if mesh.LossyExport == "" {
						mesh.LossyExport = fmt.Sprintf("attribute %s is outside the supported static-prop subset", attr)
					}
				}
			}
			if err := doc.bindMaterial(&mesh, prim.Material); err != nil {
				return Mesh{}, err
			}
			posIdx, ok := prim.Attributes["POSITION"]
			if !ok {
				return Mesh{}, fmt.Errorf("props: GLB primitive has no POSITION attribute")
			}
			positions, err := doc.floatAccessor(bin, posIdx, 3)
			if err != nil {
				return Mesh{}, err
			}
			var normals, uvs [][]float64
			if idx, ok := prim.Attributes["NORMAL"]; ok {
				if normals, err = doc.floatAccessor(bin, idx, 3); err != nil {
					return Mesh{}, err
				}
			}
			if idx, ok := prim.Attributes["TEXCOORD_0"]; ok {
				if uvs, err = doc.floatAccessor(bin, idx, 2); err != nil {
					return Mesh{}, err
				}
			}
			var indices []int
			if prim.Indices != nil {
				if indices, err = doc.indexAccessor(bin, *prim.Indices); err != nil {
					return Mesh{}, err
				}
			} else {
				indices = make([]int, len(positions))
				for i := range indices {
					indices[i] = i
				}
			}
			if len(indices)%3 != 0 {
				return Mesh{}, fmt.Errorf("props: GLB primitive has %d indices, not a multiple of 3", len(indices))
			}
			base := len(mesh.Positions)
			for _, pos := range positions {
				mesh.Positions = append(mesh.Positions, p.xf.applyPoint(Vec3{pos[0], pos[1], pos[2]}))
			}
			for t := 0; t < len(indices); t += 3 {
				var tri [3]Corner
				for c := 0; c < 3; c++ {
					vi := indices[t+c]
					if vi < 0 || vi >= len(positions) {
						return Mesh{}, fmt.Errorf("props: GLB index %d references vertex %d of %d", t+c, vi, len(positions))
					}
					corner := Corner{Vertex: base + vi}
					if vi < len(normals) {
						n := normals[vi]
						corner.Normal = p.xf.applyNormal(Vec3{n[0], n[1], n[2]})
					}
					if vi < len(uvs) {
						corner.UV = Vec2{uvs[vi][0], uvs[vi][1]}
					}
					tri[c] = corner
				}
				mesh.Triangles = append(mesh.Triangles, tri)
			}
		}
	}
	if err := mesh.validate(); err != nil {
		return Mesh{}, err
	}
	return mesh, nil
}

func (d *glbDocument) meshName(i int) string {
	if i >= 0 && i < len(d.Meshes) {
		return d.Meshes[i].Name
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// splitGLB separates the JSON document and the binary buffer of a GLB.
func splitGLB(data []byte) (*glbDocument, []byte, error) {
	if len(data) < 20 || binary.LittleEndian.Uint32(data[0:4]) != 0x46546C67 {
		return nil, nil, fmt.Errorf("props: not a binary glTF (GLB) file")
	}
	if version := binary.LittleEndian.Uint32(data[4:8]); version != 2 {
		return nil, nil, fmt.Errorf("props: GLB version %d is not supported, want 2", version)
	}
	if declared := int(binary.LittleEndian.Uint32(data[8:12])); declared > len(data) {
		return nil, nil, fmt.Errorf("props: GLB declares %d bytes but holds %d", declared, len(data))
	}
	var doc *glbDocument
	var bin []byte
	for off := 12; off+8 <= len(data); {
		length := int(binary.LittleEndian.Uint32(data[off : off+4]))
		kind := binary.LittleEndian.Uint32(data[off+4 : off+8])
		off += 8
		if length < 0 || off+length > len(data) {
			return nil, nil, fmt.Errorf("props: GLB chunk overruns the file")
		}
		chunk := data[off : off+length]
		switch kind {
		case 0x4E4F534A: // JSON
			doc = &glbDocument{}
			if err := json.Unmarshal(chunk, doc); err != nil {
				return nil, nil, fmt.Errorf("props: GLB JSON chunk is not a glTF document: %w", err)
			}
		case 0x004E4942: // BIN\0
			bin = chunk
		}
		off += length
	}
	if doc == nil {
		return nil, nil, fmt.Errorf("props: GLB has no JSON chunk")
	}
	return doc, bin, nil
}

// accessorBytes returns the raw bytes of one accessor's elements and the
// stride between them, refusing anything this reader does not understand.
func (d *glbDocument) accessorBytes(bin []byte, idx int) (raw []byte, stride, count, componentType int, err error) {
	if idx < 0 || idx >= len(d.Accessors) {
		return nil, 0, 0, 0, fmt.Errorf("props: GLB accessor %d of %d", idx, len(d.Accessors))
	}
	a := d.Accessors[idx]
	if len(a.Sparse) > 0 {
		return nil, 0, 0, 0, fmt.Errorf("props: GLB sparse accessor %d is not supported", idx)
	}
	if a.BufferView == nil {
		return nil, 0, 0, 0, fmt.Errorf("props: GLB accessor %d has no bufferView", idx)
	}
	if *a.BufferView < 0 || *a.BufferView >= len(d.BufferViews) {
		return nil, 0, 0, 0, fmt.Errorf("props: GLB bufferView %d of %d", *a.BufferView, len(d.BufferViews))
	}
	view := d.BufferViews[*a.BufferView]
	if view.Buffer != 0 {
		return nil, 0, 0, 0, fmt.Errorf("props: GLB buffer %d is external; only the embedded buffer is read", view.Buffer)
	}
	start := view.ByteOffset + a.ByteOffset
	if start < 0 || view.ByteOffset+view.ByteLength > len(bin) || start > len(bin) {
		return nil, 0, 0, 0, fmt.Errorf("props: GLB accessor %d overruns the binary buffer", idx)
	}
	return bin[start : view.ByteOffset+view.ByteLength], view.ByteStride, a.Count, a.ComponentType, nil
}

func (d *glbDocument) floatAccessor(bin []byte, idx, components int) ([][]float64, error) {
	raw, stride, count, componentType, err := d.accessorBytes(bin, idx)
	if err != nil {
		return nil, err
	}
	if componentType != 5126 { // float32
		return nil, fmt.Errorf("props: GLB accessor %d componentType %d is not float32", idx, componentType)
	}
	elem := components * 4
	if stride == 0 {
		stride = elem
	}
	if stride < elem || count < 0 || (count > 0 && (count-1)*stride+elem > len(raw)) {
		return nil, fmt.Errorf("props: GLB accessor %d overruns its bufferView", idx)
	}
	out := make([][]float64, count)
	for i := 0; i < count; i++ {
		row := make([]float64, components)
		for c := 0; c < components; c++ {
			bits := binary.LittleEndian.Uint32(raw[i*stride+c*4:])
			row[c] = float64(math.Float32frombits(bits))
		}
		out[i] = row
	}
	return out, nil
}

func (d *glbDocument) indexAccessor(bin []byte, idx int) ([]int, error) {
	raw, stride, count, componentType, err := d.accessorBytes(bin, idx)
	if err != nil {
		return nil, err
	}
	var size int
	switch componentType {
	case 5121: // uint8
		size = 1
	case 5123: // uint16
		size = 2
	case 5125: // uint32
		size = 4
	default:
		return nil, fmt.Errorf("props: GLB index accessor %d componentType %d is not an integer type", idx, componentType)
	}
	if stride == 0 {
		stride = size
	}
	if stride < size || count < 0 || (count > 0 && (count-1)*stride+size > len(raw)) {
		return nil, fmt.Errorf("props: GLB index accessor %d overruns its bufferView", idx)
	}
	out := make([]int, count)
	for i := 0; i < count; i++ {
		switch size {
		case 1:
			out[i] = int(raw[i*stride])
		case 2:
			out[i] = int(binary.LittleEndian.Uint16(raw[i*stride:]))
		case 4:
			out[i] = int(binary.LittleEndian.Uint32(raw[i*stride:]))
		}
	}
	return out, nil
}

// mat4 is a column-major 4x4 transform, as glTF stores node matrices.
type mat4 [16]float64

func identity4() mat4 {
	return mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}

func (a mat4) mul(b mat4) mat4 {
	var out mat4
	for col := 0; col < 4; col++ {
		for row := 0; row < 4; row++ {
			sum := 0.0
			for k := 0; k < 4; k++ {
				sum += a[k*4+row] * b[col*4+k]
			}
			out[col*4+row] = sum
		}
	}
	return out
}

func (m mat4) applyPoint(p Vec3) Vec3 {
	return Vec3{
		m[0]*p[0] + m[4]*p[1] + m[8]*p[2] + m[12],
		m[1]*p[0] + m[5]*p[1] + m[9]*p[2] + m[13],
		m[2]*p[0] + m[6]*p[1] + m[10]*p[2] + m[14],
	}
}

// applyNormal transforms a direction by the inverse-transpose of the upper
// 3x3 (its cofactor matrix, up to scale) and renormalises.
func (m mat4) applyNormal(n Vec3) Vec3 {
	// Rows of the upper 3x3.
	r0 := Vec3{m[0], m[4], m[8]}
	r1 := Vec3{m[1], m[5], m[9]}
	r2 := Vec3{m[2], m[6], m[10]}
	// Rows of the cofactor matrix are cross products of row pairs;
	// the inverse-transpose is cofactor/determinant, so each output
	// component is the dot of one cofactor row with the normal.
	// (Applying the rows as columns transposes the cofactor and
	// rotates normals the wrong way.) A negative determinant
	// (reflection) flips the sign back.
	c0 := cross(r1, r2)
	c1 := cross(r2, r0)
	c2 := cross(r0, r1)
	out := Vec3{dot(c0, n), dot(c1, n), dot(c2, n)}
	if det := dot(r0, c0); det < 0 {
		out = Vec3{-out[0], -out[1], -out[2]}
	}
	if length := math.Sqrt(dot(out, out)); length > 0 {
		out = Vec3{out[0] / length, out[1] / length, out[2] / length}
	}
	return out
}

// nodeMatrix composes a node's matrix, or its translation/rotation/scale.
func nodeMatrix(matrix, translation, rotation, scale []float64) mat4 {
	if len(matrix) == 16 {
		var m mat4
		copy(m[:], matrix)
		return m
	}
	t := Vec3{}
	if len(translation) == 3 {
		t = Vec3{translation[0], translation[1], translation[2]}
	}
	s := Vec3{1, 1, 1}
	if len(scale) == 3 {
		s = Vec3{scale[0], scale[1], scale[2]}
	}
	x, y, z, w := 0.0, 0.0, 0.0, 1.0
	if len(rotation) == 4 {
		x, y, z, w = rotation[0], rotation[1], rotation[2], rotation[3]
	}
	// Rotation matrix (row-major terms), then scale columns, set translation.
	r := [9]float64{
		1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w),
		2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w),
		2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y),
	}
	return mat4{
		r[0] * s[0], r[3] * s[0], r[6] * s[0], 0,
		r[1] * s[1], r[4] * s[1], r[7] * s[1], 0,
		r[2] * s[2], r[5] * s[2], r[8] * s[2], 0,
		t[0], t[1], t[2], 1,
	}
}

// bindMaterial records a primitive's material binding in the supported
// subset: one shared pbrMetallicRoughness material with scalar factors
// and no textures/extensions. Anything else marks the mesh lossy for
// export (still inspectable) instead of silently dropping it.
func (d *glbDocument) bindMaterial(mesh *Mesh, idx *int) error {
	if idx == nil {
		mesh.sawUnboundPrimitive = true
		if mesh.Material != nil && mesh.LossyExport == "" {
			mesh.LossyExport = "primitives mix material-bound and unbound geometry"
		}
		return nil
	}
	if *idx < 0 || *idx >= len(d.Materials) {
		return fmt.Errorf("props: GLB material %d of %d", *idx, len(d.Materials))
	}
	raw := d.Materials[*idx]
	mat := &Material{BaseColorFactor: [4]float64{1, 1, 1, 1}}
	lossy := ""
	for key, value := range raw {
		switch key {
		case "name":
			_ = json.Unmarshal(value, &mat.Name)
		case "doubleSided":
			_ = json.Unmarshal(value, &mat.DoubleSided)
		case "alphaMode":
			var mode string
			_ = json.Unmarshal(value, &mode)
			if mode != "" && mode != "OPAQUE" {
				lossy = "material alphaMode " + mode + " is outside the supported subset"
			}
		case "pbrMetallicRoughness":
			var pbr map[string]json.RawMessage
			if err := json.Unmarshal(value, &pbr); err != nil {
				lossy = "material pbrMetallicRoughness is not an object"
				break
			}
			for pk, pv := range pbr {
				switch pk {
				case "baseColorFactor":
					var rgba [4]float64
					if err := json.Unmarshal(pv, &rgba); err == nil {
						mat.BaseColorFactor = rgba
					} else {
						lossy = "material baseColorFactor is not RGBA"
					}
				case "metallicFactor":
					var f float64
					if err := json.Unmarshal(pv, &f); err == nil {
						mat.MetallicFactor = &f
					}
				case "roughnessFactor":
					var f float64
					if err := json.Unmarshal(pv, &f); err == nil {
						mat.RoughnessFactor = &f
					}
				default:
					lossy = "material pbrMetallicRoughness." + pk + " (texture or extension) is outside the supported subset"
				}
			}
		default:
			lossy = "material field " + key + " is outside the supported subset"
		}
	}
	if lossy != "" {
		if mesh.LossyExport == "" {
			mesh.LossyExport = lossy
		}
		return nil
	}
	if mesh.sawUnboundPrimitive && mesh.LossyExport == "" {
		mesh.LossyExport = "primitives mix material-bound and unbound geometry"
	}
	if mesh.Material == nil {
		mesh.Material = mat
		return nil
	}
	a, b := mesh.Material, mat
	same := a.Name == b.Name && a.BaseColorFactor == b.BaseColorFactor &&
		a.DoubleSided == b.DoubleSided &&
		(a.MetallicFactor == nil) == (b.MetallicFactor == nil) &&
		(a.RoughnessFactor == nil) == (b.RoughnessFactor == nil)
	if same && a.MetallicFactor != nil {
		same = *a.MetallicFactor == *b.MetallicFactor
	}
	if same && a.RoughnessFactor != nil {
		same = *a.RoughnessFactor == *b.RoughnessFactor
	}
	if !same && mesh.LossyExport == "" {
		mesh.LossyExport = "multiple distinct materials are outside the supported single-material subset"
	}
	return nil
}
