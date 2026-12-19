// Package props creates and inspects static prop meshes (facet #128,
// M3.3). It is deliberately independent of the Sculta prop-creation and
// optional Hullyeah inspection tools and of the first-shot work (#127):
// those integrations consume this package's records, they do not gate it.
//
// A Mesh separates position vertices from triangle corners. Corners carry
// their own UV and normal, so welding coincident positions never destroys
// per-face normals or UV seams. Welding is opt-in per mesh: a mesh that was
// not explicitly selected is returned unchanged, so an intentionally split
// mesh keeps its split by default. A skinned actor is refused outright —
// welding it would be a destructive conversion.
package props

import (
	"errors"
	"fmt"
	"math"
)

// Vec3 is a position or normal in metres, right-handed, Y up.
type Vec3 [3]float64

// Vec2 is a UV coordinate.
type Vec2 [2]float64

// Corner is one triangle corner: a position-vertex index plus the UV and
// normal that corner alone owns. Seam marks a corner on an intentional
// split: its position vertex is never merged with a coincident vertex.
type Corner struct {
	Vertex int  `json:"vertex"`
	UV     Vec2 `json:"uv"`
	Normal Vec3 `json:"normal"`
	Seam   bool `json:"seam,omitempty"`
}

// Mesh is a static prop mesh. Skinned marks a skinned actor; such meshes
// are inspectable but never weldable.
type Mesh struct {
	Name    string `json:"name"`
	Skinned bool   `json:"skinned,omitempty"`
	// Deforming marks morph targets or animation: inspectable as a
	// static base shape, never weldable into a plain static record.
	Deforming bool `json:"deforming,omitempty"`
	// Material is the single supported material binding shared by
	// every primitive, preserved through GLB export. LossyExport
	// names why export would silently drop material/attribute data
	// outside the supported subset; such meshes stay inspectable
	// but export is refused.
	Material *Material `json:"material,omitempty"`
	// sawUnboundPrimitive remembers an unbound primitive during parse
	// so a later material-bound primitive is refused in either order.
	sawUnboundPrimitive bool
	LossyExport         string      `json:"lossy_export,omitempty"`
	Positions           []Vec3      `json:"positions"`
	Triangles           [][3]Corner `json:"triangles"`
}

// Material is the supported material subset: a single
// pbrMetallicRoughness binding with scalar factors, no textures.
type Material struct {
	Name            string     `json:"name,omitempty"`
	BaseColorFactor [4]float64 `json:"base_color_factor"`
	MetallicFactor  *float64   `json:"metallic_factor,omitempty"`
	RoughnessFactor *float64   `json:"roughness_factor,omitempty"`
	DoubleSided     bool       `json:"double_sided,omitempty"`
}

// Report is the inspection record for one mesh state.
type Report struct {
	Name      string `json:"name"`
	Skinned   bool   `json:"skinned"`
	Deforming bool   `json:"deforming"`
	// Vertices is the topology position count (kept for compatibility);
	// TopologyVertices names it explicitly. RenderVertices is the
	// serialized vertex count a GLB needs once split corner attributes
	// are honoured — for a seamed box, 8 topology vs 24 render. Corners
	// is 3*Triangles. The two counts must never be conflated.
	Vertices         int     `json:"vertices"`
	TopologyVertices int     `json:"topology_vertices"`
	RenderVertices   int     `json:"render_vertices"`
	Corners          int     `json:"corners"`
	Triangles        int     `json:"triangles"`
	BoundaryEdges    int     `json:"boundary_edges"`
	SeamCorners      int     `json:"seam_corners"`
	Volume           float64 `json:"volume"`
}

// WeldOptions gates welding. ExplicitlySelected must be true for any
// position to merge; the zero value preserves the mesh exactly.
type WeldOptions struct {
	ExplicitlySelected bool
	// Tolerance is the coincidence distance in metres. Zero means exact
	// coincidence only.
	Tolerance float64
}

