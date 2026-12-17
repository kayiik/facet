package toolbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Long renders used to be silent until they finished or timed out
// (facet#97): canvas_compose and hyperframes_compose buffered the whole
// subprocess output, so neither the CLI (stderr milestones) nor MCP
// (progress notifications) could say how far a render had got, and a
// timeout named only the binary ("node did not finish"), never the stage
// that was running. The helpers here stream a subprocess's output line by
// line while it runs, turn recognised progress lines into Progress
// milestones, heartbeat while a stage is silent, and name the stage (and
// the last progress seen) when a timeout fires.

// reportProgress sends one milestone to the call's progress receiver, if
// any. It is a no-op without one, so tools can report unconditionally.
func reportProgress(ctx context.Context, p Progress) {
	if ctx == nil {
		return
	}
	if report, ok := ctx.Value(progressKey{}).(func(Progress)); ok && report != nil {
		report(p)
	}
}

// progressHeartbeatInterval is how long a streaming stage may stay silent
// before a heartbeat milestone says it is still running. Tests shorten it.
var progressHeartbeatInterval = 15 * time.Second

// lineWriter buffers a subprocess stream and calls onLine for each
// complete line as it arrives, keeping the full output for the result.
// Lines are split on \n and \r so carriage-return progress redraws (the
// usual renderer style) surface as lines too.
type lineWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	rest   []byte
	onLine func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if w.onLine == nil {
		return len(p), nil
	}
	data := append(w.rest, p...)
	for {
		i := bytes.IndexAny(data, "\r\n")
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(data[:i]))
		data = data[i+1:]
		if line != "" {
			w.onLine(line)
		}
	}
	w.rest = append([]byte(nil), data...)
	return len(p), nil
}

// flush reports a trailing partial line, if any.
func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.onLine != nil {
		if line := strings.TrimSpace(string(w.rest)); line != "" {
			w.onLine(line)
		}
	}
	w.rest = nil
}

func (w *lineWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// runCommandStreaming is runCommandDirOutputEnv with live output: onLine
// (may be nil) receives each stdout/stderr line as the program prints it,
// stage names the work for progress heartbeats and timeout errors
// ("hyperframes validate", "canvas_compose render"), and heartbeat, when
// non-nil, is called with the elapsed time whenever the program has been
// silent for progressHeartbeatInterval.
func runCommandStreaming(parent context.Context, timeout time.Duration, dir string, env []string, stage string, onLine func(stream, line string), heartbeat func(elapsed time.Duration), program string, args ...string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	resolved, err := lookPath(program)
	if err != nil {
		return nil, nil, failure("dependency_missing", program+" is not available", nil)
	}
	cmd := newCommand(ctx, resolved, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if env != nil {
		if isFFmpeg(resolved) {
			// An explicit environment replaces the one newCommand
			// prepared, fontconfig fix included (facet#153).
			env = ffmpegEnvironment(env)
		}
		cmd.Env = env
	}
	var lastLineMu sync.Mutex
	lastLine := ""
	note := func(stream string) func(string) {
		if onLine == nil {
			return nil
		}
		return func(line string) {
			lastLineMu.Lock()
			lastLine = line
			lastLineMu.Unlock()
			onLine(stream, line)
		}
	}
	stdout := &lineWriter{onLine: note("stdout")}
	stderr := &lineWriter{onLine: note("stderr")}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	start := time.Now()
	done := make(chan struct{})
	if heartbeat != nil {
		go func() {
			ticker := time.NewTicker(progressHeartbeatInterval)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					heartbeat(time.Since(start).Round(time.Second))
				}
			}
		}()
	}
	err = cmd.Run()
	close(done)
	stdout.flush()
	stderr.flush()
	if ctx.Err() != nil {
		details := map[string]any{"stderr": bounded(stderr.String())}
		message := timeoutMessage(program, timeout)
		if stage != "" {
			details["stage"] = stage
			message = fmt.Sprintf("%s (%s) did not finish within %s; raise timeout_seconds, or run the call "+
				"with facet tools run from a shell if the MCP client's own call limit is the smaller budget",
				stage, program, timeout.Round(time.Second))
			lastLineMu.Lock()
			if lastLine != "" {
				details["last_progress"] = bounded(lastLine)
				message += "; last progress: " + bounded(lastLine)
			}
			lastLineMu.Unlock()
		}
		return []byte(bounded(stdout.String())), nil, failure("command_timeout", message, details)
	}
	if err != nil && !exitedCleanly(cmd, err) {
		details := map[string]any{"stderr": bounded(stderr.String()), "error": bounded(err.Error()), "output": bounded(stdout.String())}
		if stage != "" {
			details["stage"] = stage
		}
		return nil, nil, failure("command_failed", program+" failed", details)
	}
	return []byte(stdout.String()), []byte(stderr.String()), nil
}

