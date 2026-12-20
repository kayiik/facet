package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	facet "github.com/kayiik/facet"
	"github.com/kayiik/facet/internal/recipes"
)

// CanvasManifest describes a canvas-frame recipe's static dimensions and timing.
type CanvasManifest struct {
	ID       string  `json:"id,omitempty"`
	Name     string  `json:"name,omitempty"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	FPS      float64 `json:"fps"`
	Duration float64 `json:"duration"`
	Seed     any     `json:"seed,omitempty"`
}

// ValidateCanvasManifest checks that a canvas-frame manifest has valid positive
// dimensions, frame rate, and duration, and returns the total frame count.
func ValidateCanvasManifest(m CanvasManifest) (int, error) {
	if m.Width <= 0 || m.Width > 7680 {
		return 0, fmt.Errorf("manifest width must be in 1..7680, got %d", m.Width)
	}
	if m.Height <= 0 || m.Height > 4320 {
		return 0, fmt.Errorf("manifest height must be in 1..4320, got %d", m.Height)
	}
	if math.IsNaN(m.FPS) || math.IsInf(m.FPS, 0) || m.FPS <= 0 || m.FPS > 240 {
		return 0, fmt.Errorf("manifest fps must be in (0, 240], got %v", m.FPS)
	}
	if math.IsNaN(m.Duration) || math.IsInf(m.Duration, 0) || m.Duration <= 0 || m.Duration > 3600 {
		return 0, fmt.Errorf("manifest duration must be in (0, 3600], got %v", m.Duration)
	}
	total := int(math.Round(m.Duration * m.FPS))
	if total < 1 {
		total = 1
	}
	return total, nil
}

// ResolveCanvasSlice validates optional inclusive [fromFrame, toFrame] bounds
// against totalFrames, defaulting omitted bounds to [0, totalFrames-1].
func ResolveCanvasSlice(totalFrames int, fromFrame, toFrame *int) (int, int, error) {
	if totalFrames <= 0 {
		return 0, 0, fmt.Errorf("totalFrames must be positive, got %d", totalFrames)
	}
	start := 0
	if fromFrame != nil {
		start = *fromFrame
	}
	end := totalFrames - 1
	if toFrame != nil {
		end = *toFrame
	}
	if start < 0 || start >= totalFrames {
		return 0, 0, fmt.Errorf("from_frame %d out of bounds [0, %d]", start, totalFrames-1)
	}
	if end < 0 || end >= totalFrames {
		return 0, 0, fmt.Errorf("to_frame %d out of bounds [0, %d]", end, totalFrames-1)
	}
	if start > end {
		return 0, 0, fmt.Errorf("from_frame (%d) cannot exceed to_frame (%d)", start, end)
	}
	return start, end, nil
}

// CanvasHashSeed computes the 32-bit FNV-1a seed hash for (seed, frame),
// matching both Node's hashSeed and the Chromium harness's hashSeed32 in
// scripts/canvas-runner.mjs.
func CanvasHashSeed(seed string, frame int) uint32 {
	s := seed + ":" + strconv.Itoa(frame)
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

// NewCanvasSeededRNG returns a deterministic Mulberry32 PRNG in [0, 1) seeded
// from (seed, frame) via 32-bit FNV-1a, matching scripts/canvas-runner.mjs and
// the Chromium render harness.
func NewCanvasSeededRNG(seed string, frame int) func() float64 {
	state := CanvasHashSeed(seed, frame)
	return func() float64 {
		state += 0x6d2b79f5
		t := state
		t = (t ^ (t >> 15)) * (t | 1)
		t ^= t + (t^(t>>7))*(t|61)
		return float64(t^(t>>14)) / 4294967296.0
	}
}

type canvasComposeRequest struct {
	Operation        string         `json:"operation"`
	Recipe           string         `json:"recipe,omitempty"`
	RecipeDir        string         `json:"recipe_dir,omitempty"`
	Entry            string         `json:"entry,omitempty"`
	OutputPath       string         `json:"output_path,omitempty"`
	AudioPath        string         `json:"audio_path,omitempty"`
	AudioMode        string         `json:"audio_mode,omitempty"`
	Width            int            `json:"width,omitempty"`
	Height           int            `json:"height,omitempty"`
	FPS              float64        `json:"fps,omitempty"`
	Duration         float64        `json:"duration,omitempty"`
	Seed             string         `json:"seed,omitempty"`
	Props            map[string]any `json:"props,omitempty"`
	Cues             []any          `json:"cues,omitempty"`
	FromFrame        *int           `json:"from_frame,omitempty"`
	ToFrame          *int           `json:"to_frame,omitempty"`
	DeterminismCheck bool           `json:"determinism_check,omitempty"`
	TimeoutSeconds   int            `json:"timeout_seconds,omitempty"`
}

// canvasRecipe is a recipe_dir resolved to the runtime that renders it.
// A directory with a recipe.json renders from its manifest whatever its
// contract; a directory without one is a legacy canvas-frame recipe whose
// entry is recipe.mjs.
type canvasRecipe struct {
	dir         string
	id          string
	contract    recipes.Contract
	entryRel    string // entry relative to dir, slash-separated
	entryAbs    string
	defaultFPS  int
	shapes      []string
	propsSchema map[string]any
}

// resolveCanvasRecipe reads recipe.json in recipeDir when present and
// resolves the recipe's contract and entry. An explicit entry wins over
// the manifest. An unknown contract fails naming the contract, never a
// missing recipe.mjs.
func resolveCanvasRecipe(recipeDir, explicitEntry string) (*canvasRecipe, error) {
	abs, err := filepath.Abs(recipeDir)
	if err != nil {
		return nil, failure("invalid_request", "recipe_dir cannot be resolved", map[string]any{"path": recipeDir})
	}
	resolved := &canvasRecipe{dir: abs, id: filepath.Base(abs), contract: recipes.ContractCanvasFrame}
	data, err := os.ReadFile(filepath.Join(abs, "recipe.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, failure("invalid_request", "recipe.json cannot be read: "+err.Error(), map[string]any{"path": filepath.Join(abs, "recipe.json")})
		}
	} else {
		var manifest recipes.Recipe
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, failure("invalid_request", "recipe.json is not valid JSON: "+err.Error(), map[string]any{"path": filepath.Join(abs, "recipe.json")})
		}
		if manifest.ID != "" {
			resolved.id = manifest.ID
		}
		resolved.defaultFPS = manifest.DefaultFPS
		resolved.shapes = manifest.Shapes
		resolved.propsSchema = manifest.PropsSchema
		switch contract := manifest.Contract; contract {
		case "", recipes.ContractRemotion, recipes.ContractHyperFrames, recipes.ContractCanvasFrame:
			if contract != "" {
				resolved.contract = contract
			}
		default:
			return nil, failure("invalid_request", fmt.Sprintf("recipe %q has unknown contract %q; want one of remotion, hyperframes, canvas-frame", resolved.id, string(contract)), map[string]any{"recipe": resolved.id, "contract": string(contract)})
		}
		resolved.entryRel = manifest.Entry
	}
	if explicitEntry != "" {
		resolved.entryRel = explicitEntry
	}
	if resolved.entryRel == "" {
		if resolved.contract == recipes.ContractCanvasFrame {
			resolved.entryRel = "recipe.mjs"
		} else {
			return nil, failure("invalid_request", fmt.Sprintf("recipe %q (%s) names no entry", resolved.id, string(resolved.contract)), map[string]any{"recipe": resolved.id, "contract": string(resolved.contract)})
		}
	}
	entryAbs, err := filepath.Abs(filepath.Join(abs, filepath.FromSlash(resolved.entryRel)))
	if err != nil {
		return nil, failure("invalid_request", "recipe entry cannot be resolved", map[string]any{"entry": resolved.entryRel})
	}
	if rel, err := filepath.Rel(abs, entryAbs); err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, failure("invalid_request", fmt.Sprintf("recipe entry escapes recipe_dir: %s", resolved.entryRel), map[string]any{"entry": resolved.entryRel})
	}
	resolved.entryAbs = entryAbs
	resolved.entryRel = filepath.ToSlash(resolved.entryRel)
	if !fileExists(entryAbs) {
		return nil, failure("input_not_found", fmt.Sprintf("recipe entry not found: %s", entryAbs), map[string]any{"entry": entryAbs})
	}
	return resolved, nil
}

// Supplied-sound semantics (facet#118), the same on every route:
//
//   - preserve: no supplied track; the recipe's own (embedded) sound is
//     kept exactly as rendered. Canvas-frame recipes embed no sound, so
//     preserve renders silent there.
//   - replace: the supplied audio_path track replaces any embedded
//     sound. A track shorter than the picture is padded with silence, a
//     longer one is truncated; the picture's length never changes. On a
//     sliced canvas-frame render the track is seeked to the slice's
//     first frame first.
//   - mix: the supplied track is summed with the embedded sound
//     (levels add; neither is ducked or normalised). Canvas-frame has
//     no embedded sound to mix with, so mix is rejected there before
//     rendering — use replace.
//
// audio_mode defaults to preserve without audio_path and replace with
// one, which is what the hyperframes and canvas-frame routes always
// did; the remotion route used to drop audio_path silently. A mode
// that contradicts audio_path (preserve with a track, replace/mix
// without one) is rejected before rendering, as is any supplied track
// that does not decode to an audio stream.
const (
	canvasAudioPreserve = "preserve"
	canvasAudioReplace  = "replace"
	canvasAudioMix      = "mix"
)

// canvasRouteSupport declares, per contract, what canvas_compose
// honours. Anything declared unsupported is rejected before rendering
// rather than silently dropped: slices and the determinism check are
// canvas-frame only (its stopped-clock runner renders frame ranges
// and re-renders sample frames); seed and cues reach remotion and
// hyperframes recipes as props.seed / props.cues, where the recipe
// decides what they do, and canvas-frame's runner injects them into
// every frame. Validate is a deep check only on canvas-frame (it
// renders sample frames twice); on the other routes it resolves the
// recipe, validates props and the audio request, and renders nothing.
func canvasRouteSupport(contract recipes.Contract) map[string]any {
	switch contract {
	case recipes.ContractRemotion, recipes.ContractHyperFrames:
		return map[string]any{
			"contract":          string(contract),
			"audio_modes":       []string{canvasAudioPreserve, canvasAudioReplace, canvasAudioMix},
			"validation":        "recipe, props and audio request; renders nothing",
			"seed":              "delivered as props.seed",
			"cues":              "delivered as props.cues",
			"slices":            "unsupported",
			"determinism_check": "unsupported",
		}
	default:
		return map[string]any{
			"contract":          string(recipes.ContractCanvasFrame),
			"audio_modes":       []string{canvasAudioPreserve, canvasAudioReplace},
			"validation":        "renders sample frames twice and compares them",
			"seed":              "seeded per-frame RNG injected by the runner",
			"cues":              "injected into every frame by the runner",
			"slices":            "from_frame/to_frame, audio seeked to the slice",
			"determinism_check": "supported",
		}
	}
}

// resolveCanvasAudioMode validates the request's audio mode against
// the route and returns the effective mode.
func resolveCanvasAudioMode(r canvasComposeRequest, contract recipes.Contract) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(r.AudioMode))
	if mode == "" {
		if r.AudioPath != "" {
			mode = canvasAudioReplace
		} else {
			mode = canvasAudioPreserve
		}
	}
	switch mode {
	case canvasAudioPreserve:
		if r.AudioPath != "" {
			return "", failure("invalid_request", "audio_mode preserve keeps the recipe's embedded sound and takes no audio_path; use replace or mix to supply a track", nil)
		}
	case canvasAudioReplace, canvasAudioMix:
		if r.AudioPath == "" {
			return "", failure("invalid_request", "audio_mode "+mode+" requires audio_path", nil)
		}
		if mode == canvasAudioMix && contract == recipes.ContractCanvasFrame {
			return "", failure("invalid_request", "audio_mode mix is unsupported on the canvas-frame route: canvas-frame recipes embed no sound to mix with; use replace", nil)
		}
	default:
		return "", failure("invalid_request", fmt.Sprintf("audio_mode %q is unknown; want preserve, replace or mix", r.AudioMode), nil)
	}
	return mode, nil
}

// validateCanvasRouteSupport rejects, before any rendering, requests
// the resolved route cannot honour.
func validateCanvasRouteSupport(r canvasComposeRequest, resolved *canvasRecipe) (string, error) {
	mode, err := resolveCanvasAudioMode(r, resolved.contract)
	if err != nil {
		return "", err
	}
	if resolved.contract != recipes.ContractCanvasFrame {
		if r.FromFrame != nil || r.ToFrame != nil {
			return "", failure("invalid_request", fmt.Sprintf("from_frame/to_frame slices are unsupported on the %s route; slices are canvas-frame only", resolved.contract), nil)
		}
		if r.DeterminismCheck {
			return "", failure("invalid_request", fmt.Sprintf("determinism_check is unsupported on the %s route; it is canvas-frame only", resolved.contract), nil)
		}
	}
	return mode, nil
}

// validateCanvasAudio checks a supplied track before rendering: it
// must exist, differ from the output, probe with an audio stream of
// positive duration, and decode end to end. A track that fails here
// never reaches a renderer, so a previous output file is untouched.
func validateCanvasAudio(ctx context.Context, audioPath, outputPath string) error {
	if err := inputPath(audioPath); err != nil {
		return err
	}
	if outputPath != "" && samePath(outputPath, audioPath) {
		return failure("invalid_request", "output_path must differ from audio_path", nil)
	}
	if _, err := lookPath("ffprobe"); err != nil {
		return failure("dependency_missing", "ffprobe is required to validate audio_path", nil)
	}
	if _, err := lookPath("ffmpeg"); err != nil {
		return failure("dependency_missing", "ffmpeg is required to validate audio_path", nil)
	}
	facts, _, err := probeContext(ctx, audioPath)
	if err != nil {
		return failure("invalid_request", "audio_path cannot be probed as media: "+audioPath, map[string]any{"path": audioPath})
	}
	if !hasAudio(facts) {
		return failure("invalid_request", "audio_path has no audio stream: "+audioPath, map[string]any{"path": audioPath})
	}
	if dur, _ := facts["format"].(map[string]any)["duration"].(float64); !(dur > 0) || math.IsInf(dur, 0) {
		return failure("invalid_request", "audio_path has no positive duration: "+audioPath, map[string]any{"path": audioPath})
	}
	if _, err := runCommandContext(ctx, "ffmpeg", "-v", "error", "-xerror", "-i", audioPath,
		"-map", "0:a:0", "-f", "null", "-"); err != nil {
		return failure("invalid_request", "audio_path does not decode as audio: "+audioPath, map[string]any{"path": audioPath})
	}
	return nil
}

// muxCanvasAudio finishes a remotion/hyperframes render with the
// supplied track: replace discards the embedded sound, mix sums the
// two. The supplied track is padded with silence or truncated to the
// picture's length, so short and long inputs both keep the rendered
// duration. The result is written beside the output and renamed over
// it only on success, so a failed mux preserves the previous file.
func muxCanvasAudio(ctx context.Context, video, audio, output, mode string) error {
	if samePath(audio, output) {
		return failure("invalid_request", "output_path must differ from audio_path", nil)
	}
	duration, err := probeDurationContext(ctx, video, 30*time.Second)
	if err != nil || !(duration > 0) {
		return failure("output_validation_failed", "rendered video has no positive duration to mux audio against", map[string]any{"path": video})
	}
	temp, cleanup, err := temporaryOutput(output)
	if err != nil {
		return err
	}
	defer cleanup()
	args := []string{"-v", "error", "-n", "-xerror", "-abort_on", "empty_output_stream",
		"-i", video, "-i", audio}
	if mode == canvasAudioMix && hasAudioStream(ctx, video) {
		args = append(args,
			"-filter_complex", "[0:a:0]apad[embedded];[1:a:0]apad[supplied];[embedded][supplied]amix=inputs=2:duration=longest:dropout_transition=0:normalize=0[mixed]",
			"-map", "0:v:0", "-map", "[mixed]")
	} else {
		// Replace, or mix against a render with no embedded track:
		// the supplied track is the whole soundtrack either way.
		args = append(args, "-map", "0:v:0", "-map", "1:a:0", "-af", "apad")
	}
	args = append(args, "-c:v", "copy", "-c:a", "aac", "-b:a", "192k",
		"-t", strconv.FormatFloat(duration, 'f', -1, 64), temp)
	if _, err := runCommandContext(ctx, "ffmpeg", args...); err != nil {
		var tf *toolFailure
		if errors.As(err, &tf) {
			tf.err.Message = "canvas_compose audio mux failed: " + tf.err.Message
		}
		return err
	}
	return finalizeOutput(temp, output, true)
}

// renderCanvasRemotion renders a remotion recipe through the atelier path:
// the manifest entry is a .tsx registering one composition, whose id is the
// recipe id by convention. Request dimensions ride in the composition props,
// where calculateMetadata reads them.
func renderCanvasRemotion(ctx context.Context, r canvasComposeRequest, resolved *canvasRecipe, tmo time.Duration) (any, []string, error) {
	mode, err := validateCanvasRouteSupport(r, resolved)
	if err != nil {
		return nil, nil, err
	}
	outPath := defaultCanvasOutput(ctx, r)
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
	}
	if r.AudioPath != "" {
		if err := validateCanvasAudio(ctx, r.AudioPath, absOut); err != nil {
			return nil, nil, err
		}
		if info, err := os.Stat(absOut); err == nil && !info.Mode().IsRegular() {
			return nil, nil, failure("invalid_request", "output_path must name a file", map[string]any{"path": outPath})
		}
	}
	props := map[string]any{}
	for k, v := range r.Props {
		props[k] = v
	}
	// Seed and cues ride in props, where the recipe reads them; the
	// request's values win over any props of the same name.
	if r.Seed != "" {
		props["seed"] = r.Seed
	}
	if r.Cues != nil {
		props["cues"] = r.Cues
	}
	if r.Width > 0 {
		if _, ok := props["width"]; !ok {
			props["width"] = r.Width
		}
	}
	if r.Height > 0 {
		if _, ok := props["height"]; !ok {
			props["height"] = r.Height
		}
	}
	if r.FPS > 0 {
		if _, ok := props["fps"]; !ok {
			props["fps"] = r.FPS
		}
	}
	if r.Duration > 0 {
		props["durationSeconds"] = r.Duration
		props["duration"] = r.Duration
	}
	bespoke := map[string]any{"entry": resolved.entryAbs, "composition_id": resolved.id}
	if len(props) > 0 {
		data, err := json.Marshal(props)
		if err != nil {
			return nil, nil, failure("invalid_request", "canvas_compose props cannot be encoded: "+err.Error(), nil)
		}
		propsFile, err := os.CreateTemp("", "facet-canvas-remotion-props-*.json")
		if err != nil {
			return nil, nil, failure("command_failed", "cannot stage remotion props: "+err.Error(), nil)
		}
		defer os.Remove(propsFile.Name())
		if _, err := propsFile.Write(data); err != nil {
			_ = propsFile.Close()
			return nil, nil, failure("command_failed", "cannot stage remotion props: "+err.Error(), nil)
		}
		if err := propsFile.Close(); err != nil {
			return nil, nil, failure("command_failed", "cannot stage remotion props: "+err.Error(), nil)
		}
		bespoke["props_path"] = propsFile.Name()
	}
	// canvas_compose promises a render, not loudness normalisation: a
	// recipe's track is usually the silent track Remotion adds, and
	// loudnorm on (near-)silent audio is undefined — ffmpeg fails the
	// whole render with NaN. A recipe with real audio keeps it as the
	// composition mixed it (preserve), or as the embedded half of a
	// mix; replace discards it for the supplied track.
	//
	// With a supplied track the composition renders to an intermediate
	// beside the output and the mux publishes the final file, so a
	// failed render or mux preserves the previous output. Preserve
	// renders straight to the output, which the atelier path already
	// publishes atomically.
	renderPath := absOut
	if mode != canvasAudioPreserve {
		if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
			return nil, nil, failure("command_failed", "output directory could not be created", map[string]any{"error": bounded(err.Error())})
		}
		intermediate, cleanup, err := temporaryOutput(absOut)
		if err != nil {
			return nil, nil, err
		}
		defer cleanup()
		renderPath = intermediate
	}
	raw := map[string]any{"output_path": renderPath, "timeout_seconds": float64(tmo / time.Second), "loudness_target": 0.0}
	result, warnings, err := doAtelierRender(ctx, "run", raw, bespoke)
	if err != nil {
		return nil, nil, err
	}
	if mode != canvasAudioPreserve {
		if err := muxCanvasAudio(ctx, renderPath, r.AudioPath, absOut, mode); err != nil {
			return nil, nil, err
		}
	}
	m, ok := result.(map[string]any)
	if !ok {
		m = map[string]any{}
	}
	m["operation"] = "render"
	m["contract"] = string(recipes.ContractRemotion)
	m["recipe"] = resolved.id
	m["entry"] = resolved.entryRel
	m["audio_mode"] = mode
	m["output"] = outPath
	if mode != canvasAudioPreserve {
		// The atelier facts describe the intermediate; report the
		// published file's.
		if facts, factWarnings, err := probeContext(ctx, absOut); err == nil {
			m["output_facts"] = facts
			warnings = append(warnings, factWarnings...)
		}
	}
	return m, warnings, nil
}

// renderCanvasHyperframes renders a hyperframes recipe with the HyperFrames
// CLI: the recipe directory is its workspace, staged aside so the locally
// installed GSAP bundle can be vendored in when the composition references
// it, exactly as a scaffolded workspace carries it.
func renderCanvasHyperframes(ctx context.Context, r canvasComposeRequest, resolved *canvasRecipe, tmo time.Duration) (any, []string, error) {
	mode, err := validateCanvasRouteSupport(r, resolved)
	if err != nil {
		return nil, nil, err
	}
	outPath := defaultCanvasOutput(ctx, r)
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
	}
	if r.AudioPath != "" {
		if err := validateCanvasAudio(ctx, r.AudioPath, absOut); err != nil {
			return nil, nil, err
		}
		if info, err := os.Stat(absOut); err == nil && !info.Mode().IsRegular() {
			return nil, nil, failure("invalid_request", "output_path must name a file", map[string]any{"path": outPath})
		}
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return nil, nil, failure("command_failed", "output directory could not be created", map[string]any{"error": bounded(err.Error())})
	}
	workDir, err := os.MkdirTemp("", "facet-canvas-hyperframes-*")
	if err != nil {
		return nil, nil, failure("command_failed", "cannot stage the hyperframes workspace: "+err.Error(), nil)
	}
	defer os.RemoveAll(workDir)
	staged := filepath.Join(workDir, "recipe")
	if err := copyTree(resolved.dir, staged); err != nil {
		return nil, nil, failure("command_failed", "cannot stage the hyperframes workspace: "+err.Error(), nil)
	}
	entryData, _ := os.ReadFile(filepath.Join(staged, filepath.FromSlash(resolved.entryRel)))
	if strings.Contains(string(entryData), "assets/vendor/gsap.min.js") {
		gsapSrc := hyperframesGSAP()
		if gsapSrc == "" {
			return nil, nil, failure("dependency_missing", "this hyperframes recipe needs gsap.min.js; install Facet's hyperframes component", nil)
		}
		vendorDir := filepath.Join(staged, "assets", "vendor")
		if err := os.MkdirAll(vendorDir, 0o755); err != nil {
			return nil, nil, failure("command_failed", "cannot stage the hyperframes workspace: "+err.Error(), nil)
		}
		if err := copyFile(gsapSrc, filepath.Join(vendorDir, "gsap.min.js")); err != nil {
			return nil, nil, failure("command_failed", "cannot stage gsap.min.js: "+err.Error(), nil)
		}
	}
	// Stage the prop contract into the composition: props used to be
	// silently dropped for hyperframes recipes (facet#100). Seed and
	// cues ride in props, where the recipe reads them.
	if len(entryData) > 0 {
		props := map[string]any{}
		for k, v := range r.Props {
			props[k] = v
		}
		if r.Seed != "" {
			props["seed"] = r.Seed
		}
		if r.Cues != nil {
			props["cues"] = r.Cues
		}
		injected := injectHyperframesProps(string(entryData), props, r.Duration, r.Width, r.Height)
		if injected != string(entryData) {
			if err := os.WriteFile(filepath.Join(staged, filepath.FromSlash(resolved.entryRel)), []byte(injected), 0o644); err != nil {
				return nil, nil, failure("command_failed", "cannot stage hyperframes props: "+err.Error(), nil)
			}
		}
	}
	fps := r.FPS
	if fps <= 0 {
		fps = float64(resolved.defaultFPS)
	}
	if fps <= 0 {
		fps = 30
	}
	// Keep the intermediate video off the requested output path, beside
	// it so publishing is a rename. A failed render or audio mux must
	// not publish a silent render or destroy the previous file.
	renderPath, cleanupRender, err := temporaryOutput(absOut)
	if err != nil {
		return nil, nil, err
	}
	defer cleanupRender()
	ctx, cancel := context.WithTimeout(ctx, tmo)
	defer cancel()
	stdout, _, events, err := runHyperFrames(ctx, tmo, staged, true, "render", hyperframesRenderArgs(renderPath, int(math.Round(fps)), "standard")...)
	if err != nil {
		return nil, nil, hyperframesFailure("render", stdout, err)
	}
	if !fileExists(renderPath) {
		return nil, nil, failure("output_validation_failed", "hyperframes render finished but wrote no output", map[string]any{"path": outPath})
	}
	if mode == canvasAudioPreserve {
		if err := finalizeOutput(renderPath, absOut, true); err != nil {
			return nil, nil, err
		}
	} else if err := muxCanvasAudio(ctx, renderPath, r.AudioPath, absOut, mode); err != nil {
		return nil, nil, err
	}
	return map[string]any{
		"operation": "render", "contract": string(recipes.ContractHyperFrames),
		"recipe": resolved.id, "entry": resolved.entryRel, "output": outPath,
		"audio_mode": mode, "progress_events": events,
	}, nil, nil
}

// defaultCanvasOutput resolves a render's output path: the request's, else
// the call's default.
func defaultCanvasOutput(ctx context.Context, r canvasComposeRequest) string {
	if r.OutputPath != "" {
		return r.OutputPath
	}
	return defaultOutput(ctx, "canvas_render.mp4")
}

func doCanvasCompose(op string, data []byte) (any, []string, error) {
	return doCanvasComposeContext(context.Background(), op, data)
}

func doCanvasComposeContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r canvasComposeRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	operation := r.Operation
	if operation == "" {
		operation = "render"
	}
	tmo, err := positiveTimeout(r.TimeoutSeconds, 1800)
	if err != nil {
		return nil, nil, err
	}
	if r.Recipe != "" {
		if r.RecipeDir != "" || r.Entry != "" {
			return nil, nil, failure("invalid_request", "use recipe for an installed ID or recipe_dir for a local project, not both or an entry override", nil)
		}
		r.RecipeDir, err = recipes.InstalledDir(r.Recipe)
		if err != nil {
			return nil, nil, failure("invalid_request", err.Error(), nil)
		}
	}
	if op == "estimate" {
		return estimateResult([]string{"canvas_" + operation}), nil, nil
	}

	switch operation {
	case "doctor":
		nodePath, nodeErr := lookPath("node")
		ffmpegPath, ffmpegErr := lookPath("ffmpeg")
		browserPath := findBrowserExecutable()
		runnerOK := len(facet.CanvasRunner) > 0
		renderer, rendererErr := ProbeCanvasRenderer(ctx)
		return map[string]any{
			"operation": "doctor",
			"renderer":  renderer,
			"routes": []map[string]any{
				canvasRouteSupport(recipes.ContractCanvasFrame),
				canvasRouteSupport(recipes.ContractRemotion),
				canvasRouteSupport(recipes.ContractHyperFrames),
			},
			"runtime_check": map[string]any{
				"runtime_available": nodeErr == nil && ffmpegErr == nil && browserPath != "" && runnerOK && rendererErr == nil,
				"node_available":    nodeErr == nil,
				"node_path":         nodePath,
				"browser_available": browserPath != "",
				"browser_path":      browserPath,
				"ffmpeg_available":  ffmpegErr == nil,
				"ffmpeg_path":       ffmpegPath,
				"runner_bundled":    runnerOK,
			},
		}, nil, nil

	case "validate", "render":
		if strings.TrimSpace(r.RecipeDir) == "" {
			return nil, nil, failure("invalid_request", "recipe or recipe_dir is required for canvas_compose "+operation, nil)
		}
		if r.FromFrame != nil && *r.FromFrame < 0 {
			return nil, nil, failure("invalid_request", "from_frame must be >= 0", nil)
		}
		if r.ToFrame != nil && *r.ToFrame < 0 {
			return nil, nil, failure("invalid_request", "to_frame must be >= 0", nil)
		}
		if r.FromFrame != nil && r.ToFrame != nil && *r.FromFrame > *r.ToFrame {
			return nil, nil, failure("invalid_request", "from_frame cannot exceed to_frame", nil)
		}
		if _, err := lookPath("node"); err != nil {
			return nil, nil, failure("dependency_missing", "node is required to run canvas_compose", nil)
		}
		browserPath := findBrowserExecutable()
		if browserPath == "" {
			return nil, nil, failure("dependency_missing", "a Chromium browser is required to run canvas_compose; install Facet's browser component", nil)
		}
		ffmpegPath := ""
		if operation == "render" {
			var err error
			ffmpegPath, err = lookPath("ffmpeg")
			if err != nil {
				return nil, nil, failure("dependency_missing", "ffmpeg is required to render with canvas_compose", nil)
			}
		}

		// A recipe_dir renders from its manifest whatever its contract:
		// canvas-frame through the stopped-clock runner, remotion and
		// hyperframes through their own runtimes. The manifest entry wins
		// over the old recipe.mjs default; an explicit entry still wins.
		resolved, err := resolveCanvasRecipe(r.RecipeDir, r.Entry)
		if err != nil {
			return nil, nil, err
		}
		// Standard duration/content prop contract + props_schema
		// validation, before any renderer starts (facet#100).
		propWarnings, err := normalizeCanvasProps(&r, resolved)
		if err != nil {
			return nil, nil, err
		}
		// Route support and the supplied track are validated before
		// any renderer starts (facet#118): an unsupported slice,
		// determinism check, audio mode or undecodable track fails
		// here, with the previous output untouched.
		audioMode, err := validateCanvasRouteSupport(r, resolved)
		if err != nil {
			return nil, nil, err
		}
		if r.AudioPath != "" {
			outForCheck := ""
			if operation == "render" || r.OutputPath != "" {
				outForCheck = defaultCanvasOutput(ctx, r)
			}
			if err := validateCanvasAudio(ctx, r.AudioPath, outForCheck); err != nil {
				return nil, nil, err
			}
		}
		switch resolved.contract {
		case recipes.ContractRemotion:
			if operation == "validate" {
				return map[string]any{
					"operation": "validate", "contract": string(recipes.ContractRemotion),
					"recipe": resolved.id, "entry": resolved.entryRel, "composition_id": resolved.id,
					"duration": r.Duration, "audio_mode": audioMode,
					"route_support": canvasRouteSupport(resolved.contract),
				}, propWarnings, nil
			}
			result, warnings, err := renderCanvasRemotion(ctx, r, resolved, tmo)
			return result, append(propWarnings, warnings...), err
		case recipes.ContractHyperFrames:
			if operation == "validate" {
				return map[string]any{
					"operation": "validate", "contract": string(recipes.ContractHyperFrames),
					"recipe": resolved.id, "entry": resolved.entryRel,
					"duration": r.Duration, "audio_mode": audioMode,
					"route_support": canvasRouteSupport(resolved.contract),
				}, propWarnings, nil
			}
			result, warnings, err := renderCanvasHyperframes(ctx, r, resolved, tmo)
			return result, append(propWarnings, warnings...), err
		}

		runnerPath, cleanup, err := materializeCanvasRunner()
		if err != nil {
			return nil, nil, failure("command_failed", "unable to prepare bundled canvas runner", map[string]any{"error": bounded(err.Error())})
		}
		defer cleanup()

		args := []string{runnerPath, "--recipe-dir", r.RecipeDir, "--browser", browserPath, "--entry", resolved.entryRel}

		var outPath, absOut, renderPath string
		if operation == "validate" {
			// No output: the runner only checks the recipe.
		} else {
			outPath = r.OutputPath
			if outPath == "" {
				outPath = defaultOutput(ctx, "canvas_render.mp4")
			}
			var err error
			absOut, err = filepath.Abs(outPath)
			if err != nil {
				return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
			}
			if info, err := os.Stat(absOut); err == nil && !info.Mode().IsRegular() {
				return nil, nil, failure("invalid_request", "output_path must name a file", map[string]any{"path": outPath})
			}
			if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
				return nil, nil, failure("command_failed", "output directory could not be created", map[string]any{"error": bounded(err.Error())})
			}
			// Render beside the output and publish on success only:
			// the runner's ffmpeg writes its target directly, so
			// aiming it at the output would destroy the previous
			// file on any failed render (facet#118).
			var cleanupRender func()
			renderPath, cleanupRender, err = temporaryOutput(absOut)
			if err != nil {
				return nil, nil, err
			}
			defer cleanupRender()
			args = append(args, "--output", renderPath, "--ffmpeg", ffmpegPath)
		}
		args = append(args, canvasRunnerFlags(r, resolved, operation)...)

		// Stream the runner's stderr: facet-progress lines become
		// milestones as frames complete (facet#97), and a silent stage
		// heartbeats. The timeout names this stage and last progress.
		reporter := newCanvasProgressReporter(ctx, operation)
		stage := "canvas_compose " + operation
		reportProgress(ctx, Progress{Tool: "canvas_compose", Stage: operation,
			Message: stage + ": starting (" + resolved.id + ")"})
		stdout, stderr, err := runCommandStreaming(ctx, tmo, "", nil, stage,
			func(stream, line string) {
				if stream == "stderr" {
					reporter.line(line)
				}
			},
			func(elapsed time.Duration) {
				reportProgress(ctx, Progress{Tool: "canvas_compose", Stage: operation,
					Message: fmt.Sprintf("%s: still running (%s elapsed)", stage, elapsed)})
			},
			"node", args...)
		if err != nil {
			var tf *toolFailure
			msg := strings.TrimSpace(stripCanvasProgressLines(string(stderr)))
			if errors.As(err, &tf) {
				if msg == "" {
					if s, ok := tf.err.Details["stderr"].(string); ok {
						msg = strings.TrimSpace(s)
					}
				}
				if msg != "" {
					tf.err.Message = "canvas_compose " + operation + " failed: " + bounded(msg)
					tf.err.Details["stderr"] = bounded(msg)
				} else {
					tf.err.Message = "canvas_compose " + operation + " failed: " + tf.err.Message
				}
				return nil, nil, tf
			}
			return nil, nil, failure("command_failed", "canvas_compose "+operation+" failed: "+strings.TrimSpace(string(stderr)), map[string]any{"output": bounded(string(stdout)), "stderr": bounded(string(stderr))})
		}

		var parsed map[string]any
		if err := json.Unmarshal(stdout, &parsed); err != nil {
			return nil, nil, failure("output_validation_failed", "canvas_compose runner returned invalid JSON", map[string]any{"output": bounded(string(stdout))})
		}
		if len(propWarnings) > 0 {
			merged := append([]string{}, propWarnings...)
			if runnerWarnings, ok := parsed["warnings"].([]any); ok {
				for _, w := range runnerWarnings {
					if text, ok := w.(string); ok {
						merged = append(merged, text)
					}
				}
			}
			parsed["warnings"] = merged
			propWarnings = merged
		}
		parsed["progress_events"] = reporter.count()
		parsed["operation"] = operation
		parsed["contract"] = string(recipes.ContractCanvasFrame)
		parsed["recipe"] = resolved.id
		parsed["entry"] = resolved.entryRel
		parsed["audio_mode"] = audioMode
		parsed["route_support"] = canvasRouteSupport(resolved.contract)
		if operation == "render" {
			if !fileExists(renderPath) {
				return nil, nil, failure("output_validation_failed", "canvas_compose render finished but wrote no output", map[string]any{"path": outPath})
			}
			if err := finalizeOutput(renderPath, absOut, true); err != nil {
				return nil, nil, err
			}
			parsed["output"] = outPath
		}
		return parsed, propWarnings, nil

	default:
		return nil, nil, failure("invalid_request", "unknown operation: "+operation, nil)
	}
}

// canvasAudioOffsetSec returns the seconds into the audio track a sliced
// render starts at: the slice's first frame over the effective fps (the
// request's, else the recipe's default). Zero when the render starts at
// frame 0 or no fps is known, in which case the runner derives the offset
// from the slice and the recipe's own fps instead.
func canvasAudioOffsetSec(r canvasComposeRequest, resolved *canvasRecipe) float64 {
	if r.FromFrame == nil || *r.FromFrame <= 0 {
		return 0
	}
	fps := r.FPS
	if fps <= 0 && resolved != nil {
		fps = float64(resolved.defaultFPS)
	}
	if fps <= 0 {
		return 0
	}
	return float64(*r.FromFrame) / fps
}

// canvasRunnerFlags returns the runner flags for a request: dimensions,
// timing, seed, props, cues, slice bounds, and — for a render with audio —
// the audio offset a sliced render starts at, so the muxed audio starts
// with the sliced video instead of the track's beginning (C3-9).
func canvasRunnerFlags(r canvasComposeRequest, resolved *canvasRecipe, operation string) []string {
	var args []string
	if r.Width > 0 {
		args = append(args, "--width", strconv.Itoa(r.Width))
	}
	if r.Height > 0 {
		args = append(args, "--height", strconv.Itoa(r.Height))
	}
	if r.FPS > 0 {
		args = append(args, "--fps", strconv.FormatFloat(r.FPS, 'f', -1, 64))
	}
	if r.Duration > 0 {
		args = append(args, "--duration", strconv.FormatFloat(r.Duration, 'f', -1, 64))
	}
	if r.Seed != "" {
		args = append(args, "--seed", r.Seed)
	}
	if r.Props != nil {
		b, _ := json.Marshal(r.Props)
		args = append(args, "--props", string(b))
	}
	if r.Cues != nil {
		b, _ := json.Marshal(r.Cues)
		args = append(args, "--cues", string(b))
	}
	if r.FromFrame != nil {
		args = append(args, "--from-frame", strconv.Itoa(*r.FromFrame))
	}
	if r.ToFrame != nil {
		args = append(args, "--to-frame", strconv.Itoa(*r.ToFrame))
	}
	if operation == "validate" {
		args = append(args, "--validate-only", "--determinism-check")
		return args
	}
	if r.AudioPath != "" {
		args = append(args, "--audio", r.AudioPath)
		if offset := canvasAudioOffsetSec(r, resolved); offset > 0 {
			args = append(args, "--audio-offset", strconv.FormatFloat(offset, 'f', -1, 64))
		}
	}
	if r.DeterminismCheck {
		args = append(args, "--determinism-check")
	}
	return args
}

// ProbeCanvasRenderer runs the trusted runner's WebGL2 software probe
// (facet#119): explicit CPU/SwiftShader mode, 48-frame valley + skinned
// draw/readback, backend/version/paths/free scratch. Hardware or unknown
// backends are unsupported, never silently used.
func ProbeCanvasRenderer(ctx context.Context) (map[string]any, error) {
	browserPath := findBrowserExecutable()
	report := map[string]any{
		"mode": "cpu", "capability": "unsupported",
		"browser_path": browserPath, "scratch_dir": os.TempDir(),
	}
	if _, err := lookPath("node"); err != nil {
		report["error"] = "node is required to probe the software renderer"
		return report, err
	}
	if browserPath == "" {
		report["error"] = "a Chromium browser is required; install Facet's browser component"
		return report, fmt.Errorf("browser missing")
	}
	runnerPath, cleanup, err := materializeCanvasRunner()
	if err != nil {
		report["error"] = bounded(err.Error())
		return report, err
	}
	defer cleanup()
	stdout, stderr, err := runCommandDirOutput(ctx, 60*time.Second, "", "node", runnerPath, "--probe-only", "--browser", browserPath, "--scratch-dir", os.TempDir())
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		}
		report["error"] = bounded(msg)
		return report, err
	}
	var parsed struct {
		Renderer map[string]any `json:"renderer"`
	}
	if err := json.Unmarshal(stdout, &parsed); err != nil || parsed.Renderer == nil {
		report["error"] = "renderer probe returned invalid JSON"
		return report, fmt.Errorf("invalid probe output")
	}
	return parsed.Renderer, nil
}

func materializeCanvasRunner() (string, func(), error) {
	f, err := os.CreateTemp("", "facet-canvas-runner-*.mjs")
	if err != nil {
		return "", func() {}, err
	}
	name := f.Name()
	if _, err := f.Write(facet.CanvasRunner); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", func() {}, err
	}
	return name, func() { _ = os.Remove(name) }, nil
}

// stripCanvasProgressLines removes facet-progress lines from runner
// stderr so an error message carries the failure, not progress spam.
func stripCanvasProgressLines(stderr string) string {
	var kept []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), canvasProgressPrefix) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