// WeldResult pairs the resulting mesh with before/after inspection.
type WeldResult struct {
	Mesh   Mesh   `json:"mesh"`
	Before Report `json:"before"`
	After  Report `json:"after"`
	Welded bool   `json:"welded"`
}

// ErrSkinned is returned when welding a skinned actor is attempted.
var ErrSkinned = errors.New("props: refusing to weld a skinned actor")

// ErrDeforming is returned when welding a morph/animated input is attempted.
var ErrDeforming = errors.New("props: refusing to weld a deforming (morph target or animated) input as a static prop")

func (m Mesh) validate() error {
	if len(m.Positions) == 0 {
		return fmt.Errorf("props: mesh %q has no positions", m.Name)
	}
	if len(m.Triangles) == 0 {
		return fmt.Errorf("props: mesh %q has no triangles", m.Name)
	}
	for i, p := range m.Positions {
		for _, c := range p {
			if math.IsNaN(c) || math.IsInf(c, 0) {
				return fmt.Errorf("props: mesh %q position %d is not finite", m.Name, i)
			}
		}
	}
	for t, tri := range m.Triangles {
		for _, corner := range tri {
			if corner.Vertex < 0 || corner.Vertex >= len(m.Positions) {
				return fmt.Errorf("props: mesh %q triangle %d references vertex %d of %d",
					m.Name, t, corner.Vertex, len(m.Positions))
			}
		}
	}
	return nil
}

func (m Mesh) clone() Mesh {
	out := Mesh{Name: m.Name, Skinned: m.Skinned, Deforming: m.Deforming, Material: m.Material, LossyExport: m.LossyExport}
	out.Positions = append([]Vec3(nil), m.Positions...)
	out.Triangles = append([][3]Corner(nil), m.Triangles...)
	return out
}

// Inspect reports vertex/triangle counts, boundary edges (edges used by
// exactly one triangle), seam corners and signed volume. It never mutates
// the mesh, so the original file's record is preserved by construction.
func Inspect(m Mesh) (Report, error) {
	if err := m.validate(); err != nil {
		return Report{}, err
	}
	type edge [2]int
	uses := map[edge]int{}
	render := map[Corner]bool{}
	seams := 0
	volume := 0.0
	for _, tri := range m.Triangles {
		for i := 0; i < 3; i++ {
			a, b := tri[i].Vertex, tri[(i+1)%3].Vertex
			if a > b {
				a, b = b, a
			}
			uses[edge{a, b}]++
			render[tri[i]] = true
			if tri[i].Seam {
				seams++
			}
		}
		p, q, r := m.Positions[tri[0].Vertex], m.Positions[tri[1].Vertex], m.Positions[tri[2].Vertex]
		volume += dot(p, cross(q, r)) / 6
	}
	boundary := 0
	for _, n := range uses {
		if n == 1 {
			boundary++
		}
	}
	return Report{
		Name: m.Name, Skinned: m.Skinned, Deforming: m.Deforming,
		Vertices: len(m.Positions), TopologyVertices: len(m.Positions),
		RenderVertices: len(render), Corners: len(m.Triangles) * 3,
		Triangles:     len(m.Triangles),
		BoundaryEdges: boundary, SeamCorners: seams, Volume: volume,
	}, nil
}

