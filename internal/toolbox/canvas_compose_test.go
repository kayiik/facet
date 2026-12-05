package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateCanvasManifest(t *testing.T) {
	total, err := ValidateCanvasManifest(CanvasManifest{
		ID:       "intro",
		Width:    1920,
		Height:   1080,
		FPS:      30,
		Duration: 2.5,
		Seed:     "seed-1",
	})
	if err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	if total != 75 {
		t.Fatalf("totalFrames = %d, want 75", total)
	}

	bad := []CanvasManifest{
		{Width: 0, Height: 1080, FPS: 30, Duration: 1},
		{Width: 1920, Height: -10, FPS: 30, Duration: 1},
		{Width: 1920, Height: 1080, FPS: 0, Duration: 1},
		{Width: 1920, Height: 1080, FPS: 30, Duration: 0},
		{Width: 99999, Height: 1080, FPS: 30, Duration: 1},
	}
	for _, m := range bad {
		if _, err := ValidateCanvasManifest(m); err == nil {
			t.Errorf("expected error for invalid manifest %+v", m)
		}
	}
}

func TestCanvasSeededRNG(t *testing.T) {
	if got := CanvasHashSeed("demo", 12); got != 3572042439 {
		t.Fatalf("CanvasHashSeed(%q, 12) = %d, want 3572042439 (FNV-1a parity with Node/browser)", "demo", got)
	}
	r1 := NewCanvasSeededRNG("demo", 12)
	r2 := NewCanvasSeededRNG("demo", 12)
	r3 := NewCanvasSeededRNG("demo", 13)
	wantGolden := []float64{0.12095704255625606, 0.3890987716149539, 0.22692494234070182}
	for i := 0; i < 16; i++ {
		v1, v2, v3 := r1(), r2(), r3()
		if i < len(wantGolden) && v1 != wantGolden[i] {
			t.Fatalf("golden parity mismatch at step %d: got %.17g, want %.17g", i, v1, wantGolden[i])
		}
		if v1 != v2 {
			t.Fatalf("seeded RNG diverged at step %d: %v != %v", i, v1, v2)
		}
		if v1 < 0 || v1 >= 1 {
			t.Fatalf("seeded RNG out of [0,1): %v", v1)
		}
		if i == 0 && v1 == v3 {
			t.Fatalf("distinct frame seeds produced identical first value: %v", v1)
		}
	}
}

func TestResolveCanvasSlice(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	from, to, err := ResolveCanvasSlice(60, nil, nil)
	if err != nil || from != 0 || to != 59 {
		t.Fatalf("default slice = (%d, %d, %v), want (0, 59, nil)", from, to, err)
	}
	from, to, err = ResolveCanvasSlice(60, intPtr(10), intPtr(25))
	if err != nil || from != 10 || to != 25 {
		t.Fatalf("valid slice = (%d, %d, %v), want (10, 25, nil)", from, to, err)
	}
	for _, tc := range []struct {
		total    int
		from, to *int
	}{
		{0, nil, nil},
		{60, intPtr(-1), intPtr(10)},
		{60, intPtr(0), intPtr(60)},
		{60, intPtr(20), intPtr(10)},
	} {
		if _, _, err := ResolveCanvasSlice(tc.total, tc.from, tc.to); err == nil {
			t.Errorf("expected error for slice %+v", tc)
		}
	}
}

func TestCanvasComposeMetaAndEffects(t *testing.T) {
	meta := ToolMeta("canvas_compose")
	if meta.Runtime != RuntimeLocal {
		t.Fatalf("canvas_compose runtime = %q, want %q", meta.Runtime, RuntimeLocal)
	}
	if len(meta.Capabilities) != 1 || meta.Capabilities[0] != "composition" {
		t.Fatalf("canvas_compose capabilities = %v, want [composition]", meta.Capabilities)
	}
	eff := EffectsFor("canvas_compose")
	if eff.Network || eff.MayCharge || !eff.Deterministic {
		t.Fatalf("canvas_compose effects = %+v, want offline free deterministic", eff)
	}
}

