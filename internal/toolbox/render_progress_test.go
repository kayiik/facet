package toolbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// A streaming run must surface lines while the program still runs, not
// only in the buffered result after it exits (facet#97: zero progress).
func TestRunCommandStreamingReportsLinesLive(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	var mu sync.Mutex
	var lines []string
	var firstAt time.Time
	start := time.Now()
	stdout, _, err := runCommandStreaming(context.Background(), 30*time.Second, "", nil,
		"test stage",
		func(stream, line string) {
			mu.Lock()
			defer mu.Unlock()
			if len(lines) == 0 {
				firstAt = time.Now()
			}
			lines = append(lines, stream+":"+line)
		}, nil,
		"node", "-e", `console.log("frame 1/3"); console.error("frame 2/3\rframe 3/3"); setTimeout(()=>console.log("done"), 1500)`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stdout), "done") {
		t.Fatalf("stdout lost buffered output: %q", stdout)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(lines, "|")
	for _, want := range []string{"stdout:frame 1/3", "stderr:frame 2/3", "stderr:frame 3/3", "stdout:done"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("lines %q missing %q", joined, want)
		}
	}
	if elapsed := time.Since(start); firstAt.Sub(start) > elapsed-500*time.Millisecond {
		t.Fatalf("first line arrived after %s of %s total; progress must stream, not buffer to exit", firstAt.Sub(start), elapsed)
	}
}

// A timeout must name the stage that was running and the last progress
// seen, not just the binary (facet#97: opaque `context canceled`).
func TestRunCommandStreamingTimeoutNamesStage(t *testing.T) {
	if _, err := lookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	_, _, err := runCommandStreaming(context.Background(), 800*time.Millisecond, "", nil,
		"hyperframes validate",
		func(stream, line string) {}, nil,
		"sh", "-c", `echo 'facet-progress {"stage":"validate","done":3,"total":10}' >&2; sleep 30`)
	if err == nil {
		t.Fatal("expected timeout")
	}
	if !strings.Contains(err.Error(), "hyperframes validate") {
		t.Fatalf("timeout does not name stage: %v", err)
	}
	if !strings.Contains(err.Error(), "last progress") || !strings.Contains(err.Error(), `"done":3`) {
		t.Fatalf("timeout does not carry last progress: %v", err)
	}
}

// A silent stage heartbeats so a long validate/render is visibly alive.
func TestRunCommandStreamingHeartbeat(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	old := progressHeartbeatInterval
	progressHeartbeatInterval = 50 * time.Millisecond
	defer func() { progressHeartbeatInterval = old }()
	var mu sync.Mutex
	beats := 0
	_, _, err := runCommandStreaming(context.Background(), 30*time.Second, "", nil,
		"hyperframes render", nil,
		func(elapsed time.Duration) { mu.Lock(); beats++; mu.Unlock() },
		"node", "-e", `setTimeout(()=>{}, 320)`)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if beats < 2 {
		t.Fatalf("heartbeats = %d, want >= 2 during a silent stage", beats)
	}
}

func TestParseCanvasProgressLine(t *testing.T) {
	p, ok := parseCanvasProgressLine(`facet-progress {"stage":"render","done":40,"total":120}`)
	if !ok || p.Stage != "render" || p.Done != 40 || p.Total != 120 {
		t.Fatalf("parse = %+v, %v", p, ok)
	}
	for _, bad := range []string{"", "hello", "facet-progress not-json", `facet-progress {"done":1}`} {
		if _, ok := parseCanvasProgressLine(bad); ok {
			t.Fatalf("accepted bad line %q", bad)
		}
	}
}

// The canvas reporter throttles per-frame lines to ~20 milestones but a
// short render still emits several, including first and last frame.
func TestCanvasProgressReporterThrottlesButReports(t *testing.T) {
	var got []Progress
	ctx := WithProgress(context.Background(), func(p Progress) { got = append(got, p) })
	r := newCanvasProgressReporter(ctx, "render")
	for done := 1; done <= 3600; done++ {
		r.line(`facet-progress {"stage":"render","done":` + strconv.Itoa(done) + `,"total":3600}`)
	}
	if len(got) < 10 || len(got) > 30 {
		t.Fatalf("3600-frame render reported %d milestones, want ~20", len(got))
	}
	if got[len(got)-1].Done != 3600 {
		t.Fatalf("last milestone done=%d, want 3600", got[len(got)-1].Done)
	}
	if !strings.Contains(got[0].Message, "frames") {
		t.Fatalf("milestone message lacks frame count: %q", got[0].Message)
	}

	got = nil
	r = newCanvasProgressReporter(ctx, "render")
	for done := 1; done <= 5; done++ {
		r.line(`facet-progress {"stage":"render","done":` + strconv.Itoa(done) + `,"total":5}`)
	}
	if len(got) < 3 {
		t.Fatalf("5-frame render reported %d milestones, want >= 3", len(got))
	}
}

