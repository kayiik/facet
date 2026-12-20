package toolbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// A sliced render with audio seeks the audio to the slice's first frame
// (C3-9): the mux used to start the full track under the sliced video.
func TestCanvasRunnerAudioOffset(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	flags := func(r canvasComposeRequest, resolved *canvasRecipe) []string {
		return canvasRunnerFlags(r, resolved, "render")
	}
	has := func(args []string, flag, want string) bool {
		for i, a := range args {
			if a == flag && i+1 < len(args) && args[i+1] == want {
				return true
			}
		}
		return false
	}
	anyFlag := func(args []string, flag string) bool {
		for _, a := range args {
			if a == flag {
				return true
			}
		}
		return false
	}
	sliced := canvasComposeRequest{AudioPath: "track.mp3", FPS: 30, FromFrame: intPtr(30), ToFrame: intPtr(59)}
	if got := flags(sliced, &canvasRecipe{}); !has(got, "--audio-offset", "1") {
		t.Fatalf("sliced render flags = %v, want --audio-offset 1", got)
	}
	// The request's fps wins; the recipe default fills in when it has none.
	if got := flags(canvasComposeRequest{AudioPath: "track.mp3", FromFrame: intPtr(45)}, &canvasRecipe{defaultFPS: 30}); !has(got, "--audio-offset", "1.5") {
		t.Fatalf("default-fps flags = %v, want --audio-offset 1.5", got)
	}
	// No slice, no offset: a render from frame 0, or with no audio, passes
	// none.
	if got := flags(canvasComposeRequest{AudioPath: "track.mp3", FPS: 30}, &canvasRecipe{}); anyFlag(got, "--audio-offset") {
		t.Fatalf("full render flags = %v, want no --audio-offset", got)
	}
	if got := flags(canvasComposeRequest{FPS: 30, FromFrame: intPtr(30)}, &canvasRecipe{}); anyFlag(got, "--audio-offset") {
		t.Fatalf("silent render flags = %v, want no --audio-offset", got)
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
	if _, ok := m["renderer"].(map[string]any); !ok {
		t.Fatalf("doctor must report renderer capability (facet#119), got %#v", m["renderer"])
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
	if hashes, _ := res1.(map[string]any)["frame_hashes"].([]any); len(hashes) != 3 {
		t.Fatalf("expected hashes for all three frames with determinism_check")
	}
	normal := res2.(map[string]any)
	if _, ok := normal["frame_hashes"]; ok || fmt.Sprint(normal["rendered_frames"]) != "3" {
		t.Fatal("a normal render should report its frame count without per-frame hashes")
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

func TestCanvasComposeRecipeDispatch(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	if _, err := lookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if findBrowserExecutable() == "" {
		t.Skip("chromium browser not available")
	}
	// HyperFrames refuses to render when os.tmpdir() has under 1 GB free,
	// and this VM's /tmp is a 512 MB tmpfs, so point the test's temp space
	// at a roomy directory in the repository root. Keep the path short:
	// Chromium puts its process-singleton socket under TMPDIR
	// (<tmp>/com.google.Chrome.*/SingletonSocket) and fails with "Socket
	// path too long" past ~107 bytes, which a temp root under the package
	// directory exceeds on CI. It must be absolute: the child CLIs resolve
	// os.tmpdir() against their own working directory.
	tmpRoot, err := os.MkdirTemp(filepath.Join("..", ".."), "t-")
	if err != nil {
		t.Fatal(err)
	}
	tmpRoot, err = filepath.Abs(tmpRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpRoot)
	t.Setenv("TMPDIR", tmpRoot)

	writeRecipe := func(t *testing.T, dir, manifest string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "recipe.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	render := func(t *testing.T, dir, out string, extra map[string]any) map[string]any {
		t.Helper()
		req := map[string]any{"operation": "render", "recipe_dir": dir, "output_path": out}
		for k, v := range extra {
			req[k] = v
		}
		body, _ := json.Marshal(req)
		res, _, err := doCanvasCompose("run", body)
		if err != nil {
			t.Fatalf("render of %s failed: %v", dir, err)
		}
		m, ok := res.(map[string]any)
		if !ok {
			t.Fatalf("render of %s returned %T, want a result map", dir, res)
		}
		if st, err := os.Stat(out); err != nil || st.Size() == 0 {
			t.Fatalf("render of %s wrote no output at %s: %v", dir, out, err)
		}
		return m
	}

	// An unknown contract fails naming the contract, not a missing
	// recipe.mjs.
	unknownDir := t.TempDir()
	writeRecipe(t, unknownDir, `{"schema_version":1,"id":"bogus-recipe","pack":"test","version":"0.1.0","title":"Bogus","summary":"Unknown contract.","contract":"bogus-v2","entry":"index.html","license":"MIT"}`)
	unknownReq, _ := json.Marshal(map[string]any{"operation": "render", "recipe_dir": unknownDir, "output_path": filepath.Join(t.TempDir(), "out.mp4")})
	if _, _, err := doCanvasCompose("run", unknownReq); err == nil || !strings.Contains(err.Error(), `unknown contract "bogus-v2"`) {
		t.Fatalf("unknown contract render: err = %v, want it to name the contract", err)
	}

	// A canvas-frame recipe renders from its manifest entry, not
	// recipe.mjs.
	cfDir := t.TempDir()
	writeRecipe(t, cfDir, `{"schema_version":1,"id":"cf-custom","pack":"test","version":"0.1.0","title":"CF custom","summary":"Canvas-frame with a custom entry.","contract":"canvas-frame","entry":"custom.mjs","license":"MIT"}`)
	if err := os.WriteFile(filepath.Join(cfDir, "custom.mjs"), []byte(`export const meta = { id: "cf-custom", width: 160, height: 90, fps: 10, duration: 0.3, seed: "cf-test" };
export function renderFrame(ctx, { t, duration, width, height }) {
  ctx.fillStyle = "#111111";
  ctx.fillRect(0, 0, width, height);
  ctx.fillStyle = "#22cc88";
  ctx.fillRect(Math.floor((t / duration) * 80), 20, 24, 24);
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfOut := filepath.Join(t.TempDir(), "cf.mp4")
	cfRes := render(t, cfDir, cfOut, nil)
	if cfRes["contract"] != "canvas-frame" || cfRes["entry"] != "custom.mjs" {
		t.Fatalf("canvas-frame render = %v, want contract canvas-frame entry custom.mjs", cfRes)
	}

	// A remotion recipe renders through the atelier path from its
	// manifest entry, with the composition id taken from the recipe id.
	t.Run("remotion", func(t *testing.T) {
		composer, err := filepath.Abs("../../remotion-composer")
		if err != nil || !fileExists(filepath.Join(composer, "package.json")) || !fileExists(filepath.Join(composer, "node_modules", "@remotion", "cli", "remotion-cli.js")) {
			t.Skip("remotion composer not available beside the repo")
		}
		t.Setenv(ComposerDirEnv, composer)
		remDir := t.TempDir()
		writeRecipe(t, remDir, `{"schema_version":1,"id":"test-remotion","pack":"test","version":"0.1.0","title":"Test Remotion","summary":"Tiny remotion fixture.","contract":"remotion","entry":"src/index.tsx","license":"MIT"}`)
		if err := os.MkdirAll(filepath.Join(remDir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(remDir, "src", "index.tsx"), []byte(`import React from "react";
import { AbsoluteFill, Composition, registerRoot, useCurrentFrame } from "remotion";

export type TinyProps = { width?: number; height?: number; fps?: number; durationSeconds?: number };

const Tiny = () => {
  const frame = useCurrentFrame();
  return (
    <AbsoluteFill style={{ backgroundColor: frame % 2 === 0 ? "#112233" : "#334455" }}>
      <div style={{ color: "white", fontSize: 40 }}>frame {frame}</div>
    </AbsoluteFill>
  );
};

export const TinyComposition = () => (
  <Composition
    id="test-remotion"
    component={Tiny}
    durationInFrames={30}
    fps={30}
    width={320}
    height={180}
    defaultProps={{}}
    calculateMetadata={({ props }) => {
      const p = props as TinyProps;
      const fps = p.fps ?? 30;
      const durationSeconds = p.durationSeconds ?? 1;
      return {
        width: p.width ?? 320,
        height: p.height ?? 180,
        fps,
        durationInFrames: Math.round(durationSeconds * fps),
      };
    }}
  />
);

registerRoot(TinyComposition);
`), 0o644); err != nil {
			t.Fatal(err)
		}
		remOut := filepath.Join(t.TempDir(), "rem.mp4")
		remRes := render(t, remDir, remOut, map[string]any{"width": 320, "height": 180, "duration": 1})
		if remRes["contract"] != "remotion" || remRes["entry"] != "src/index.tsx" || remRes["composition_id"] != "test-remotion" {
			t.Fatalf("remotion render = %v, want contract remotion entry src/index.tsx composition test-remotion", remRes)
		}
	})

	// A hyperframes recipe renders with the HyperFrames CLI from its
	// manifest entry, with GSAP vendored into the staged workspace.
	t.Run("hyperframes", func(t *testing.T) {
		if _, err := hyperframesEntry(); err != nil {
			t.Skipf("hyperframes not available: %v", err)
		}
		if hyperframesGSAP() == "" {
			t.Skip("locally installed gsap.min.js not available")
		}
		hfDir := t.TempDir()
		writeRecipe(t, hfDir, `{"schema_version":1,"id":"test-hyperframes","pack":"test","version":"0.1.0","title":"Test HyperFrames","summary":"Tiny hyperframes fixture.","contract":"hyperframes","entry":"index.html","default_fps":30,"license":"MIT"}`)
		if err := os.WriteFile(filepath.Join(hfDir, "hyperframes.json"), []byte(`{"paths":{"assets":"assets","blocks":"compositions","components":"compositions/components"},"registry":"https://raw.githubusercontent.com/heygen-com/hyperframes/main/registry"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hfDir, "index.html"), []byte(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Test HyperFrames</title>
  <script src="./assets/vendor/gsap.min.js"></script>
</head>
<body>
  <div data-composition-id="root" data-start="0" data-duration="2" data-width="320" data-height="180">
    <div id="card" style="width:100px;height:100px;background:#4cc9f0;">hi</div>
  </div>
  <script>
    const tl = gsap.timeline({ paused: true });
    tl.from("#card", { x: -50, opacity: 0, duration: 0.5 });
    window.__timelines = { root: tl };
  </script>
</body>
</html>
`), 0o644); err != nil {
			t.Fatal(err)
		}
		hfOut := filepath.Join(t.TempDir(), "hf.mp4")
		hfRes := render(t, hfDir, hfOut, nil)
		if hfRes["contract"] != "hyperframes" || hfRes["entry"] != "index.html" {
			t.Fatalf("hyperframes render = %v, want contract hyperframes entry index.html", hfRes)
		}
	})
}

// Exercise the real dispatch and mux even on CI without HyperFrames.
// A tiny CLI stand-in copies an already rendered MP4 to --output.
func TestCanvasHyperframesAudio(t *testing.T) {
	requireFFmpeg(t)
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	recipe := &canvasRecipe{dir: t.TempDir(), id: "test", entryRel: "index.html"}
	if err := os.WriteFile(filepath.Join(recipe.dir, "index.html"), []byte("<body></body>"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(t.TempDir(), "render.mjs")
	if err := os.WriteFile(entry, []byte(`import { copyFileSync } from "node:fs";
const [, , command, flag, output] = process.argv;
if (command !== "render" || flag !== "--output") process.exit(1);
copyFileSync("picture.mp4", output);
`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(hyperframesEnv, entry)
	dir := t.TempDir()
	picture := filepath.Join(recipe.dir, "picture.mp4")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=96x64:rate=24:duration=1", "-c:v", "libx264", picture)
	out := filepath.Join(dir, "finished.mp4")
	render := func(audio string) error {
		_, _, err := renderCanvasHyperframes(t.Context(), canvasComposeRequest{OutputPath: out, AudioPath: audio}, recipe, 30*time.Second)
		return err
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if err := render(""); err != nil || !bytes.Equal(read(picture), read(out)) {
		t.Fatalf("unrequested mux changed the render: %v", err)
	}
	for _, duration := range []string{"0.25", "2"} {
		audio := filepath.Join(dir, "voice "+duration+".wav")
		ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration="+duration, audio)
		if err := render(audio); err != nil {
			t.Fatal(err)
		}
		facts, _, err := probe(out, 10*time.Second)
		if err != nil || !hasAudio(facts) || firstVideo(facts)["codec"] != "h264" || facts["audio_streams"].([]map[string]any)[0]["codec"] != "aac" {
			t.Fatalf("audio %ss: missing video or narration: %v, %v", duration, facts, err)
		}
		if got := facts["format"].(map[string]any)["duration"].(float64); math.Abs(got-1) > 0.04 {
			t.Fatalf("audio %ss changed the 1s video duration to %v", duration, got)
		}
		// Check the track itself. Container duration alone would miss an
		// unpadded voice or an empty replacement track.
		pcm, err := fixtureCommand(t, "ffmpeg", "-v", "error", "-i", out, "-map", "0:a:0", "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
		if err != nil || math.Abs(float64(len(pcm))/16000-1) > 0.04 || bytes.Equal(pcm[:3200], make([]byte, 3200)) {
			t.Fatalf("audio %ss: expected a tone and 1s of audio, got %d PCM bytes: %v", duration, len(pcm), err)
		}
	}
	previous := read(out)
	for _, invalid := range []string{filepath.Join(dir, "missing.wav"), picture, out} {
		if err := render(invalid); err == nil {
			t.Fatalf("accepted invalid audio path %q", invalid)
		}
		if !bytes.Equal(previous, read(out)) {
			t.Fatalf("failed mux replaced the previous output for %q", invalid)
		}
	}
}