// Weld merges coincident position vertices of an explicitly selected static
// mesh. Corner UVs, normals and seam flags are carried over unchanged, and
// a position vertex referenced by a seam corner is never merged, so
// intentional seams survive even a selected weld. Without explicit
// selection the mesh is returned unchanged (Welded=false). The input mesh
// is never mutated.
func Weld(m Mesh, opts WeldOptions) (WeldResult, error) {
	before, err := Inspect(m)
	if err != nil {
		return WeldResult{}, err
	}
	if m.Skinned {
		return WeldResult{}, fmt.Errorf("%w: %q", ErrSkinned, m.Name)
	}
	if m.Deforming {
		return WeldResult{}, fmt.Errorf("%w: %q", ErrDeforming, m.Name)
	}
	if !opts.ExplicitlySelected {
		return WeldResult{Mesh: m.clone(), Before: before, After: before}, nil
	}
	if opts.Tolerance < 0 || math.IsNaN(opts.Tolerance) {
		return WeldResult{}, fmt.Errorf("props: tolerance %v is not a distance", opts.Tolerance)
	}

	seamVertex := make([]bool, len(m.Positions))
	for _, tri := range m.Triangles {
		for _, corner := range tri {
			if corner.Seam {
				seamVertex[corner.Vertex] = true
			}
		}
	}

	remap := make([]int, len(m.Positions))
	var positions []Vec3
	var seamKept []bool // parallel to positions: seam-protected, absorbs nothing
	for i, p := range m.Positions {
		found := -1
		if !seamVertex[i] {
			for j, q := range positions {
				if seamKept[j] {
					continue
				}
				if dist(p, q) <= opts.Tolerance {
					found = j
					break
				}
			}
		}
		if found < 0 {
			found = len(positions)
			positions = append(positions, p)
			seamKept = append(seamKept, seamVertex[i])
		}
		remap[i] = found
	}

	out := Mesh{Name: m.Name, Material: m.Material, LossyExport: m.LossyExport, Positions: positions}
	out.Triangles = make([][3]Corner, len(m.Triangles))
	for t, tri := range m.Triangles {
		for i, corner := range tri {
			corner.Vertex = remap[corner.Vertex]
			out.Triangles[t][i] = corner
		}
	}
	after, err := Inspect(out)
	if err != nil {
		return WeldResult{}, err
	}
	return WeldResult{Mesh: out, Before: before, After: after, Welded: true}, nil
}

func dot(a, b Vec3) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func cross(a, b Vec3) Vec3 {
	return Vec3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func dist(a, b Vec3) float64 {
	dx, dy, dz := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// KnownBox returns the acceptance box: a unit cube authored as six split
// faces, 24 position vertices, 12 triangles, 24 boundary edges, volume 1.
// Each face owns its corners' UVs and face normal.
func KnownBox() Mesh {
	type face struct {
		normal  Vec3
		corners [4]Vec3
	}
	faces := []face{
		{Vec3{0, 0, 1}, [4]Vec3{{0, 0, 1}, {1, 0, 1}, {1, 1, 1}, {0, 1, 1}}},  // front
		{Vec3{0, 0, -1}, [4]Vec3{{1, 0, 0}, {0, 0, 0}, {0, 1, 0}, {1, 1, 0}}}, // back
		{Vec3{1, 0, 0}, [4]Vec3{{1, 0, 1}, {1, 0, 0}, {1, 1, 0}, {1, 1, 1}}},  // right
		{Vec3{-1, 0, 0}, [4]Vec3{{0, 0, 0}, {0, 0, 1}, {0, 1, 1}, {0, 1, 0}}}, // left
		{Vec3{0, 1, 0}, [4]Vec3{{0, 1, 1}, {1, 1, 1}, {1, 1, 0}, {0, 1, 0}}},  // top
		{Vec3{0, -1, 0}, [4]Vec3{{0, 0, 0}, {1, 0, 0}, {1, 0, 1}, {0, 0, 1}}}, // bottom
	}
	uvs := [4]Vec2{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
	m := Mesh{Name: "known-box"}
	for _, f := range faces {
		base := len(m.Positions)
		m.Positions = append(m.Positions, f.corners[:]...)
		corner := func(i int) Corner {
			return Corner{Vertex: base + i, UV: uvs[i], Normal: f.normal}
		}
		m.Triangles = append(m.Triangles,
			[3]Corner{corner(0), corner(1), corner(2)},
			[3]Corner{corner(0), corner(2), corner(3)})
	}
	return m
}
