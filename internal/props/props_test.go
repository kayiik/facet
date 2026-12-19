package props

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

// Acceptance (#128): the known box welds 24 vertices to 8 and 24 boundary
// edges to zero, with the same 12 triangles and volume.
func TestKnownBoxWeld(t *testing.T) {
	box := KnownBox()
	before, err := Inspect(box)
	if err != nil {
		t.Fatal(err)
	}
	if before.Vertices != 24 || before.BoundaryEdges != 24 || before.Triangles != 12 {
		t.Fatalf("before = %+v, want 24 vertices / 24 boundary / 12 triangles", before)
	}
	if math.Abs(before.Volume-1) > 1e-9 {
		t.Fatalf("before volume = %v, want 1", before.Volume)
	}

	res, err := Weld(box, WeldOptions{ExplicitlySelected: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Welded {
		t.Fatal("selected weld must report Welded")
	}
	if res.After.Vertices != 8 || res.After.BoundaryEdges != 0 || res.After.Triangles != 12 {
		t.Fatalf("after = %+v, want 8 vertices / 0 boundary / 12 triangles", res.After)
	}
	if math.Abs(res.After.Volume-before.Volume) > 1e-9 {
		t.Fatalf("volume changed: %v -> %v", before.Volume, res.After.Volume)
	}
	// Corner UVs and normals survive welding unchanged, in order.
	for i := range box.Triangles {
		for j := range box.Triangles[i] {
			got, want := res.Mesh.Triangles[i][j], box.Triangles[i][j]
			if got.UV != want.UV || got.Normal != want.Normal {
				t.Fatalf("triangle %d corner %d attributes changed: %+v -> %+v", i, j, want, got)
			}
		}
	}
	// The original is preserved: welding never mutates its input.
	if !reflect.DeepEqual(box, KnownBox()) {
		t.Fatal("input mesh was mutated by Weld")
	}
}

// An intentionally split mesh stays unchanged by default (no selection).
func TestSplitMeshUnchangedByDefault(t *testing.T) {
	box := KnownBox()
	res, err := Weld(box, WeldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Welded {
		t.Fatal("unselected mesh must not weld")
	}
	if !reflect.DeepEqual(res.Mesh, box) {
		t.Fatal("unselected mesh changed")
	}
	if res.After.Vertices != 24 || res.After.BoundaryEdges != 24 {
		t.Fatalf("after = %+v, want the split preserved", res.After)
	}
}

// Intentional seams survive even an explicitly selected weld: seam corners'
// vertices are never merged, so the seam stays a boundary.
func TestIntentionalSeamPreservedWhenSelected(t *testing.T) {
	box := KnownBox()
	// Mark the front face (first two triangles) as an intentional seam.
	for i := 0; i < 2; i++ {
		for j := range box.Triangles[i] {
			box.Triangles[i][j].Seam = true
		}
	}
	res, err := Weld(box, WeldOptions{ExplicitlySelected: true})
	if err != nil {
		t.Fatal(err)
	}
	// Front face keeps its 4 vertices; the other five faces weld to the
	// remaining corners. No vertex may be shared between front and rest.
	front := map[int]bool{}
	for i := 0; i < 2; i++ {
		for _, c := range res.Mesh.Triangles[i] {
			front[c.Vertex] = true
			if !c.Seam {
				t.Fatal("seam flag lost in weld")
			}
		}
	}
	if len(front) != 4 {
		t.Fatalf("front face has %d vertices after weld, want its 4 seam vertices kept", len(front))
	}
	for i := 2; i < len(res.Mesh.Triangles); i++ {
		for _, c := range res.Mesh.Triangles[i] {
			if front[c.Vertex] {
				t.Fatalf("triangle %d merged into seam vertex %d", i, c.Vertex)
			}
		}
	}
	if res.After.BoundaryEdges == 0 {
		t.Fatal("seam must remain a boundary after welding")
	}
	if math.Abs(res.After.Volume-1) > 1e-9 || res.After.Triangles != 12 {
		t.Fatalf("after = %+v, want volume 1 and 12 triangles", res.After)
	}
}

// A skinned actor is refused, selected or not.
func TestSkinnedActorRefused(t *testing.T) {
	actor := KnownBox()
	actor.Name = "actor"
	actor.Skinned = true
	for _, opts := range []WeldOptions{{}, {ExplicitlySelected: true}} {
		if _, err := Weld(actor, opts); !errors.Is(err, ErrSkinned) {
			t.Fatalf("opts %+v: err = %v, want ErrSkinned", opts, err)
		}
	}
	// Inspection of a skinned actor is still allowed.
	if _, err := Inspect(actor); err != nil {
		t.Fatalf("inspect skinned: %v", err)
	}
}

// Negative controls: broken meshes are rejected, not silently repaired.
func TestInspectRejectsBrokenMesh(t *testing.T) {
	cases := map[string]Mesh{
		"no positions": {Name: "x"},
		"no triangles": {Name: "x", Positions: []Vec3{{0, 0, 0}}},
		"bad index": {Name: "x", Positions: []Vec3{{0, 0, 0}},
			Triangles: [][3]Corner{{{Vertex: 0}, {Vertex: 0}, {Vertex: 7}}}},
		"non-finite": {Name: "x", Positions: []Vec3{{math.NaN(), 0, 0}},
			Triangles: [][3]Corner{{{Vertex: 0}, {Vertex: 0}, {Vertex: 0}}}},
	}
	for name, m := range cases {
		if _, err := Inspect(m); err == nil {
			t.Errorf("%s: Inspect succeeded, want error", name)
		}
		if _, err := Weld(m, WeldOptions{ExplicitlySelected: true}); err == nil {
			t.Errorf("%s: Weld succeeded, want error", name)
		}
	}
}

// Tolerance welds near-coincident vertices only when asked.
func TestTolerance(t *testing.T) {
	box := KnownBox()
	box.Positions[1][0] += 0.001 // one front corner nudged 1mm
	exact, err := Weld(box, WeldOptions{ExplicitlySelected: true})
	if err != nil {
		t.Fatal(err)
	}
	if exact.After.Vertices != 9 {
		t.Fatalf("exact weld vertices = %d, want 9 (nudged corner stays apart)", exact.After.Vertices)
	}
	near, err := Weld(box, WeldOptions{ExplicitlySelected: true, Tolerance: 0.01})
	if err != nil {
		t.Fatal(err)
	}
	if near.After.Vertices != 8 || near.After.BoundaryEdges != 0 {
		t.Fatalf("tolerance weld = %+v, want 8 vertices / 0 boundary", near.After)
	}
	if _, err := Weld(box, WeldOptions{ExplicitlySelected: true, Tolerance: -1}); err == nil {
		t.Fatal("negative tolerance must be rejected")
	}
}
