package toolbox

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

//go:embed media/analyze.mjs
var referenceModule string

//go:embed media/capture.mjs
var captureModule string

//go:embed media/foley.mjs
var foleyModule string

// Keep the Node helpers in the executable so standalone installs work from any directory.
func runMediaModule(ctx context.Context, module string, args map[string]any, programs ...string) error {
	node, err := lookPath("node")
	if err != nil {
		return failure("dependency_missing", "node is required", nil)
	}
	for _, program := range programs {
		path, err := lookPath(program)
		if err != nil {
			return failure("dependency_missing", program+" is required", nil)
		}
		args[program] = path
	}
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	const main = "\nimport {readFileSync} from 'node:fs';\ntry {await run(JSON.parse(readFileSync(0,'utf8')))} catch (e) { console.error(e.message.split('\\n')[0]); process.exitCode=1 }"
	cmd := newCommand(ctx, node, "--input-type=module", "--eval", module+main)
	cmd.Stdin = bytes.NewReader(data)
	var diagnostic boundedBuffer
	cmd.Stderr = &diagnostic
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return failure("command_timeout", "media operation was cancelled or timed out", nil)
		}
		// Arguments can contain private paths and page URLs. Only return known diagnostics.
		msg := strings.TrimSpace(diagnostic.String())
		if !slices.Contains([]string{"no video frames", "expected a reference clip of at most ten minutes", "page navigation failed", "browser closed", "page action failed", "Chrome command failed"}, msg) {
			msg = "media operation failed"
		}
		return failure("command_failed", msg, nil)
	}
	return nil
}

func publishMediaFiles(paths []string, produce func([]string) error) (any, []string, error) {
	staged := make([]string, 0, len(paths))
	for i, p := range paths {
		for _, other := range paths[:i] {
			if samePath(p, other) {
				return nil, nil, failure("invalid_request", "output paths must be distinct", nil)
			}
		}
		if err := gflowSafeOutput(p); err != nil {
			return nil, nil, err
		}
		if err := outputPath(p, true, false); err != nil {
			return nil, nil, err
		}
		tmp, cleanup, err := temporaryOutput(p)
		if err != nil {
			return nil, nil, err
		}
		defer cleanup()
		staged = append(staged, tmp)
	}
	if err := produce(staged); err != nil {
		return nil, nil, err
	}
	for _, p := range staged {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, nil, failure("command_failed", "media operation produced an empty or missing file", nil)
		}
	}
	if err := publishFileSet(staged, paths, true); err != nil {
		return nil, nil, err
	}
	return map[string]any{"output": paths[0], "files": paths}, nil, nil
}

func referenceAnalyze(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r struct {
		Input     string `json:"input"`
		OutputDir string `json:"output_dir"`
	}
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if err := inputPath(r.Input); err != nil {
		return nil, nil, err
	}
	input, err := filepath.Abs(r.Input)
	if err != nil {
		return nil, nil, err
	}
	if r.OutputDir == "" {
		r.OutputDir = defaultOutput(ctx, "reference-analysis")
	}
	paths := []string{filepath.Join(r.OutputDir, "reference-brief.json"), filepath.Join(r.OutputDir, "contact-sheet.png")}
	for _, out := range paths {
		if samePath(input, out) {
			return nil, nil, failure("invalid_request", "output would replace input", nil)
		}
	}
	if op == "estimate" {
		return estimateResult([]string{"analyze video and audio", "make contact sheet"}), nil, nil
	}
	// Scene cuts come from the shared core scene_detect uses (facet#120),
	// at the threshold this tool has always used, so the brief's
	// scene_cuts keep their meaning and gain scene landmarks. The Node
	// module no longer runs its own scene pass when cuts are supplied.
	det, err := detectScenes(ctx, input, 2*time.Minute, sceneOptions{Mode: "threshold", Threshold: 0.3})
	if err != nil {
		return nil, nil, err
	}
	cuts := []float64{}
	for _, c := range det.Cuts {
		cuts = append(cuts, roundFloat(c.Time, 3))
	}
	return publishMediaFiles(paths, func(stage []string) error {
		return runMediaModule(ctx, referenceModule, map[string]any{
			"input": input, "output": stage[0], "sheet": stage[1],
			"scene_cuts": cuts, "scenes": det.Scenes, "scene_mode": det.Mode,
		}, "ffmpeg", "ffprobe")
	})
}

