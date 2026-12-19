package toolbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kayiik/facet/internal/props"
)

// propTestGLB packs props.KnownBox() as a GLB with POSITION/NORMAL and
// uint16 indices, the shape forma exports.
func propTestGLB(t *testing.T) []byte {
	t.Helper()
	m := props.KnownBox()
	normals := make([]props.Vec3, len(m.Positions))
	for _, tri := range m.Triangles {
		for _, c := range tri {
			normals[c.Vertex] = c.Normal
		}
	}
	var bin bytes.Buffer
	for _, p := range m.Positions {
		for _, v := range p {
			_ = binary.Write(&bin, binary.LittleEndian, float32(v))
		}
	}
	normOff := bin.Len()
	for _, n := range normals {
		for _, v := range n {
			_ = binary.Write(&bin, binary.LittleEndian, float32(v))
		}
	}
	idxOff := bin.Len()
	for _, tri := range m.Triangles {
		for _, c := range tri {
			_ = binary.Write(&bin, binary.LittleEndian, uint16(c.Vertex))
		}
	}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"mesh": 0, "name": "cube"}},
		"meshes": []any{map[string]any{"name": "cube", "primitives": []any{
			map[string]any{"attributes": map[string]int{"POSITION": 0, "NORMAL": 1}, "indices": 2, "mode": 4},
		}}},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": normOff},
			map[string]any{"buffer": 0, "byteOffset": normOff, "byteLength": idxOff - normOff},
			map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": bin.Len() - idxOff},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 24, "type": "VEC3"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 24, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5123, "count": 36, "type": "SCALAR"},
		},
	}
	jsonChunk, _ := json.Marshal(doc)
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := bin.Bytes()
	for len(binChunk)%4 != 0 {
		binChunk = append(binChunk, 0)
	}
	var out bytes.Buffer
	for _, v := range []uint32{0x46546C67, 2, uint32(12 + 8 + len(jsonChunk) + 8 + len(binChunk)),
		uint32(len(jsonChunk)), 0x4E4F534A} {
		_ = binary.Write(&out, binary.LittleEndian, v)
	}
	out.Write(jsonChunk)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(binChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942))
	out.Write(binChunk)
	return out.Bytes()
}

// fakePropTools installs shell-script forma/hullyeah stand-ins in a fake
// runtime: forma copies the fixture GLB to its --out target, hullyeah
// answers inspect with a JSON report. Either may be omitted.
func fakePropTools(t *testing.T, forma, hullyeah bool) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script stand-ins")
	}
	root := fakeRuntime(t)
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.glb")
	if err := os.WriteFile(fixture, propTestGLB(t), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if forma {
		write(filepath.Join(root, "dependencies", "sculta", "bin", "forma"),
			"#!/bin/sh\ncat >/dev/null\nout=\"\"\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = \"--out\" ]; then out=\"$2\"; fi\n  shift\ndone\ncp \""+fixture+"\" \"$out\"\necho '{\"ok\":true,\"parts\":{\"cube\":{\"verts\":8,\"tris\":12,\"volume\":1.0}}}'\n")
	}
	if hullyeah {
		write(filepath.Join(root, "dependencies", "hullyeah", "bin", "hullyeah"),
			"#!/bin/sh\necho '{\"ok\":true,\"verts\":24,\"tris\":12,\"boundary_edges\":24,\"volume\":1.0}'\n")
	}
	// Keep PATH from supplying real copies the test means to omit,
	// while leaving the stand-ins their cat/cp.
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cat", "cp"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("no %s for stand-ins", name)
		}
		if err := os.Symlink(real, filepath.Join(binDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
	return dir
}

func runPropTool(t *testing.T, tool, request string) map[string]any {
	t.Helper()
	result, _, err := executeContext(context.Background(), tool, "run", []byte(request))
	if err != nil {
		t.Fatalf("%s run: %v", tool, err)
	}
	out, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("%s result is %T", tool, result)
	}
	return out
}

// Creation works with Hullyeah absent, and the export measures as the
// split known box through Facet's own record.
func TestPropCreateWithoutHullyeah(t *testing.T) {
	dir := fakePropTools(t, true, false)
	out := filepath.Join(dir, "cube.glb")
	result := runPropTool(t, "prop_create",
		`{"program":"cube = box(1,1,1)\n","output_path":`+jsonString(out)+`}`)
	mesh := result["mesh"].(map[string]any)
	if mesh["vertices"] != 24 || mesh["boundary_edges"] != 24 ||
		mesh["triangles"] != 12 || math.Abs(mesh["volume"].(float64)-1) > 1e-9 {
		t.Fatalf("mesh = %v, want 24/24/12/1", mesh)
	}
	if _, present := result["hullyeah"]; present {
		t.Fatal("hullyeah report present without inspect:true")
	}
	if digest, _, err := fileDigest(out); err != nil || digest != result["sha256"] {
		t.Fatalf("sha256 = %v, file digest %v (%v)", result["sha256"], digest, err)
	}
	// Asking for inspection without hullyeah names the created prop.
	out2 := filepath.Join(dir, "cube2.glb")
	_, _, err := executeContext(context.Background(), "prop_create", "run",
		[]byte(`{"program":"cube = box(1,1,1)\n","output_path":`+jsonString(out2)+`,"inspect":true}`))
	if err == nil || !strings.Contains(err.Error(), "prop was created") {
		t.Fatalf("inspect without hullyeah error = %v", err)
	}
	if _, err := os.Stat(out2); err != nil {
		t.Fatalf("created prop missing after inspection failure: %v", err)
	}
}