func TestCanvasComposeDoctor(t *testing.T) {
	result, _, err := doCanvasCompose("run", []byte(`{"operation":"doctor"}`))
	if err != nil {
		t.Fatal(err)
	}
	m := result.(map[string]any)
	if m["operation"] != "doctor" {
		t.Fatalf("operation = %v, want doctor", m["operation"])
	}
	rc := m["runtime_check"].(map[string]any)
	if rc["runner_bundled"] != true {
		t.Fatalf("expected bundled runner to be true, got %#v", rc)
	}
}

func TestCanvasComposeOfflineRenderAndNegativeControls(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	if _, err := lookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if findBrowserExecutable() == "" {
		t.Skip("chromium browser not available")
	}

	dir := t.TempDir()
	okRecipe := `export const meta = { id: "go-fixture", width: 160, height: 90, fps: 10, duration: 0.3, seed: "go-test" };
export function renderFrame(ctx, { t, duration, width, height, rng }) {
  ctx.fillStyle = "#111111";
  ctx.fillRect(0, 0, width, height);
  ctx.fillStyle = "#22cc88";
  ctx.fillRect(Math.floor((t / duration) * 80 + rng() * 5), 20, 24, 24);
}
`
	if err := os.WriteFile(filepath.Join(dir, "recipe.mjs"), []byte(okRecipe), 0o644); err != nil {
		t.Fatal(err)
	}

	out1 := filepath.Join(dir, "out1.mp4")
	req1, _ := json.Marshal(map[string]any{
		"operation":         "render",
		"recipe_dir":        dir,
		"output_path":       out1,
		"determinism_check": true,
	})
	res1, _, err := doCanvasCompose("run", req1)
	if err != nil {
		if strings.Contains(err.Error(), "ERR_BLOCKED_BY_ADMINISTRATOR") {
			t.Skipf("sandbox Chromium policy blocks loopback navigation: %v", err)
		}
		t.Fatalf("first render failed: %v", err)
	}

	out2 := filepath.Join(dir, "out2.mp4")
	req2, _ := json.Marshal(map[string]any{
		"operation":   "render",
		"recipe_dir":  dir,
		"output_path": out2,
	})
	res2, _, err := doCanvasCompose("run", req2)
	if err != nil {
		t.Fatalf("second render failed: %v", err)
	}
	h1, _ := json.Marshal(res1.(map[string]any)["frame_hashes"])
	h2, _ := json.Marshal(res2.(map[string]any)["frame_hashes"])
	if string(h1) != string(h2) {
		t.Fatalf("frame hashes differed between renders:\n1: %s\n2: %s", h1, h2)
	}

	// Negative control 1: Math.random() must fail validation.
	randDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(randDir, "recipe.mjs"), []byte(`export const meta = { width: 160, height: 90, fps: 10, duration: 0.2 };
export function renderFrame(ctx) { ctx.fillRect(Math.random() * 10, 0, 10, 10); }`), 0o644)
	randReq, _ := json.Marshal(map[string]any{"operation": "validate", "recipe_dir": randDir})
	if _, _, err := doCanvasCompose("run", randReq); err == nil || !strings.Contains(err.Error(), "Math.random()") {
		t.Fatalf("expected Math.random() negative control failure, got: %v", err)
	}

	// Negative control 2: External network fetch must fail validation.
	netDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(netDir, "recipe.mjs"), []byte(`export const meta = { width: 160, height: 90, fps: 10, duration: 0.2 };
export async function renderFrame(ctx) { try { await fetch("https://example.com/a.png"); } catch {} ctx.fillRect(0, 0, 10, 10); }`), 0o644)
	netReq, _ := json.Marshal(map[string]any{"operation": "validate", "recipe_dir": netDir})
	if _, _, err := doCanvasCompose("run", netReq); err == nil || !strings.Contains(err.Error(), "External network request blocked") {
		t.Fatalf("expected external network negative control failure, got: %v", err)
	}
}