func TestHyperframesProgressLineRecognition(t *testing.T) {
	for _, line := range []string{
		"Rendering frames... 42%",
		"\x1b[32mframe 120/360\x1b[0m",
		"Encoding video",
		"Capturing 30 / 90 frames",
	} {
		clean, ok := hyperframesProgressLine(line)
		if !ok || strings.Contains(clean, "\x1b") {
			t.Fatalf("line %q -> %q, %v; want recognised and cleaned", line, clean, ok)
		}
	}
	for _, line := range []string{
		"", "some composition text with a secret", "Error: boom",
		strings.Repeat("x", 300) + " 50%",
	} {
		if _, ok := hyperframesProgressLine(line); ok {
			t.Fatalf("forwarded non-progress line %q", line)
		}
	}
}

// A real canvas render reports frame progress milestones while it runs
// and records the count in its result (facet#97: zero progress).
func TestCanvasComposeRenderEmitsProgress(t *testing.T) {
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
	recipe := "export const meta = { id: \"progress-fixture\", width: 320, height: 180, fps: 10, duration: 1, seed: \"p\" };\n" +
		"export function renderFrame(ctx, { t, width, height }) {\n" +
		"  ctx.fillStyle = \"#123456\"; ctx.fillRect(0, 0, width, height);\n" +
		"  ctx.fillStyle = \"#ffffff\"; ctx.fillRect(Math.floor(t * 100), 40, 30, 30);\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "recipe.mjs"), []byte(recipe), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []Progress
	ctx := WithProgress(context.Background(), func(p Progress) {
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
	})
	req, _ := json.Marshal(map[string]any{"operation": "render", "recipe_dir": dir,
		"output_path": filepath.Join(dir, "out.mp4")})
	result, _, err := doCanvasComposeContext(ctx, "run", req)
	if err != nil {
		if strings.Contains(err.Error(), "ERR_BLOCKED_BY_ADMINISTRATOR") {
			t.Skipf("sandbox Chromium policy blocks loopback navigation: %v", err)
		}
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	frameEvents := 0
	for _, p := range got {
		if p.Total > 0 {
			frameEvents++
		}
	}
	if frameEvents < 3 {
		t.Fatalf("render emitted %d frame progress events (%+v), want >= 3", frameEvents, got)
	}
	if n, _ := result.(map[string]any)["progress_events"].(int); n < 3 {
		t.Fatalf("result progress_events = %v, want >= 3", result.(map[string]any)["progress_events"])
	}
}

// HyperFrames validate/inspect/render stream progress milestones, record
// progress_events, and a timeout names the operation stage (facet#97:
// 19.7min silent, opaque `context canceled` on validate timeout).
func TestHyperFramesProgressAndStageTimeout(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "hyperframes.mjs")
	script := `const op = process.argv[2];
if (op === "validate") {
  console.error("Rendering frames... 10%");
  setTimeout(() => console.error("Rendering frames... 60%"), 1100);
  setTimeout(() => console.log(JSON.stringify({ ok: true })), 2200);
} else if (op === "inspect") {
  console.error("Inspecting composition");
  setTimeout(() => {}, 30000);
}
`
	if err := os.WriteFile(cli, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(hyperframesEnv, cli)

	var mu sync.Mutex
	var got []Progress
	ctx := WithProgress(context.Background(), func(p Progress) {
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
	})
	validateReq, _ := json.Marshal(map[string]any{"operation": "validate", "workspace_path": dir})
	result, _, err := doHyperFramesComposeContext(ctx, "run", validateReq)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	joined := ""
	for _, p := range got {
		joined += p.Message + "|"
	}
	mu.Unlock()
	for _, want := range []string{"hyperframes validate: starting", "10%", "60%"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("progress %q missing %q", joined, want)
		}
	}
	if n, _ := result.(map[string]any)["progress_events"].(int); n < 3 {
		t.Fatalf("result progress_events = %v, want >= 3", result.(map[string]any)["progress_events"])
	}

	inspectReq, _ := json.Marshal(map[string]any{"operation": "inspect", "workspace_path": dir, "timeout_seconds": 2})
	_, _, err = doHyperFramesComposeContext(ctx, "run", inspectReq)
	if err == nil || !strings.Contains(err.Error(), "hyperframes inspect") {
		t.Fatalf("inspect timeout must name its stage, got: %v", err)
	}
	if strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("inspect timeout is still opaque: %v", err)
	}
}
