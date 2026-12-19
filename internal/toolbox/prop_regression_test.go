package toolbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kayiik/facet/internal/props"
)

// End-to-end regression pins for the five PR #167 review defects,
// exercised through the toolbox executor (the installed CLI route), not
// just internal/props. Defect 1 (MCP inline program) is pinned in
// internal/mcpserver/prop_create_test.go; defect 4 (normals) in
// internal/props/glb_normal_matrix_test.go.

// mutatePropGLB rewrites a built GLB's JSON document, keeping its
// binary chunk.
func mutatePropGLB(t *testing.T, data []byte, mutate func(doc map[string]any)) []byte {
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

func propPrimitive(doc map[string]any) map[string]any {
	return doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)
}

func runPropErr(t *testing.T, request string) error {
	t.Helper()
	_, _, err := executeContext(context.Background(), "prop_inspect", "run", []byte(request))
	return err
}

func writePropInput(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Defect 2: a morph-target GLB must not weld or export as a static prop
// through the tool route; read-only inspection stays possible and
// reports deforming:true.
func TestPropInspectMorphRefusedEndToEnd(t *testing.T) {
	dir := fakePropTools(t, false, false)
	morph := mutatePropGLB(t, propTestGLB(t), func(doc map[string]any) {
		propPrimitive(doc)["targets"] = []any{map[string]any{"POSITION": 0}}
	})
	glb := writePropInput(t, dir, "morph.glb", morph)

	kept := runPropTool(t, "prop_inspect", `{"input_path":`+jsonString(glb)+`}`)
	if before := kept["before"].(map[string]any); before["deforming"] != true {
		t.Fatalf("morph inspect before = %v, want deforming:true", before)
	}
	if err := runPropErr(t, `{"input_path":`+jsonString(glb)+`,"weld":true}`); err == nil ||
		!strings.Contains(err.Error(), "deforming") {
		t.Fatalf("morph weld error = %v, want deforming refusal", err)
	}
	out := filepath.Join(dir, "morph-out.glb")
	if err := runPropErr(t, `{"input_path":`+jsonString(glb)+`,"output_path":`+jsonString(out)+`}`); err == nil ||
		!strings.Contains(err.Error(), "deforming") {
		t.Fatalf("morph GLB export error = %v, want deforming refusal", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("refused export left %s behind", out)
	}

	animated := mutatePropGLB(t, propTestGLB(t), func(doc map[string]any) {
		doc["animations"] = []any{map[string]any{"channels": []any{}, "samplers": []any{}}}
	})
	anim := writePropInput(t, dir, "anim.glb", animated)
	if err := runPropErr(t, `{"input_path":`+jsonString(anim)+`,"weld":true}`); err == nil ||
		!strings.Contains(err.Error(), "deforming") {
		t.Fatalf("animated weld error = %v, want deforming refusal", err)
	}
}

// Defect 3: scene selection through the tool route — a single scene
// with no selector applies its node transforms (x2 scale -> volume 8);
// several scenes with no selector are refused, not measured raw.
func TestPropInspectSceneSelectionEndToEnd(t *testing.T) {
	dir := fakePropTools(t, false, false)
	scaled := mutatePropGLB(t, propTestGLB(t), func(doc map[string]any) {
		delete(doc, "scene")
		doc["nodes"].([]any)[0].(map[string]any)["scale"] = []float64{2, 2, 2}
	})
	glb := writePropInput(t, dir, "scaled.glb", scaled)
	res := runPropTool(t, "prop_inspect", `{"input_path":`+jsonString(glb)+`}`)
	if before := res["before"].(map[string]any); math.Abs(before["volume"].(float64)-8) > 1e-9 {
		t.Fatalf("no-selector single-scene volume = %v, want 8", before["volume"])
	}

	ambiguous := mutatePropGLB(t, propTestGLB(t), func(doc map[string]any) {
		delete(doc, "scene")
		doc["scenes"] = []any{
			map[string]any{"nodes": []int{0}},
			map[string]any{"nodes": []int{0}},
		}
	})
	amb := writePropInput(t, dir, "ambiguous.glb", ambiguous)
	if err := runPropErr(t, `{"input_path":`+jsonString(amb)+`}`); err == nil ||
		!strings.Contains(err.Error(), "scenes") {
		t.Fatalf("ambiguous scene error = %v, want refusal", err)
	}
}

// Defect 5: material bindings survive export — including the no-weld
// export — and a lossy (textured) material is explicitly refused on
// export while read-only inspection keeps working.
func TestPropInspectMaterialExportEndToEnd(t *testing.T) {
	dir := fakePropTools(t, false, false)
	red := mutatePropGLB(t, propTestGLB(t), func(doc map[string]any) {
		doc["materials"] = []any{map[string]any{
			"name": "red",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float64{1, 0, 0, 1},
				"metallicFactor":  0.25,
				"roughnessFactor": 0.5,
			},
		}}
		propPrimitive(doc)["material"] = 0
	})
	glb := writePropInput(t, dir, "red.glb", red)

	for _, weld := range []bool{false, true} {
		out := filepath.Join(dir, "red-out.glb")
		req := `{"input_path":` + jsonString(glb) + `,"output_path":` + jsonString(out) + `,"overwrite":true`
		if weld {
			req += `,"weld":true`
		}
		req += `}`
		runPropTool(t, "prop_inspect", req)
		body, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		back, err := props.ParseGLB(body, "")
		if err != nil {
			t.Fatal(err)
		}
		if back.Material == nil || back.Material.Name != "red" ||
			back.Material.BaseColorFactor != [4]float64{1, 0, 0, 1} ||
			back.Material.MetallicFactor == nil || *back.Material.MetallicFactor != 0.25 ||
			back.Material.RoughnessFactor == nil || *back.Material.RoughnessFactor != 0.5 {
			t.Fatalf("weld=%v exported material = %+v, want red 1,0,0,1 / 0.25 / 0.5 preserved", weld, back.Material)
		}
		if back.LossyExport != "" {
			t.Fatalf("weld=%v exported GLB re-parses lossy: %q", weld, back.LossyExport)
		}
	}

	textured := mutatePropGLB(t, propTestGLB(t), func(doc map[string]any) {
		doc["materials"] = []any{map[string]any{
			"pbrMetallicRoughness": map[string]any{
				"baseColorTexture": map[string]any{"index": 0},
			},
		}}
		propPrimitive(doc)["material"] = 0
	})
	tex := writePropInput(t, dir, "textured.glb", textured)
	kept := runPropTool(t, "prop_inspect", `{"input_path":`+jsonString(tex)+`}`)
	if before := kept["before"].(map[string]any); before["triangles"] != 12 {
		t.Fatalf("textured inspect before = %v, want read-only inspection to work", before)
	}
	for _, out := range []string{"tex-out.glb", "tex-out.json"} {
		path := filepath.Join(dir, out)
		if err := runPropErr(t, `{"input_path":`+jsonString(tex)+`,"output_path":`+jsonString(path)+`}`); err == nil ||
			!strings.Contains(err.Error(), "lossy") {
			t.Fatalf("textured export to %s error = %v, want explicit lossy refusal", out, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("refused lossy export left %s behind", path)
		}
	}
}
