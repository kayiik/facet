package props

import (
	"math"
	"testing"
)

// Regression pins for PR #167 defect 4 (rotated-node normals wrong on
// re-export while corners_preserved:true was returned). The earlier pin
// used axis-aligned box normals under single-axis transforms, where a
// transposed cofactor matrix can agree with the true inverse-transpose.
// These tests use diagonal normals and combined rotation*scale
// transforms, and compare against an independently computed
// inverse-transpose (explicit 3x3 inversion), never against the record
// itself.

// inverseTransposeNormal computes normalize((A^-1)^T n) for the upper
// 3x3 A of m by explicit adjugate inversion — independent of the
// cross-product formulation in applyNormal.
func inverseTransposeNormal(m mat4, n Vec3) Vec3 {
	// Row-major A[i][j] = m[j*4+i].
	a := [3][3]float64{
		{m[0], m[4], m[8]},
		{m[1], m[5], m[9]},
		{m[2], m[6], m[10]},
	}
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) -
		a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) +
		a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	// Cofactor matrix C; inverse = C^T/det, inverse-transpose = C/det.
	// Taking the minor's rows/columns in cyclic order (i+1, i+2)
	// already carries the cofactor sign, so no extra negation applies.
	var c [3][3]float64
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r1, r2 := (i+1)%3, (i+2)%3
			c1, c2 := (j+1)%3, (j+2)%3
			c[i][j] = a[r1][c1]*a[r2][c2] - a[r1][c2]*a[r2][c1]
		}
	}
	var out Vec3
	for i := 0; i < 3; i++ {
		out[i] = (c[i][0]*n[0] + c[i][1]*n[1] + c[i][2]*n[2]) / det
	}
	l := math.Sqrt(out[0]*out[0] + out[1]*out[1] + out[2]*out[2])
	return Vec3{out[0] / l, out[1] / l, out[2] / l}
}

func quat(axis Vec3, angle float64) []float64 {
	l := math.Sqrt(axis[0]*axis[0] + axis[1]*axis[1] + axis[2]*axis[2])
	s := math.Sin(angle / 2)
	return []float64{axis[0] / l * s, axis[1] / l * s, axis[2] / l * s, math.Cos(angle / 2)}
}

func TestApplyNormalMatchesInverseTranspose(t *testing.T) {
	transforms := []struct {
		name string
		m    mat4
	}{
		{"rot45z+scale211", nodeMatrix(nil, nil, quat(Vec3{0, 0, 1}, math.Pi/4), []float64{2, 1, 1})},
		{"rot111+scale", nodeMatrix(nil, nil, quat(Vec3{1, 1, 1}, 2*math.Pi/3), []float64{1, 0.5, 3})},
		{"rot123+reflect", nodeMatrix(nil, nil, quat(Vec3{1, 2, 3}, 0.7), []float64{-1, 2, 1})},
		{"rotX90+neg-scale", nodeMatrix(nil, nil, quat(Vec3{1, 0, 0}, math.Pi/2), []float64{-2, -1, 1})},
		{"raw-matrix", mat4{
			0.36, 0.48, -0.8, 0,
			-0.8, 0.6, 0, 0,
			0.48, -0.64, -0.6, 0,
			5, -3, 2, 1,
		}},
	}
	normals := []Vec3{
		{1, 0, 0}, {0, 1, 0}, {0, 0, 1},
		{0.577350269, 0.577350269, 0.577350269},
		{0.707106781, 0.707106781, 0},
		{0.267261242, 0.534522484, 0.801783726},
		{-0.707106781, 0, 0.707106781},
	}
	for _, tc := range transforms {
		for _, n := range normals {
			want := inverseTransposeNormal(tc.m, n)
			got := tc.m.applyNormal(n)
			for k := 0; k < 3; k++ {
				if math.Abs(want[k]-got[k]) > 1e-9 {
					t.Fatalf("%s normal %v: applyNormal = %v, inverse-transpose = %v",
						tc.name, n, got, want)
				}
			}
		}
	}
}

// A slanted quad (diagonal face normal) under a node with combined
// rotation and nonuniform scale: parsed positions follow R*S and parsed
// normals follow the analytic inverse-transpose R*S^-1 (R orthogonal,
// S diagonal), through ParseGLB and through a welded GLB re-export.
func TestParseGLBDiagonalNormalCombinedTransform(t *testing.T) {
	s := math.Sqrt(0.5)
	mesh := Mesh{Name: "slant"}
	mesh.Positions = []Vec3{{1, 0, 0}, {0, 1, 0}, {0, 1, 1}, {1, 0, 1}}
	n := Vec3{s, s, 0}
	corner := func(v int) Corner { return Corner{Vertex: v, Normal: n, UV: Vec2{0, 0}} }
	mesh.Triangles = [][3]Corner{
		{corner(0), corner(1), corner(2)},
		{corner(0), corner(2), corner(3)},
	}
	data := mutateGLB(t, buildGLB(t, mesh, false, nil), func(doc map[string]any) {
		node := doc["nodes"].([]any)[0].(map[string]any)
		node["rotation"] = []float64{0, 0, math.Sin(math.Pi / 8), math.Cos(math.Pi / 8)} // 45° about Z
		node["scale"] = []float64{2, 1, 1}
	})
	parsed, err := ParseGLB(data, "")
	if err != nil {
		t.Fatal(err)
	}
	// Analytic expectations: R = 45° about Z, S = diag(2,1,1).
	r := func(p Vec3) Vec3 { return Vec3{s * (p[0] - p[1]), s * (p[0] + p[1]), p[2]} }
	wantPos := func(p Vec3) Vec3 { return r(Vec3{2 * p[0], p[1], p[2]}) }
	wantNorm := func(v Vec3) Vec3 {
		w := r(Vec3{v[0] / 2, v[1], v[2]})
		l := math.Sqrt(w[0]*w[0] + w[1]*w[1] + w[2]*w[2])
		return Vec3{w[0] / l, w[1] / l, w[2] / l}
	}
	wn := wantNorm(n)
	for i, tri := range parsed.Triangles {
		for j, c := range tri {
			gotP := parsed.Positions[c.Vertex]
			wantP := wantPos(mesh.Positions[mesh.Triangles[i][j].Vertex])
			for k := 0; k < 3; k++ {
				if math.Abs(gotP[k]-wantP[k]) > 1e-6 {
					t.Fatalf("corner %d/%d position %v, want %v", i, j, gotP, wantP)
				}
				if math.Abs(c.Normal[k]-wn[k]) > 1e-6 {
					t.Fatalf("corner %d/%d normal %v, want inverse-transpose %v", i, j, c.Normal, wn)
				}
			}
		}
	}
	// Welded re-export keeps the corrected normals byte-exact in value.
	res, err := Weld(parsed, WeldOptions{ExplicitlySelected: true})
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
	for i, tri := range back.Triangles {
		for j, c := range tri {
			for k := 0; k < 3; k++ {
				if math.Abs(c.Normal[k]-wn[k]) > 1e-6 {
					t.Fatalf("re-export corner %d/%d normal %v, want %v", i, j, c.Normal, wn)
				}
			}
			_ = tri
			_ = i
			_ = j
		}
	}
}
