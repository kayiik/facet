package toolbox

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Route-level pins for the #127 accuracy controls (Codex retest of
// PR #168): the float32 frame boundary and the rigid-bake guard must
// hold through the installed executor the CLI and MCP share, on the
// committed partner fixture modified as the retest modified it.

func partnerVariant(t *testing.T, mutate func(doc map[string]any, bin []byte) []byte) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "human-motion", "partner.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	uri := doc["buffers"].([]any)[0].(map[string]any)["uri"].(string)
	bin, err := base64.StdEncoding.DecodeString(strings.SplitN(uri, ",", 2)[1])
	if err != nil {
		t.Fatal(err)
	}
	bin = mutate(doc, bin)
	doc["buffers"].([]any)[0].(map[string]any)["uri"] =
		"data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "partner.gltf")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func plantRequest(input string, frame int) []byte {
	return []byte(`{"input_path":` + contactQuote(input) +
		`,"take":"plant","fps":30,"support_joint":"foot_L","support_start_frame":0,"support_end_frame":` + strconv.Itoa(frame) +
		`,"foot_joint":"foot_R","ball_joint":"toe_R","foot_radius":0,"ball_radius":0,"impact_frame":` + strconv.Itoa(frame) +
		`,"tolerance":0.005}`)
}

func TestScene3DContactBoundaryThroughRoute(t *testing.T) {
	path := partnerVariant(t, func(doc map[string]any, bin []byte) []byte {
		accessors := doc["accessors"].([]any)
		views := doc["bufferViews"].([]any)
		num := func(m map[string]any, k string) int {
			if v, ok := m[k].(float64); ok {
				return int(v)
			}
			return 0
		}
		scaled := map[int]bool{}
		for _, a := range doc["animations"].([]any) {
			anim := a.(map[string]any)
			if anim["name"] != "plant" {
				continue
			}
			samplers := anim["samplers"].([]any)
			for _, c := range anim["channels"].([]any) {
				s := samplers[int(c.(map[string]any)["sampler"].(float64))].(map[string]any)
				idx := int(s["input"].(float64))
				if scaled[idx] {
					continue
				}
				scaled[idx] = true
				acc := accessors[idx].(map[string]any)
				bv := views[int(acc["bufferView"].(float64))].(map[string]any)
				off := num(bv, "byteOffset") + num(acc, "byteOffset")
				for k := 0; k < int(acc["count"].(float64)); k++ {
					bits := binary.LittleEndian.Uint32(bin[off+4*k:])
					v := math.Float32frombits(bits) * 1.4 // plant 0.5 s -> float32 0.7 s
					binary.LittleEndian.PutUint32(bin[off+4*k:], math.Float32bits(v))
				}
			}
		}
		return bin
	})
	if _, _, err := doScene3DContactContext(t.Context(), "run", plantRequest(path, 21)); err != nil {
		t.Fatalf("frame 21 at the float32 endpoint must measure through the route: %v", err)
	}
	if _, _, err := doScene3DContactContext(t.Context(), "run", plantRequest(path, 22)); err == nil ||
		!strings.Contains(err.Error(), "outside take") {
		t.Fatalf("frame 22 must be refused through the route, got %v", err)
	}
}

func TestScene3DContactRefusesScaledBakeThroughRoute(t *testing.T) {
	path := partnerVariant(t, func(doc map[string]any, bin []byte) []byte {
		doc["nodes"].([]any)[0].(map[string]any)["scale"] = []any{2.0, 2.0, 2.0}
		return bin
	})
	_, _, err := doScene3DContactContext(t.Context(), "run", plantRequest(path, 10))
	if err == nil || !strings.Contains(err.Error(), `"hips"`) || !strings.Contains(err.Error(), "scale") {
		t.Fatalf("scaled bake must be refused naming the node, got %v", err)
	}
}
