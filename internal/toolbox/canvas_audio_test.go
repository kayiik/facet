package toolbox

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kayiik/facet/internal/recipes"
)

// facet#118: supplied sound is honoured on every canvas_compose route,
// with preserve/replace/mix defined per route and unsupported requests
// rejected before rendering.

func TestCanvasAudioModeAndRouteSupport(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	for _, tc := range []struct {
		name     string
		req      canvasComposeRequest
		contract recipes.Contract
		want     string
		wantErr  string
	}{
		{"default preserve", canvasComposeRequest{}, recipes.ContractRemotion, "preserve", ""},
		{"default replace", canvasComposeRequest{AudioPath: "a.wav"}, recipes.ContractRemotion, "replace", ""},
		{"default replace canvas", canvasComposeRequest{AudioPath: "a.wav"}, recipes.ContractCanvasFrame, "replace", ""},
		{"explicit preserve", canvasComposeRequest{AudioMode: "preserve"}, recipes.ContractHyperFrames, "preserve", ""},
		{"explicit mix remotion", canvasComposeRequest{AudioPath: "a.wav", AudioMode: "mix"}, recipes.ContractRemotion, "mix", ""},
		{"explicit mix hyperframes", canvasComposeRequest{AudioPath: "a.wav", AudioMode: "mix"}, recipes.ContractHyperFrames, "mix", ""},
		{"mix canvas rejected", canvasComposeRequest{AudioPath: "a.wav", AudioMode: "mix"}, recipes.ContractCanvasFrame, "", "mix is unsupported on the canvas-frame route"},
		{"preserve with track rejected", canvasComposeRequest{AudioPath: "a.wav", AudioMode: "preserve"}, recipes.ContractRemotion, "", "takes no audio_path"},
		{"replace without track rejected", canvasComposeRequest{AudioMode: "replace"}, recipes.ContractRemotion, "", "requires audio_path"},
		{"mix without track rejected", canvasComposeRequest{AudioMode: "mix"}, recipes.ContractHyperFrames, "", "requires audio_path"},
		{"unknown mode rejected", canvasComposeRequest{AudioPath: "a.wav", AudioMode: "duck"}, recipes.ContractRemotion, "", "want preserve, replace or mix"},
		{"slice remotion rejected", canvasComposeRequest{FromFrame: intPtr(0), ToFrame: intPtr(9)}, recipes.ContractRemotion, "", "slices are unsupported on the remotion route"},
		{"slice hyperframes rejected", canvasComposeRequest{FromFrame: intPtr(0)}, recipes.ContractHyperFrames, "", "slices are unsupported on the hyperframes route"},
		{"slice canvas ok", canvasComposeRequest{FromFrame: intPtr(0), ToFrame: intPtr(9)}, recipes.ContractCanvasFrame, "preserve", ""},
		{"determinism remotion rejected", canvasComposeRequest{DeterminismCheck: true}, recipes.ContractRemotion, "", "determinism_check is unsupported on the remotion route"},
		{"determinism canvas ok", canvasComposeRequest{DeterminismCheck: true}, recipes.ContractCanvasFrame, "preserve", ""},
		{"seed cues remotion ok", canvasComposeRequest{Seed: "s", Cues: []any{map[string]any{"at": 1.0}}}, recipes.ContractRemotion, "preserve", ""},
	} {
		mode, err := validateCanvasRouteSupport(tc.req, &canvasRecipe{contract: tc.contract})
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err = %v, want %q", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil || mode != tc.want {
			t.Errorf("%s: mode = %q, err = %v, want %q", tc.name, mode, err, tc.want)
		}
	}
	// The declared support matches the rejection behaviour above.
	for contract, wantMix := range map[recipes.Contract]bool{
		recipes.ContractCanvasFrame: false,
		recipes.ContractRemotion:    true,
		recipes.ContractHyperFrames: true,
	} {
		modes := canvasRouteSupport(contract)["audio_modes"].([]string)
		hasMix := false
		for _, m := range modes {
			hasMix = hasMix || m == "mix"
		}
		if hasMix != wantMix {
			t.Errorf("%s audio_modes = %v, want mix=%v", contract, modes, wantMix)
		}
	}
}

