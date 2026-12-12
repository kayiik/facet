package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type hyperframesRequest struct {
	passageOptions
	Operation     string         `json:"operation"`
	WorkspacePath string         `json:"workspace_path,omitempty"`
	OutputPath    string         `json:"output_path,omitempty"`
	BlockName     string         `json:"block_name,omitempty"`
	EditDecisions map[string]any `json:"edit_decisions,omitempty"`
	AssetManifest map[string]any `json:"asset_manifest,omitempty"`
	Playbook      map[string]any `json:"playbook,omitempty"`
	Profile       string         `json:"profile,omitempty"`
	Quality       string         `json:"quality,omitempty"`
	FPS           int            `json:"fps,omitempty"`
	Strict        bool           `json:"strict,omitempty"`
	SkipContrast  bool           `json:"skip_contrast,omitempty"`
	StrictCheck   bool           `json:"strict_check,omitempty"`
	Snapshots     bool           `json:"snapshots,omitempty"`
	// CuesPath is a cues.json document to inject into the workspace; Pace is
	// the multiplier the composition applies to cue times (default 1.0).
	CuesPath string  `json:"cues_path,omitempty"`
	Pace     float64 `json:"pace,omitempty"`
	// Width, Height and DurationSeconds size the scaffolded composition
	// (scaffold_workspace only; defaults 1920x1080, 10 s).
	Width           int     `json:"width,omitempty"`
	Height          int     `json:"height,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	TimeoutSeconds  int     `json:"timeout_seconds,omitempty"`
}

// hyperframesEnv names an explicit HyperFrames CLI entry point
// (node_modules/hyperframes/bin/hyperframes.mjs) to use instead of the one the
// installer pins under the runtime's dependencies.
const hyperframesEnv = "FACET_HYPERFRAMES"

// hyperframesPinned is the pinned HyperFrames CLI this facet runs: its own
// runtime's copy, else the installed runtime's under Facet's home, else
// where its own runtime would keep it (for the missing report).
func hyperframesPinned() string {
	if found := runtimeDependencyLookup("hyperframes", "node_modules", "hyperframes", "bin", "hyperframes.mjs"); found != "" {
		return found
	}
	return runtimeDependency("hyperframes", "node_modules", "hyperframes", "bin", "hyperframes.mjs")
}

// hyperframesGSAP locates the locally installed gsap.min.js bundled alongside
// the HyperFrames runtime dependency (or an explicit FACET_HYPERFRAMES
// install) so scaffolded workspaces render offline without CDN requests.
func hyperframesGSAP() string {
	if configured := strings.TrimSpace(os.Getenv(hyperframesEnv)); configured != "" {
		sibling := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(configured))), "gsap", "dist", "gsap.min.js")
		if fileExists(sibling) {
			return sibling
		}
	}
	if pinned := runtimeDependencyLookup("hyperframes", "node_modules", "gsap", "dist", "gsap.min.js"); pinned != "" {
		return pinned
	}
	return ""
}

// hyperframesEntry resolves the HyperFrames CLI entry point to run with node.
//
// There is deliberately no `npx hyperframes` fallback: npx resolves whatever
// version the registry serves at that moment, so the renderer — and what it
// renders — would change underneath an unchanged request. An explicitly
// configured entry that does not exist is reported rather than silently
// replaced by another install.
func hyperframesEntry() (string, error) {
	if configured := strings.TrimSpace(os.Getenv(hyperframesEnv)); configured != "" {
		if !fileExists(configured) {
			return "", failure("dependency_missing", hyperframesEnv+" does not name an existing HyperFrames entry point", map[string]any{"path": configured})
		}
		return filepath.Abs(configured)
	}
	pinned := hyperframesPinned()
	if pinned != "" && fileExists(pinned) {
		return pinned, nil
	}
	return "", failure("dependency_missing", "HyperFrames is not installed; install Facet's hyperframes component, or set "+hyperframesEnv+" to its bin/hyperframes.mjs", map[string]any{"expected": pinned})
}

// hyperframesDependency reports the pinned CLI for the tool listing.
func hyperframesDependency() map[string]any {
	path, err := hyperframesEntry()
	return map[string]any{
		"name": "hyperframes", "available": err == nil, "path": path, "type": "runtime",
		"resolution": resolutionOf(err == nil, "runtime"),
	}
}

func doHyperFramesCompose(op string, data []byte) (any, []string, error) {
	return doHyperFramesComposeContext(context.Background(), op, data)
}

func doHyperFramesComposeContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r hyperframesRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	operation := r.Operation
	if operation == "" {
		operation = "render"
	}
	if err := r.passageOptions.validate(); err != nil {
		return nil, nil, err
	}
	if r.passageOptions.enabled() && operation != "render" && operation != "render_existing" {
		return nil, nil, failure("invalid_request", "passage options require a render operation", nil)
	}
	if operation != "scaffold_workspace" && (r.Width != 0 || r.Height != 0 || r.DurationSeconds != 0) {
		return nil, nil, failure("invalid_request", "width, height and duration_seconds size a scaffold_workspace composition; a render takes its size from the composition (or shapes)", nil)
	}
	tmo, err := positiveTimeout(r.TimeoutSeconds, 1800)
	if err != nil {
		return nil, nil, err
	}

	if op == "estimate" {
		return estimateResult([]string{"hyperframes_" + operation}), nil, nil
	}

	workspace := r.WorkspacePath
	if workspace == "" {
		workspace = defaultOutput(ctx, "hyperframes_workspace")
	}

	switch operation {
	case "doctor":
		nodePath, nodeErr := lookPath("node")
		entry, entryErr := hyperframesEntry()
		ffmpegPath, ffmpegErr := lookPath("ffmpeg")
		return map[string]any{
			"operation": "doctor",
			"runtime_check": map[string]any{
				"runtime_available":     nodeErr == nil && entryErr == nil && ffmpegErr == nil,
				"node_available":        nodeErr == nil,
				"node_path":             nodePath,
				"hyperframes_available": entryErr == nil,
				"hyperframes_path":      entry,
				"ffmpeg_available":      ffmpegErr == nil,
				"ffmpeg_path":           ffmpegPath,
			},
		}, nil, nil

	case "scaffold_workspace":
		// Writes files only; it needs no runtime.
		return scaffoldHyperFrames(workspace, r)

	case "lint", "validate", "inspect", "check":
		args := []string{operation, "--json"}
		if r.SkipContrast {
			args = append(args, "--no-contrast")
		}
		stdout, stderr, events, err := runHyperFrames(ctx, tmo, workspace, false, operation, args...)
		if err != nil {
			return nil, nil, hyperframesFailure(operation, stdout, err)
		}
		report := hyperframesReport(operation, stdout, stderr)
		report["progress_events"] = events
		return report, nil, nil

	case "add_block":
		if r.BlockName == "" {
			return nil, nil, failure("invalid_request", "block_name is required for add_block", nil)
		}
		stdout, stderr, _, err := runHyperFrames(ctx, tmo, workspace, false, "add_block", "add", r.BlockName, "--json", "--no-clipboard")
		if err != nil {
			return nil, nil, hyperframesFailure("add", stdout, err)
		}
		result := hyperframesReport("add_block", stdout, stderr)
		result["block_name"] = r.BlockName
		return result, nil, nil

	case "render", "render_existing":
		outPath := r.OutputPath
		if outPath == "" {
			outPath = filepath.Join(workspace, "renders", "final.mp4")
		}
		if r.passageOptions.enabled() {
			ctx, cancel := context.WithTimeout(ctx, tmo)
			defer cancel()
			return renderPassageShapes(outPath, r.passageOptions, func(shape, output string) (any, []string, error) {
				return renderPostprocessedPassage(ctx, tmo, output, r.passageOptions, func(temp string) (any, []string, error) {
					renderWorkspace := workspace
					if shape != "" {
						staged, err := os.MkdirTemp("", "facet-hyperframes-shape-*")
						if err != nil {
							return nil, nil, err
						}
						defer os.RemoveAll(staged)
						if err := copyTree(workspace, staged); err != nil {
							return nil, nil, err
						}
						if err := setHyperFramesShape(staged, shape); err != nil {
							return nil, nil, err
						}
						renderWorkspace = staged
					}
					value, warnings, err := renderHyperFramesFile(ctx, tmo, r, operation, renderWorkspace, temp)
					if err == nil {
						value.(map[string]any)["workspace"] = workspace
					}
					return value, warnings, err
				})
			})
		}
		return renderHyperFramesFile(ctx, tmo, r, operation, workspace, outPath)

	default:
		return nil, nil, failure("invalid_request", "unknown operation: "+operation, nil)
	}
}

func renderHyperFramesFile(ctx context.Context, tmo time.Duration, r hyperframesRequest, operation, workspace, outPath string) (any, []string, error) {
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
	}
	fps := r.FPS
	if fps <= 0 {
		fps = 30
	}
	quality := r.Quality
	if quality == "" {
		quality = "standard"
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return nil, nil, failure("command_failed", "output directory could not be created", map[string]any{"error": bounded(err.Error())})
	}
	stdout, _, events, err := runHyperFrames(ctx, tmo, workspace, true, operation, hyperframesRenderArgs(absOut, fps, quality)...)
	if err != nil {
		return nil, nil, hyperframesFailure("render", stdout, err)
	}
	// A renderer that exits cleanly without writing its output must not
	// be reported as a successful render.
	if !fileExists(absOut) {
		return nil, nil, failure("output_validation_failed", "hyperframes render finished but wrote no output", map[string]any{"path": outPath})
	}
	return map[string]any{
		"operation":       operation,
		"output":          outPath,
		"workspace":       workspace,
		"progress_events": events,
	}, nil, nil
}

// hyperframesRenderArgs builds the HyperFrames CLI render invocation. The
// "render" subcommand must be the first argument: runHyperFrames' operation
// parameter is only a progress label and is never passed to the CLI. The
// canvas_compose hyperframes dispatch once omitted it, so the CLI read the
// output path as an unknown command (found running C5, facet#94).
func hyperframesRenderArgs(absOut string, fps int, quality string) []string {
	return []string{"render", "--output", absOut, "--fps", strconv.Itoa(fps), "--quality", quality}
}

// runHyperFrames runs the pinned HyperFrames CLI with node in the workspace.
// Rendering also needs ffmpeg; the checks name what is missing before
// anything starts.
//
// The CLI's output streams while it runs (facet#97): recognised progress
// lines become milestones (throttled to one a second), a silent stage
// heartbeats, and a timeout names the operation stage instead of an
// opaque "node did not finish". Returns the milestone count too, so the
// result records that progress was reported.
func runHyperFrames(ctx context.Context, tmo time.Duration, workspace string, render bool, operation string, args ...string) ([]byte, []byte, int, error) {
	entry, err := hyperframesEntry()
	if err != nil {
		return nil, nil, 0, err
	}
	if _, err := lookPath("node"); err != nil {
		return nil, nil, 0, failure("dependency_missing", "node is required to run HyperFrames", nil)
	}
	if render {
		if _, err := lookPath("ffmpeg"); err != nil {
			return nil, nil, 0, failure("dependency_missing", "ffmpeg is required to render with HyperFrames", nil)
		}
	}
	stage := "hyperframes " + operation
	events := 0
	var mu sync.Mutex
	var lastForward time.Time
	report := func(message string) {
		mu.Lock()
		events++
		mu.Unlock()
		reportProgress(ctx, Progress{Tool: "hyperframes_compose", Stage: operation, Message: message})
	}
	report(stage + ": starting")
	stdout, stderr, err := runCommandStreaming(ctx, tmo, workspace, hyperframesEnvironment(), stage,
		func(stream, line string) {
			clean, ok := hyperframesProgressLine(line)
			if !ok {
				return
			}
			mu.Lock()
			if time.Since(lastForward) < time.Second {
				mu.Unlock()
				return
			}
			lastForward = time.Now()
			mu.Unlock()
			report(stage + ": " + clean)
		},
		func(elapsed time.Duration) {
			report(fmt.Sprintf("%s: still running (%s elapsed)", stage, elapsed))
		},
		"node", append([]string{entry}, args...)...)
	mu.Lock()
	defer mu.Unlock()
	return stdout, stderr, events, err
}

// hyperframesBrowserEnv names the browser HyperFrames renders with.
const hyperframesBrowserEnv = "HYPERFRAMES_BROWSER_PATH"

// hyperframesEnvironment hands HyperFrames the browser a Remotion render
// uses: the headless shell Facet installed, else one already on the computer,
// so both renderers draw with one browser and HyperFrames downloads none of
// its own into the person's cache. A browser the person named for HyperFrames
// stays theirs.
func hyperframesEnvironment() []string {
	if strings.TrimSpace(os.Getenv(hyperframesBrowserEnv)) != "" {
		return nil
	}
	browser := findBrowserExecutable()
	if browser == "" {
		return nil
	}
	return append(os.Environ(), hyperframesBrowserEnv+"="+browser)
}

// hyperframesFailure prefixes a CLI failure with the operation while keeping
// its code: a timeout must stay a (retryable) timeout.
func hyperframesFailure(operation string, stdout []byte, err error) error {
	var tf *toolFailure
	if errors.As(err, &tf) {
		tf.err.Message = "hyperframes " + operation + " failed: " + tf.err.Message
		if len(stdout) > 0 {
			tf.err.Details["output"] = bounded(string(stdout))
		}
		return tf
	}
	return failure("command_failed", "hyperframes "+operation+" failed: "+err.Error(), map[string]any{"output": bounded(string(stdout))})
}

// hyperframesReport wraps the CLI's own JSON report. A report is the CLI's
// data, not Facet's, so it is carried under one field rather than merged
// into the result, where its keys could collide with the result contract.
func hyperframesReport(operation string, stdout, stderr []byte) map[string]any {
	result := map[string]any{"operation": operation}
	var report any
	if json.Unmarshal(stdout, &report) == nil {
		result["report"] = report
		return result
	}
	result["raw"] = bounded(strings.TrimSpace(string(stdout) + "\n" + string(stderr)))
	return result
}

func scaffoldHyperFrames(workspace string, r hyperframesRequest) (any, []string, error) {
	for _, dir := range []string{workspace, filepath.Join(workspace, "assets"), filepath.Join(workspace, "compositions")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, nil, failure("command_failed", "unable to create workspace directory", map[string]any{"path": dir, "error": bounded(err.Error())})
		}
	}
	// Cues and pace: the workspace carries the cues.json document itself, a
	// local props.json with the same cues as a map plus the pace scalar, and
	// the root composition names both in data attributes so the composition
	// can read them without guessing at paths.
	var cues map[string]audioCue
	pace := 1.0
	if strings.TrimSpace(r.CuesPath) != "" {
		var err error
		cues, err = loadCuesFile(r.CuesPath)
		if err != nil {
			return nil, nil, err
		}
	}
	if r.Pace != 0 {
		if err := checkPace(r.Pace); err != nil {
			return nil, nil, err
		}
		pace = r.Pace
	}
	width, height, duration := r.Width, r.Height, r.DurationSeconds
	if width == 0 {
		width = 1920
	}
	if height == 0 {
		height = 1080
	}
	if duration == 0 {
		duration = 10
	}
	if width < 16 || height < 16 || duration <= 0 {
		return nil, nil, failure("invalid_request", "width and height must be at least 16 and duration_seconds positive", map[string]any{"width": r.Width, "height": r.Height, "duration_seconds": r.DurationSeconds})
	}
	rootAttrs := `data-composition-id="root" data-start="0" data-duration="` + strconv.FormatFloat(duration, 'g', -1, 64) +
		`" data-width="` + strconv.Itoa(width) + `" data-height="` + strconv.Itoa(height) + `"`
	if cues != nil {
		rootAttrs += ` data-facet-cues="cues.json"`
	}
	if r.Pace != 0 {
		rootAttrs += ` data-facet-pace="` + strconv.FormatFloat(pace, 'g', -1, 64) + `"`
	}
	config := map[string]any{
		"registry": "https://raw.githubusercontent.com/heygen-com/hyperframes/main/registry",
		"paths": map[string]string{
			"blocks":     "compositions",
			"components": "compositions/components",
			"assets":     "assets",
		},
	}
	configData, _ := json.MarshalIndent(config, "", "  ")
	// The composition loads the locally installed GSAP bundle from
	// assets/vendor/gsap.min.js so rendering works 100% offline with zero CDN
	// requests.
	htmlSkeleton := `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>HyperFrames Composition</title>
  <script src="./assets/vendor/gsap.min.js"></script>
</head>
<body>
  <div ` + rootAttrs + `>
  </div>
</body>
</html>`
	files := []string{filepath.Join(workspace, "hyperframes.json"), filepath.Join(workspace, "index.html")}
	for i, content := range [][]byte{configData, []byte(htmlSkeleton)} {
		if err := os.WriteFile(files[i], content, 0o644); err != nil {
			return nil, nil, failure("command_failed", "unable to write workspace file", map[string]any{"path": files[i], "error": bounded(err.Error())})
		}
	}
	if cues != nil {
		cuesList := make([]audioCue, 0, len(cues))
		for _, c := range cues {
			cuesList = append(cuesList, c)
		}
		// Keep the file deterministic: sort by id, not map order.
		sortCues(cuesList)
		cuesPath := filepath.Join(workspace, "cues.json")
		if err := writeCuesFile(cuesPath, cuesList); err != nil {
			return nil, nil, failure("command_failed", "unable to write workspace cues file", map[string]any{"path": cuesPath, "error": bounded(err.Error())})
		}
		files = append(files, cuesPath)
	}
	if cues != nil || r.Pace != 0 {
		props := map[string]any{"pace": pace}
		if cues != nil {
			props["cues"] = cuesPropsMap(cues)
		}
		propsData, _ := json.MarshalIndent(props, "", "  ")
		propsPath := filepath.Join(workspace, "props.json")
		if err := os.WriteFile(propsPath, append(propsData, '\n'), 0o644); err != nil {
			return nil, nil, failure("command_failed", "unable to write workspace props file", map[string]any{"path": propsPath, "error": bounded(err.Error())})
		}
		files = append(files, propsPath)
	}
	var warnings []string
	gsapVendored := false
	if gsapSrc := hyperframesGSAP(); gsapSrc != "" {
		vendorDir := filepath.Join(workspace, "assets", "vendor")
		if err := os.MkdirAll(vendorDir, 0o755); err != nil {
			return nil, nil, failure("command_failed", "unable to create workspace vendor directory", map[string]any{"path": vendorDir, "error": bounded(err.Error())})
		}
		gsapData, err := os.ReadFile(gsapSrc)
		if err != nil {
			return nil, nil, failure("command_failed", "unable to read locally installed gsap.min.js", map[string]any{"path": gsapSrc, "error": bounded(err.Error())})
		}
		gsapDst := filepath.Join(vendorDir, "gsap.min.js")
		if err := os.WriteFile(gsapDst, gsapData, 0o644); err != nil {
			return nil, nil, failure("command_failed", "unable to write workspace gsap.min.js", map[string]any{"path": gsapDst, "error": bounded(err.Error())})
		}
		files = append(files, gsapDst)
		gsapVendored = true
		// The vendored file is GSAP under its own license, copied from the
		// local install; say so beside it rather than letting it travel
		// as if it were the project's or Facet's code.
		noticeDst := filepath.Join(vendorDir, "GSAP-NOTICE.txt")
		notice := "gsap.min.js in this folder is the GSAP animation library, copied by Facet\n" +
			"from the locally installed HyperFrames component so this composition\n" +
			"renders offline. GSAP is governed by the GSAP Standard \"no charge\"\n" +
			"license (https://gsap.com/standard-license), not by this project's\n" +
			"license and not by Facet's AGPL-3.0 license. Keep this notice with\n" +
			"the file when the workspace is shared.\n"
		if err := os.WriteFile(noticeDst, []byte(notice), 0o644); err != nil {
			return nil, nil, failure("command_failed", "unable to write GSAP notice", map[string]any{"path": noticeDst, "error": bounded(err.Error())})
		}
		files = append(files, noticeDst)
	} else {
		warnings = append(warnings, "locally installed gsap.min.js not found, so assets/vendor/gsap.min.js was not written and the composition cannot render offline yet; run 'facet install hyperframes', then scaffold again (or copy gsap.min.js from a local HyperFrames install into assets/vendor/)")
	}
	cutCount := 0
	if cuts, ok := r.EditDecisions["cuts"].([]any); ok {
		cutCount = len(cuts)
	}
	return map[string]any{
		"operation":        "scaffold_workspace",
		"workspace":        workspace,
		"cut_count":        cutCount,
		"files":            files,
		"width":            width,
		"height":           height,
		"duration_seconds": duration,
		"gsap_vendored":    gsapVendored,
	}, warnings, nil
}

