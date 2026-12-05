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

	facet "github.com/kayiik/facet"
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
	RecipeDir        string         `json:"recipe_dir,omitempty"`
	Entry            string         `json:"entry,omitempty"`
	OutputPath       string         `json:"output_path,omitempty"`
	AudioPath        string         `json:"audio_path,omitempty"`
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
	if op == "estimate" {
		return estimateResult([]string{"canvas_" + operation}), nil, nil
	}

	switch operation {
	case "doctor":
		nodePath, nodeErr := lookPath("node")
		ffmpegPath, ffmpegErr := lookPath("ffmpeg")
		browserPath := findBrowserExecutable()
		runnerOK := len(facet.CanvasRunner) > 0
		return map[string]any{
			"operation": "doctor",
			"runtime_check": map[string]any{
				"runtime_available": nodeErr == nil && ffmpegErr == nil && browserPath != "" && runnerOK,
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
			return nil, nil, failure("invalid_request", "recipe_dir is required for canvas_compose "+operation, nil)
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

		runnerPath, cleanup, err := materializeCanvasRunner()
		if err != nil {
			return nil, nil, failure("command_failed", "unable to prepare bundled canvas runner", map[string]any{"error": bounded(err.Error())})
		}
		defer cleanup()

		args := []string{runnerPath, "--recipe-dir", r.RecipeDir, "--browser", browserPath}
		if r.Entry != "" {
			args = append(args, "--entry", r.Entry)
		}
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

		var outPath string
		if operation == "validate" {
			args = append(args, "--validate-only", "--determinism-check")
		} else {
			outPath = r.OutputPath
			if outPath == "" {
				outPath = defaultOutput(ctx, "canvas_render.mp4")
			}
			absOut, err := filepath.Abs(outPath)
			if err != nil {
				return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
			}
			args = append(args, "--output", absOut, "--ffmpeg", ffmpegPath)
			if r.AudioPath != "" {
				args = append(args, "--audio", r.AudioPath)
			}
			if r.DeterminismCheck {
				args = append(args, "--determinism-check")
			}
		}

		stdout, stderr, err := runCommandDirOutputEnv(ctx, tmo, "", nil, "node", args...)
		if err != nil {
			var tf *toolFailure
			msg := strings.TrimSpace(string(stderr))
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
		parsed["operation"] = operation
		if operation == "render" {
			absOut, _ := filepath.Abs(outPath)
			if !fileExists(absOut) {
				return nil, nil, failure("output_validation_failed", "canvas_compose render finished but wrote no output", map[string]any{"path": outPath})
			}
			parsed["output"] = outPath
		}
		return parsed, nil, nil

	default:
		return nil, nil, failure("invalid_request", "unknown operation: "+operation, nil)
	}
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