// decodeMonoPCM decodes a file's first audio stream to mono samples.
func decodeMonoPCM(t *testing.T, path string, sampleRate int) []float64 {
	t.Helper()
	pcm, err := fixtureCommand(t, "ffmpeg", "-v", "error", "-i", path,
		"-map", "0:a:0", "-ac", "1", "-ar", strconv.Itoa(sampleRate),
		"-f", "s16le", "-").Output()
	if err != nil {
		t.Fatalf("decode audio of %s: %v", path, err)
	}
	samples := make([]float64, len(pcm)/2)
	for i := range samples {
		samples[i] = float64(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
	}
	return samples
}

func toneDominates(samples []float64, sampleRate int, freq float64) bool {
	tone := goertzelPower(samples, sampleRate, freq)
	for _, neighbour := range []float64{freq - 100, freq + 100} {
		if tone < 4*goertzelPower(samples, sampleRate, neighbour) {
			return false
		}
	}
	return true
}

// The shared remotion/hyperframes mux: replace discards embedded
// sound, mix sums it, short tracks pad, long tracks truncate, and a
// failed mux preserves the previous file.
func TestCanvasMuxAudioModes(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	// Picture with embedded 440 Hz sound, as a remotion/hyperframes
	// recipe with its own track renders.
	embedded := filepath.Join(dir, "embedded.mp4")
	ffmpeg(t, "-v", "error",
		"-f", "lavfi", "-i", "color=c=red:s=96x64:r=24:d=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=1",
		"-map", "0:v", "-map", "1:a", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", embedded)
	supplied := filepath.Join(dir, "supplied.wav")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=733:sample_rate=48000:duration=1", supplied)

	out := filepath.Join(dir, "out.mp4")
	if err := muxCanvasAudio(t.Context(), embedded, supplied, out, canvasAudioReplace); err != nil {
		t.Fatal(err)
	}
	samples := decodeMonoPCM(t, out, 8000)
	if !toneDominates(samples, 8000, 733) {
		t.Fatal("replace: supplied 733 Hz does not dominate")
	}
	if goertzelPower(samples, 8000, 440) > goertzelPower(samples, 8000, 733)/16 {
		t.Fatal("replace: embedded 440 Hz still audible")
	}

	if err := muxCanvasAudio(t.Context(), embedded, supplied, out, canvasAudioMix); err != nil {
		t.Fatal(err)
	}
	samples = decodeMonoPCM(t, out, 8000)
	for _, freq := range []float64{440, 733} {
		if goertzelPower(samples, 8000, freq) < 16*goertzelPower(samples, 8000, freq+100) {
			t.Fatalf("mix: %v Hz not present alongside the other track", freq)
		}
	}

	// Short supplied track: padded with silence to the picture length.
	short := filepath.Join(dir, "short.wav")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=733:sample_rate=48000:duration=0.25", short)
	if err := muxCanvasAudio(t.Context(), embedded, short, out, canvasAudioReplace); err != nil {
		t.Fatal(err)
	}
	samples = decodeMonoPCM(t, out, 8000)
	if math.Abs(float64(len(samples))/8000-1) > 0.05 {
		t.Fatalf("short track: decoded %v seconds, want the 1s picture length", float64(len(samples))/8000)
	}
	if !toneDominates(samples[:2000], 8000, 733) {
		t.Fatal("short track: tone missing from its first quarter second")
	}
	tail := 0.0
	for _, s := range samples[6000:] {
		tail = math.Max(tail, math.Abs(s))
	}
	if tail > 0.02 {
		t.Fatalf("short track: padded tail is not silence, peak %v", tail)
	}

	// Long supplied track: truncated to the picture length.
	long := filepath.Join(dir, "long.wav")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=733:sample_rate=48000:duration=3", long)
	if err := muxCanvasAudio(t.Context(), embedded, long, out, canvasAudioReplace); err != nil {
		t.Fatal(err)
	}
	if facts, _, err := probe(out, 10*time.Second); err != nil ||
		math.Abs(facts["format"].(map[string]any)["duration"].(float64)-1) > 0.05 {
		t.Fatalf("long track: duration = %v, err = %v, want 1s", facts, err)
	}

	// Invalid supplied tracks are rejected by validation, and a mux
	// that fails anyway preserves the previous file byte for byte.
	previous, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	notAudio := filepath.Join(dir, "not-audio.wav")
	if err := os.WriteFile(notAudio, []byte("this is not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	videoOnly := filepath.Join(dir, "video-only.mp4")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=96x64:r=24:d=1", "-c:v", "libx264", videoOnly)
	for _, invalid := range []string{filepath.Join(dir, "missing.wav"), notAudio, videoOnly, out} {
		if err := validateCanvasAudio(t.Context(), invalid, out); err == nil {
			t.Errorf("validateCanvasAudio accepted %q", invalid)
		}
		if err := muxCanvasAudio(t.Context(), embedded, invalid, out, canvasAudioReplace); err == nil {
			t.Errorf("muxCanvasAudio accepted invalid track %q", invalid)
		}
		now, err := os.ReadFile(out)
		if err != nil || !bytes.Equal(previous, now) {
			t.Fatalf("failed mux for %q replaced the previous output", invalid)
		}
	}
}

// The M0 acceptance on the remotion route: the generated 733 Hz tone
// (with its timed impulses) supplied to a remotion recipe decodes in
// all four seconds. Before facet#118 renderCanvasRemotion never read
// audio_path and the output was silent.
func TestCanvasRemotionSuppliedAudio(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	requireFFmpeg(t)
	if findBrowserExecutable() == "" {
		t.Skip("chromium browser not available")
	}
	composer, err := filepath.Abs("../../remotion-composer")
	if err != nil || !fileExists(filepath.Join(composer, "node_modules", "@remotion", "cli", "remotion-cli.js")) {
		t.Skip("remotion composer not available beside the repo")
	}
	t.Setenv(ComposerDirEnv, composer)

	dir := t.TempDir()
	recipeDir := filepath.Join(dir, "recipe")
	if err := os.MkdirAll(filepath.Join(recipeDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.json"),
		[]byte(`{"schema_version":1,"id":"test-remotion-audio","pack":"test","version":"0.1.0","title":"Test Remotion Audio","summary":"Tiny remotion fixture.","contract":"remotion","entry":"src/index.tsx","default_fps":12,"license":"MIT"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recipeDir, "src", "index.tsx"), []byte(`import React from "react";
import { AbsoluteFill, Composition, registerRoot, useCurrentFrame } from "remotion";

export type TinyProps = { width?: number; height?: number; fps?: number; durationSeconds?: number };

const Tiny = () => {
  const frame = useCurrentFrame();
  return (
    <AbsoluteFill style={{ backgroundColor: frame % 2 === 0 ? "#112233" : "#334455" }}>
      <div style={{ color: "white", fontSize: 20 }}>frame {frame}</div>
    </AbsoluteFill>
  );
};

export const TinyComposition = () => (
  <Composition
    id="test-remotion-audio"
    component={Tiny}
    durationInFrames={48}
    fps={12}
    width={90}
    height={160}
    defaultProps={{}}
    calculateMetadata={({ props }) => {
      const p = props as TinyProps;
      const fps = p.fps ?? 12;
      const durationSeconds = p.durationSeconds ?? 4;
      return {
        width: p.width ?? 90,
        height: p.height ?? 160,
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

	fx := loadCanvasFixture(t)
	audio := filepath.Join(dir, "tone.wav")
	canvasFixtureWAV(t, fx, audio)
	out := filepath.Join(dir, "remotion.mp4")
	render := func(extra map[string]any) (map[string]any, error) {
		req := map[string]any{
			"operation": "render", "recipe_dir": recipeDir, "output_path": out,
			"width": fx.Synthetic.Width, "height": fx.Synthetic.Height,
			"fps": fx.Synthetic.FPS, "duration": fx.Synthetic.Duration,
		}
		for k, v := range extra {
			req[k] = v
		}
		body, _ := json.Marshal(req)
		res, _, err := doCanvasCompose("run", body)
		if err != nil {
			return nil, err
		}
		return res.(map[string]any), nil
	}

	// Invalid audio is rejected before rendering: the previous file
	// survives and no render happens.
	previous := []byte("previous render")
	if err := os.WriteFile(out, previous, 0o644); err != nil {
		t.Fatal(err)
	}
	notAudio := filepath.Join(dir, "not-audio.wav")
	if err := os.WriteFile(notAudio, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := render(map[string]any{"audio_path": notAudio}); err == nil ||
		!strings.Contains(err.Error(), "audio_path") {
		t.Fatalf("invalid audio render err = %v, want an audio_path rejection", err)
	}
	if now, _ := os.ReadFile(out); !bytes.Equal(previous, now) {
		t.Fatal("invalid audio render replaced the previous output")
	}
	// An unsupported slice is likewise rejected before rendering.
	if _, err := render(map[string]any{"audio_path": audio, "from_frame": 0, "to_frame": 23}); err == nil ||
		!strings.Contains(err.Error(), "slices are unsupported") {
		t.Fatalf("sliced remotion render err = %v, want a slice rejection", err)
	}
	if now, _ := os.ReadFile(out); !bytes.Equal(previous, now) {
		t.Fatal("sliced remotion render replaced the previous output")
	}

	res, err := render(map[string]any{"audio_path": audio})
	if err != nil {
		t.Fatalf("remotion render with supplied audio failed: %v", err)
	}
	if res["contract"] != "remotion" || res["audio_mode"] != "replace" || res["output"] != out {
		t.Fatalf("remotion render result = %v, want contract remotion, audio_mode replace, output %s", res, out)
	}
	facts, _, err := probe(out, 10*time.Second)
	if err != nil || !hasAudio(facts) {
		t.Fatalf("remotion output has no audio stream: %v, %v", facts, err)
	}
	if got := facts["format"].(map[string]any)["duration"].(float64); math.Abs(got-fx.Synthetic.Duration) > 0.15 {
		t.Fatalf("remotion output duration = %v, want %v", got, fx.Synthetic.Duration)
	}
	samples := decodeMonoPCM(t, out, 8000)
	for sec := 0; sec < int(fx.Synthetic.Duration); sec++ {
		window := samples[sec*8000 : (sec+1)*8000]
		if !toneDominates(window, 8000, fx.Synthetic.Audio.ToneHz) {
			t.Fatalf("second %d: supplied 733 Hz tone does not dominate", sec)
		}
	}
	// Timed impulses: each second's peak lands at its impulse time
	// (0.5s into the second), within AAC smearing tolerance.
	hi := decodeMonoPCM(t, out, 48000)
	for _, at := range fx.Synthetic.Audio.ImpulseTimes {
		start := int((at - 0.25) * 48000)
		end := int((at + 0.25) * 48000)
		peak, peakAt := 0.0, 0
		for i := start; i < end && i < len(hi); i++ {
			if v := math.Abs(hi[i]); v > peak {
				peak, peakAt = v, i
			}
		}
		if peak < 0.5 || math.Abs(float64(peakAt)/48000-at) > 0.08 {
			t.Fatalf("impulse at %vs: peak %v at %vs", at, peak, float64(peakAt)/48000)
		}
	}
}

// Adjacent canvas-frame slices carry the supplied track seeked to
// each slice: the second half starts at the track's midpoint, so its
// impulses land half a second into each of its seconds, not at the
// track's beginning.
func TestCanvasFrameAdjacentSlicesAudio(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	requireFFmpeg(t)
	if findBrowserExecutable() == "" {
		t.Skip("chromium browser not available")
	}
	fx := loadCanvasFixture(t)
	dir := t.TempDir()
	audio := filepath.Join(dir, "tone.wav")
	canvasFixtureWAV(t, fx, audio)
	recipeDir, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "canvas"))
	if err != nil {
		t.Fatal(err)
	}
	half := fx.Synthetic.Frames / 2
	for _, slice := range []struct{ from, to int }{{0, half - 1}, {half, fx.Synthetic.Frames - 1}} {
		out := filepath.Join(dir, "slice.mp4")
		req, _ := json.Marshal(map[string]any{
			"operation": "render", "recipe_dir": recipeDir, "output_path": out,
			"audio_path": audio, "width": fx.Synthetic.Width, "height": fx.Synthetic.Height,
			"fps": fx.Synthetic.FPS, "duration": fx.Synthetic.Duration,
			"from_frame": slice.from, "to_frame": slice.to,
		})
		res, _, err := doCanvasCompose("run", req)
		if err != nil {
			if strings.Contains(err.Error(), "ERR_BLOCKED_BY_ADMINISTRATOR") {
				t.Skipf("sandbox Chromium policy blocks loopback navigation: %v", err)
			}
			t.Fatalf("slice %d-%d render failed: %v", slice.from, slice.to, err)
		}
		if res.(map[string]any)["audio_mode"] != "replace" {
			t.Fatalf("slice %d-%d audio_mode = %v, want replace", slice.from, slice.to, res)
		}
		facts, _, err := probe(out, 10*time.Second)
		if err != nil || !hasAudio(facts) {
			t.Fatalf("slice %d-%d has no audio: %v, %v", slice.from, slice.to, facts, err)
		}
		if got := facts["format"].(map[string]any)["duration"].(float64); math.Abs(got-fx.Synthetic.Duration/2) > 0.15 {
			t.Fatalf("slice %d-%d duration = %v, want %v", slice.from, slice.to, got, fx.Synthetic.Duration/2)
		}
		samples := decodeMonoPCM(t, out, 8000)
		for sec := 0; sec < int(fx.Synthetic.Duration/2); sec++ {
			if !toneDominates(samples[sec*8000:(sec+1)*8000], 8000, fx.Synthetic.Audio.ToneHz) {
				t.Fatalf("slice %d-%d second %d: 733 Hz does not dominate", slice.from, slice.to, sec)
			}
		}
		hi := decodeMonoPCM(t, out, 48000)
		for _, at := range []float64{0.5, 1.5} {
			peak, peakAt := 0.0, 0
			for i := int((at - 0.25) * 48000); i < int((at+0.25)*48000) && i < len(hi); i++ {
				if v := math.Abs(hi[i]); v > peak {
					peak, peakAt = v, i
				}
			}
			if peak < 0.5 || math.Abs(float64(peakAt)/48000-at) > 0.08 {
				t.Fatalf("slice %d-%d impulse at %vs: peak %v at %vs", slice.from, slice.to, at, peak, float64(peakAt)/48000)
			}
		}
	}
	// A failed canvas-frame render preserves the previous file: an
	// undecodable track is rejected before the runner starts.
	out := filepath.Join(dir, "slice.mp4")
	previous, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	notAudio := filepath.Join(dir, "not-audio.wav")
	if err := os.WriteFile(notAudio, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(map[string]any{
		"operation": "render", "recipe_dir": recipeDir, "output_path": out,
		"audio_path": notAudio, "duration": fx.Synthetic.Duration,
	})
	if _, _, err := doCanvasCompose("run", req); err == nil {
		t.Fatal("canvas-frame render accepted undecodable audio")
	}
	if now, _ := os.ReadFile(out); !bytes.Equal(previous, now) {
		t.Fatal("failed canvas-frame render replaced the previous output")
	}
}