var foleyKinds = []string{"whoosh", "pin_pop", "chime", "stamp", "click", "paper_rustle"}

func sfxGenerate(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r struct {
		Kind     string   `json:"kind"`
		Duration *float64 `json:"duration_seconds,omitempty"`
		Seed     *uint32  `json:"seed,omitempty"`
		Output   string   `json:"output_path,omitempty"`
	}
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	duration := 0.6
	if r.Duration != nil {
		duration = *r.Duration
	}
	if !slices.Contains(foleyKinds, r.Kind) || duration < 0.02 || duration > 10 {
		return nil, nil, failure("invalid_request", "choose a listed foley kind and a duration between 0.02 and 10 seconds", nil)
	}
	if r.Output == "" {
		r.Output = defaultOutput(ctx, r.Kind+".wav")
	}
	if !strings.EqualFold(filepath.Ext(r.Output), ".wav") {
		return nil, nil, failure("invalid_request", "output_path must end in .wav", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"synthesize foley WAV"}), nil, nil
	}
	seed := uint32(1)
	if r.Seed != nil {
		seed = *r.Seed
	}
	return publishMediaFiles([]string{r.Output}, func(stage []string) error {
		return runMediaModule(ctx, foleyModule, map[string]any{"kind": r.Kind, "duration": duration, "seed": seed, "output": stage[0]})
	})
}

type captureAction struct {
	Type     string `json:"type"`
	Selector string `json:"selector,omitempty"`
	Y        int    `json:"y,omitempty"`
	WaitMS   int    `json:"wait_ms"`
}

func pageCapture(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r struct {
		URL     string          `json:"url"`
		Format  string          `json:"format,omitempty"`
		Width   int             `json:"width,omitempty"`
		Height  int             `json:"height,omitempty"`
		Actions []captureAction `json:"actions,omitempty"`
		Output  string          `json:"output_path,omitempty"`
	}
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	u, err := url.Parse(r.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, nil, failure("invalid_request", "url must be an HTTP or HTTPS page", nil)
	}
	if r.Width == 0 {
		r.Width = 1280
	}
	if r.Height == 0 {
		r.Height = 720
	}
	if r.Format == "" {
		r.Format = "png"
	}
	if !slices.Contains([]string{"png", "webm"}, r.Format) || r.Width < 32 || r.Width > 2560 || r.Height < 32 || r.Height > 2160 || len(r.Actions) > 30 {
		return nil, nil, failure("invalid_request", "invalid capture format, viewport or action count", nil)
	}
	if r.Format == "webm" && (r.Width%2 != 0 || r.Height%2 != 0) {
		return nil, nil, failure("invalid_request", "WebM dimensions must be even", nil)
	}
	var millis int
	for _, a := range r.Actions {
		if a.WaitMS < 0 || a.WaitMS > 5000 || !(a.Type == "scroll" && a.Selector == "" && a.Y != 0 || a.Type == "click" && strings.TrimSpace(a.Selector) != "" && a.Y == 0) {
			return nil, nil, failure("invalid_request", "actions require scroll with y or click with selector and a wait_ms from 0 to 5000", nil)
		}
		millis += a.WaitMS
	}
	if millis > 30000 {
		return nil, nil, failure("invalid_request", "capture actions exceed 30 seconds", nil)
	}
	if r.Output == "" {
		r.Output = defaultOutput(ctx, "capture."+r.Format)
	}
	if !strings.EqualFold(filepath.Ext(r.Output), "."+r.Format) {
		return nil, nil, failure("invalid_request", "output extension must match capture format", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"capture page with local Chrome"}), nil, nil
	}
	browser := BrowserExecutable()
	if browser == "" {
		return nil, nil, failure("dependency_missing", "install Chrome with facet install browser", nil)
	}
	return publishMediaFiles([]string{r.Output}, func(stage []string) error {
		programs := []string{}
		if r.Format == "webm" {
			programs = append(programs, "ffmpeg")
		}
		// The parent owns the temporary profile and recording frames, even when cancellation kills Node.
		workspace, err := os.MkdirTemp("", "facet-page-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(workspace)
		return runMediaModule(ctx, captureModule, map[string]any{"workspace": workspace, "browser": browser, "url": r.URL, "format": r.Format, "width": r.Width, "height": r.Height, "actions": r.Actions, "output": stage[0]}, programs...)
	})
}