// canvasProgress is one progress line from the canvas runner, printed to
// its stderr as `facet-progress {json}` so stdout stays the result JSON.
type canvasProgress struct {
	Stage string `json:"stage"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

const canvasProgressPrefix = "facet-progress "

// parseCanvasProgressLine recognises a runner progress line.
func parseCanvasProgressLine(line string) (canvasProgress, bool) {
	rest, ok := strings.CutPrefix(line, canvasProgressPrefix)
	if !ok {
		return canvasProgress{}, false
	}
	var p canvasProgress
	if err := json.Unmarshal([]byte(rest), &p); err != nil || p.Stage == "" || p.Total < 0 || p.Done < 0 {
		return canvasProgress{}, false
	}
	return p, true
}

// progressReporterForCanvas turns runner progress lines into milestones,
// throttled so a 3,600-frame render reports ~20 frame milestones (plus
// stage changes), not one per frame. The first and last frame of a stage
// always report, so even a short render emits several events.
type canvasProgressReporter struct {
	ctx       context.Context
	operation string
	start     time.Time
	mu        sync.Mutex
	lastStage string
	lastDone  int
	lastAt    time.Time
	reported  int
}

func newCanvasProgressReporter(ctx context.Context, operation string) *canvasProgressReporter {
	return &canvasProgressReporter{ctx: ctx, operation: operation, start: time.Now(), lastDone: -1}
}

// line handles one stderr line from the runner; non-progress lines are
// ignored here (they stay in the captured stderr for error reporting).
func (r *canvasProgressReporter) line(line string) {
	p, ok := parseCanvasProgressLine(line)
	if !ok {
		return
	}
	r.mu.Lock()
	now := time.Now()
	stageChanged := p.Stage != r.lastStage
	step := 1
	if p.Total > 20 {
		step = p.Total / 20
	}
	due := stageChanged || p.Done >= p.Total || p.Done-r.lastDone >= step || now.Sub(r.lastAt) >= 10*time.Second
	if !due {
		r.mu.Unlock()
		return
	}
	r.lastStage, r.lastDone, r.lastAt = p.Stage, p.Done, now
	r.reported++
	r.mu.Unlock()

	message := fmt.Sprintf("canvas_compose %s: %s", r.operation, p.Stage)
	if p.Total > 0 {
		message += fmt.Sprintf(" %d/%d frames", p.Done, p.Total)
		if p.Done > 0 && p.Done < p.Total {
			elapsed := now.Sub(r.start)
			eta := time.Duration(float64(elapsed) * float64(p.Total-p.Done) / float64(p.Done))
			message += fmt.Sprintf(" (%s elapsed, ~%s left)", elapsed.Round(time.Second), eta.Round(time.Second))
		}
	}
	reportProgress(r.ctx, Progress{
		Tool: "canvas_compose", Message: message,
		Stage: p.Stage, Done: p.Done, Total: p.Total,
	})
}

// renderAnsiEscape matches terminal colour/cursor sequences in renderer output.
var renderAnsiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// hyperframesProgressLine recognises a progress line in HyperFrames CLI
// output (a percentage, a frame counter, or a render/encode stage line)
// and returns it cleaned for a milestone. Other output is not forwarded:
// renderer logs can echo composition content, so only the recognised
// progress shapes leave the process, as with Remotion's progress lines.
var (
	hfPercentLine = regexp.MustCompile(`(?i)\b\d{1,3}(\.\d+)?\s*%`)
	hfFrameLine   = regexp.MustCompile(`(?i)\bframe[s]?\s+\d+\s*(/|of)\s*\d+|\b\d+\s*/\s*\d+\s+frames?\b`)
	hfStageLine   = regexp.MustCompile(`(?i)^(rendering|encoding|compositing|capturing|validating|inspecting|checking|linting)\b`)
)

func hyperframesProgressLine(line string) (string, bool) {
	clean := strings.TrimSpace(renderAnsiEscape.ReplaceAllString(line, ""))
	if clean == "" || len(clean) > 200 {
		return "", false
	}
	if hfPercentLine.MatchString(clean) || hfFrameLine.MatchString(clean) || hfStageLine.MatchString(clean) {
		return clean, true
	}
	return "", false
}

// count returns how many milestones were reported.
func (r *canvasProgressReporter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reported
}