var (
	hyperframesRootTag = regexp.MustCompile(`(?is)<[a-z][^<>]*?\sdata-composition-id\s*=[^<>]+>`)
	hyperframesWidth   = regexp.MustCompile(`(?i)\sdata-width\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	hyperframesHeight  = regexp.MustCompile(`(?i)\sdata-height\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	hyperframesAspect  = regexp.MustCompile(`(?i)\sdata-facet-aspect\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
)

// Resize the staged composition itself before Chrome captures any frames.
// CSS and scripts can lay out against the new viewport and data-facet-aspect.
func setHyperFramesShape(workspace, shape string) error {
	path := filepath.Join(workspace, "index.html")
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	html := string(body)
	root := hyperframesRootTag.FindStringIndex(html)
	if root == nil {
		return failure("invalid_request", "index.html needs a root data-composition-id to render shapes", nil)
	}
	tag := html[root[0] : root[1]-1]
	tag = hyperframesWidth.ReplaceAllString(tag, "")
	tag = hyperframesHeight.ReplaceAllString(tag, "")
	tag = hyperframesAspect.ReplaceAllString(tag, "")
	dims := passageShapes[shape]
	tag += ` data-width="` + strconv.Itoa(dims[0]) + `" data-height="` + strconv.Itoa(dims[1]) + `" data-facet-aspect="` + shape + `"`
	return os.WriteFile(path, []byte(html[:root[0]]+tag+html[root[1]-1:]), 0o644)
}