// Inspect preserves the split mesh and the input digest by default; a
// selected weld reaches 8/0/12/1 with corners preserved, and the optional
// Hullyeah report rides along when asked.
func TestPropInspectAndWeld(t *testing.T) {
	dir := fakePropTools(t, true, true)
	glb := filepath.Join(dir, "cube.glb")
	if err := os.WriteFile(glb, propTestGLB(t), 0o644); err != nil {
		t.Fatal(err)
	}
	kept := runPropTool(t, "prop_inspect", `{"input_path":`+jsonString(glb)+`}`)
	if kept["welded"] != false || kept["input_unchanged"] != true {
		t.Fatalf("default inspect = %v", kept)
	}
	if after := kept["after"].(map[string]any); after["vertices"] != 24 || after["boundary_edges"] != 24 {
		t.Fatalf("default after = %v, want split 24/24 preserved", after)
	}

	record := filepath.Join(dir, "welded.json")
	welded := runPropTool(t, "prop_inspect",
		`{"input_path":`+jsonString(glb)+`,"weld":true,"inspect":true,"output_path":`+jsonString(record)+`}`)
	after := welded["after"].(map[string]any)
	if after["vertices"] != 8 || after["boundary_edges"] != 0 ||
		after["triangles"] != 12 || math.Abs(after["volume"].(float64)-1) > 1e-9 {
		t.Fatalf("welded after = %v, want 8/0/12/1", after)
	}
	if welded["corners_preserved"] != true || welded["input_unchanged"] != true {
		t.Fatalf("welded = %v", welded)
	}
	if hull := welded["hullyeah"].(map[string]any); hull["verts"] != 24.0 {
		t.Fatalf("hullyeah = %v", hull)
	}
	var mesh props.Mesh
	body, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &mesh); err != nil {
		t.Fatal(err)
	}
	if len(mesh.Positions) != 8 || len(mesh.Triangles) != 12 {
		t.Fatalf("record = %d positions / %d triangles", len(mesh.Positions), len(mesh.Triangles))
	}
}

// A skinned mesh record's weld is refused through the tool; inspection of
// the same record is allowed.
func TestPropInspectSkinnedRefusal(t *testing.T) {
	fakePropTools(t, false, false)
	box := props.KnownBox()
	box.Skinned = true
	record, _ := json.Marshal(box)
	_, _, err := executeContext(context.Background(), "prop_inspect", "run",
		[]byte(`{"mesh":`+string(record)+`,"weld":true}`))
	if err == nil || !strings.Contains(err.Error(), "skinned") {
		t.Fatalf("skinned weld error = %v", err)
	}
	result := runPropTool(t, "prop_inspect", `{"mesh":`+string(record)+`}`)
	if before := result["before"].(map[string]any); before["skinned"] != true {
		t.Fatalf("before = %v", before)
	}
}

// The listing declares forma for creation and optional hullyeah for
// inspection, free and local, with no charge or network.
func TestPropToolDeclarations(t *testing.T) {
	fakePropTools(t, true, false)
	create := summary("prop_create")
	if create["configured"] != true || create["may_charge"] != false || create["network"] != false {
		t.Fatalf("prop_create summary = %v", create)
	}
	inspect := summary("prop_inspect")
	if inspect["configured"] != true {
		t.Fatalf("prop_inspect must stay configured without optional hullyeah: %v", inspect)
	}
	for _, tool := range []string{"prop_create", "prop_inspect"} {
		effects := EffectsFor(tool)
		if effects.MayCharge || effects.Network {
			t.Fatalf("%s effects = %+v", tool, effects)
		}
		if meta := ToolMeta(tool); len(meta.Capabilities) != 1 || meta.Capabilities[0] != "props" {
			t.Fatalf("%s meta = %+v", tool, meta)
		}
	}
}

func jsonString(s string) string {
	body, _ := json.Marshal(s)
	return string(body)
}

// A welded .glb output is a downstream-usable prop, not a mesh record:
// re-inspecting it through prop_inspect preserves every corner, reports
// topology vs render counts distinctly, and scopes Hullyeah to the
// original input.
func TestPropInspectWeldedGLBDownstream(t *testing.T) {
	dir := fakePropTools(t, true, true)
	glb := filepath.Join(dir, "cube.glb")
	if err := os.WriteFile(glb, propTestGLB(t), 0o644); err != nil {
		t.Fatal(err)
	}
	weldedGLB := filepath.Join(dir, "welded.glb")
	welded := runPropTool(t, "prop_inspect",
		`{"input_path":`+jsonString(glb)+`,"weld":true,"inspect":true,"output_path":`+jsonString(weldedGLB)+`}`)
	if welded["output_format"] != "glb" || welded["hullyeah_scope"] != "original_input" {
		t.Fatalf("welded = %v, want glb output and original-input Hullyeah scope", welded)
	}
	after := welded["after"].(map[string]any)
	if after["topology_vertices"] != 8 || after["render_vertices"] != 24 || after["corners"] != 36 {
		t.Fatalf("after counts = %v, want topology 8 / render 24 / corners 36", after)
	}
	back := runPropTool(t, "prop_inspect", `{"input_path":`+jsonString(weldedGLB)+`}`)
	before := back["before"].(map[string]any)
	if before["topology_vertices"] != 24 || before["render_vertices"] != 24 ||
		before["triangles"] != 12 || math.Abs(before["volume"].(float64)-1) > 1e-9 {
		t.Fatalf("downstream GLB before = %v, want render 24/12/volume 1", before)
	}
	if back["corners_preserved"] != true || back["input_unchanged"] != true {
		t.Fatalf("downstream inspect = %v", back)
	}
}
