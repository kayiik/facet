package toolbox

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// HyperFrames runs only from a pinned install. An `npx` on PATH must never be
// used as a fallback: npx resolves whatever the registry serves that day.
func TestHyperFramesNeverFallsBackToNpx(t *testing.T) {
	fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	onPath := t.TempDir()
	for _, name := range []string{"npx", "node", "ffmpeg"} {
		writeExecutable(t, filepath.Join(onPath, name+exeSuffix()))
	}
	t.Setenv("PATH", onPath)
	workspace := t.TempDir()
	for _, operation := range []string{"lint", "render", "add_block"} {
		request, _ := json.Marshal(map[string]any{"operation": operation, "workspace_path": workspace, "block_name": "x", "output_path": filepath.Join(workspace, "out.mp4")})
		_, _, err := doHyperFramesCompose("run", request)
		var tf *toolFailure
		if !asToolFailure(err, &tf) || tf.err.Code != "dependency_missing" || !strings.Contains(tf.err.Message, "HyperFrames is not installed") {
			t.Fatalf("%s without a pinned install: %v", operation, err)
		}
	}
	if _, err := os.Stat(filepath.Join(workspace, "out.mp4")); !os.IsNotExist(err) {
		t.Fatal("a render without a runtime produced output")
	}
}

func TestHyperFramesResolvesThePinnedEntry(t *testing.T) {
	root := fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	pinned := filepath.Join(root, "dependencies", "hyperframes", "node_modules", "hyperframes", "bin", "hyperframes.mjs")
	if _, err := hyperframesEntry(); err == nil {
		t.Fatal("an entry resolved before one was installed")
	}
	if err := os.MkdirAll(filepath.Dir(pinned), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pinned, []byte("// pinned"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := hyperframesEntry()
	if err != nil || !sameFile(got, pinned) {
		t.Fatalf("hyperframesEntry() = %q, %v; want %q", got, err, pinned)
	}

	// An explicit FACET_HYPERFRAMES wins, and a missing one is an error rather
	// than a silent switch to another install.
	explicit := filepath.Join(t.TempDir(), "hyperframes.mjs")
	if err := os.WriteFile(explicit, []byte("// explicit"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(hyperframesEnv, explicit)
	if got, err := hyperframesEntry(); err != nil || !sameFile(got, explicit) {
		t.Fatalf("FACET_HYPERFRAMES ignored: %q, %v", got, err)
	}
	t.Setenv(hyperframesEnv, filepath.Join(t.TempDir(), "missing.mjs"))
	if _, err := hyperframesEntry(); err == nil {
		t.Fatal("a missing FACET_HYPERFRAMES fell back to another install")
	}
}

// The listing declares what a run needs: node, the pinned CLI, ffmpeg and
// the browser it draws frames with — and no longer npx.
func TestHyperFramesDeclaresItsRuntime(t *testing.T) {
	fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	deps, _ := summary("hyperframes_compose")["dependencies"].([]any)
	var names []string
	for _, d := range deps {
		m := d.(map[string]any)
		names = append(names, m["name"].(string))
		if m["name"] == "hyperframes" && (m["available"] != false || m["type"] != "runtime" || m["resolution"] != ResolutionUnsatisfied) {
			t.Fatalf("an absent pinned CLI is reported as %#v", m)
		}
	}
	if strings.Join(names, ",") != "node,hyperframes,ffmpeg,browser" {
		t.Fatalf("hyperframes_compose declares %v", names)
	}
	if summary("hyperframes_compose")["configured"] != false {
		t.Fatal("hyperframes_compose reports configured without its pinned CLI")
	}
}

// Scaffolding writes files and needs no runtime at all.
func TestHyperFramesScaffoldNeedsNoRuntime(t *testing.T) {
	fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	t.Setenv("PATH", t.TempDir())
	workspace := filepath.Join(t.TempDir(), "hf")
	request, _ := json.Marshal(map[string]any{"operation": "scaffold_workspace", "workspace_path": workspace})
	result, _, err := doHyperFramesCompose("run", request)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := result.(map[string]any)["files"].([]string)
	if len(files) != 2 {
		t.Fatalf("scaffold reported files %v", files)
	}
	for _, file := range files {
		if !fileExists(file) {
			t.Fatalf("reported file %s was not written", file)
		}
	}
	doctor, _, err := doHyperFramesCompose("run", []byte(`{"operation":"doctor"}`))
	if err != nil {
		t.Fatal(err)
	}
	check := doctor.(map[string]any)["runtime_check"].(map[string]any)
	if check["runtime_available"] != false || check["hyperframes_available"] != false {
		t.Fatalf("doctor reports a runtime that is not installed: %#v", check)
	}
}

// video_compose declares no network; HyperFrames needs it. The runtime is
// offered only through hyperframes_compose, where the effect is declared.
func TestVideoComposeRefusesTheHyperFramesRuntime(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "renders", "out.mp4")
	request, _ := json.Marshal(map[string]any{"operation": "compose", "output_path": output,
		"edit_decisions": map[string]any{"render_runtime": "hyperframes", "cuts": []any{map[string]any{"source": "a.mp4", "in_seconds": 0, "out_seconds": 1}}}})
	for _, op := range []string{"estimate", "run"} {
		_, _, err := doVideoCompose(op, request)
		var tf *toolFailure
		if !asToolFailure(err, &tf) || tf.err.Code != "invalid_request" || !strings.Contains(tf.err.Message, "hyperframes_compose") {
			t.Fatalf("%s accepted render_runtime hyperframes: %v", op, err)
		}
	}
	if _, err := os.Stat(filepath.Dir(output)); !os.IsNotExist(err) {
		t.Fatal("a refused compose created its output directory")
	}
	if EffectsFor("video_compose").Network {
		t.Fatal("video_compose must stay a local, network-free tool")
	}
}

// Scaffolding references the local ./assets/vendor/gsap.min.js bundle with zero
// https:// CDN links and copies the locally installed gsap.min.js when present.
func TestHyperFramesScaffoldUsesLocalGSAP(t *testing.T) {
	root := fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	gsapPinned := filepath.Join(root, "dependencies", "hyperframes", "node_modules", "gsap", "dist", "gsap.min.js")
	if err := os.MkdirAll(filepath.Dir(gsapPinned), 0o755); err != nil {
		t.Fatal(err)
	}
	const fakeGSAP = "/* pinned gsap */"
	if err := os.WriteFile(gsapPinned, []byte(fakeGSAP), 0o644); err != nil {
		t.Fatal(err)
	}

	workspace := filepath.Join(t.TempDir(), "hf")
	request, _ := json.Marshal(map[string]any{"operation": "scaffold_workspace", "workspace_path": workspace})
	result, _, err := doHyperFramesCompose("run", request)
	if err != nil {
		t.Fatal(err)
	}

	files, _ := result.(map[string]any)["files"].([]string)
	wantGSAP := filepath.Join(workspace, "assets", "vendor", "gsap.min.js")
	if len(files) != 4 || !sameFile(files[2], wantGSAP) {
		t.Fatalf("scaffold reported files %v, want %s and its notice included", files, wantGSAP)
	}
	if result.(map[string]any)["gsap_vendored"] != true {
		t.Fatalf("scaffold did not report gsap_vendored: %#v", result)
	}
	notice, err := os.ReadFile(filepath.Join(workspace, "assets", "vendor", "GSAP-NOTICE.txt"))
	if err != nil || !strings.Contains(string(notice), "GSAP Standard") {
		t.Fatalf("GSAP notice = %q (%v), want the license named beside the vendored file", notice, err)
	}
	copied, err := os.ReadFile(wantGSAP)
	if err != nil || string(copied) != fakeGSAP {
		t.Fatalf("copied gsap.min.js = %q (%v), want %q", string(copied), err, fakeGSAP)
	}

	htmlBytes, err := os.ReadFile(filepath.Join(workspace, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	if !strings.Contains(html, `<script src="./assets/vendor/gsap.min.js"></script>`) {
		t.Fatalf("index.html missing local relative GSAP script tag:\n%s", html)
	}
	if strings.Contains(html, "https://") || strings.Contains(html, "http://") || strings.Contains(html, "cdn") {
		t.Fatalf("index.html contains a CDN reference:\n%s", html)
	}
}

// Scaffold honours the size and duration it is given instead of always
// writing a 1920x1080/10s skeleton to hand-edit.
func TestHyperFramesScaffoldHonoursSizeAndDuration(t *testing.T) {
	fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")
	workspace := filepath.Join(t.TempDir(), "hf-sized")
	request, _ := json.Marshal(map[string]any{
		"operation": "scaffold_workspace", "workspace_path": workspace,
		"width": 1280, "height": 720, "duration_seconds": 24.5,
	})
	result, _, err := doHyperFramesCompose("run", request)
	if err != nil {
		t.Fatal(err)
	}
	got := result.(map[string]any)
	if got["width"] != 1280 || got["height"] != 720 || got["duration_seconds"] != 24.5 {
		t.Fatalf("scaffold reported size %#v, want 1280x720/24.5", got)
	}
	html, err := os.ReadFile(filepath.Join(workspace, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-width="1280"`, `data-height="720"`, `data-duration="24.5"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("index.html missing %s:\n%s", want, html)
		}
	}
	// The same fields on a render are refused, not silently ignored.
	_, _, err = doHyperFramesCompose("run", []byte(`{"operation":"render","workspace_path":"`+filepath.ToSlash(workspace)+`","width":1280}`))
	var tf *toolFailure
	if !asToolFailure(err, &tf) || tf.err.Code != "invalid_request" {
		t.Fatalf("render with width reported as %v, want invalid_request", err)
	}
}

func TestHyperFramesScaffoldWarnsWhenLocalGSAPMissing(t *testing.T) {
	_ = fakeRuntime(t)
	t.Setenv(hyperframesEnv, "")

	workspace := filepath.Join(t.TempDir(), "hf-no-gsap")
	request, _ := json.Marshal(map[string]any{"operation": "scaffold_workspace", "workspace_path": workspace})
	_, warnings, err := doHyperFramesCompose("run", request)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "facet install hyperframes") {
		t.Fatalf("warnings = %v, want warning instructing to run facet install hyperframes", warnings)
	}
}

// The GSAP a scaffold vendors is the pinned release, proven by loading the
// vendored file itself — not by trusting a package.json beside it — and
// the scaffolded page references no CDN. GSAP is not committed to this
// repository, so this runs only against an explicitly named install
// (FACET_HYPERFRAMES=<...>/node_modules/hyperframes/bin/hyperframes.mjs,
// as `facet install hyperframes` lays out); the pin itself is asserted
// deterministically in internal/components.
func TestVendoredGSAPLoadsAsPinnedVersion(t *testing.T) {
	// gsapVersion in internal/components/install.go; toolbox cannot import
	// components (it is the other way round), so the pin is restated here.
	const wantGSAPVersion = "3.15.1"
	if os.Getenv(hyperframesEnv) == "" {
		t.Skipf("set %s to an installed HyperFrames entry point to prove the loaded GSAP version", hyperframesEnv)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	installed := hyperframesGSAP()
	if installed == "" {
		t.Fatalf("%s is set but no gsap.min.js sits beside that install", hyperframesEnv)
	}
	fakeRuntime(t)

	workspace := filepath.Join(t.TempDir(), "hf-gsap-version")
	request, _ := json.Marshal(map[string]any{"operation": "scaffold_workspace", "workspace_path": workspace})
	if _, _, err := doHyperFramesCompose("run", request); err != nil {
		t.Fatal(err)
	}
	vendored := filepath.Join(workspace, "assets", "vendor", "gsap.min.js")
	installedBytes, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	vendoredBytes, err := os.ReadFile(vendored)
	if err != nil {
		t.Fatal(err)
	}
	if string(vendoredBytes) != string(installedBytes) {
		t.Fatal("the vendored gsap.min.js is not the installed bundle")
	}
	html, err := os.ReadFile(filepath.Join(workspace, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), "https://") || strings.Contains(string(html), "http://") || strings.Contains(string(html), "cdn") {
		t.Fatalf("index.html contains a CDN reference:\n%s", html)
	}
	// Load the vendored bundle (its UMD build) and read gsap.version off
	// the loaded object.
	script := `const g=require(process.argv[1]);const gsap=g.gsap||g;process.stdout.write(gsap.version||"");`
	out, err := exec.Command(node, "-e", script, vendored).CombinedOutput()
	if err != nil {
		t.Fatalf("loading the vendored gsap.min.js: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != wantGSAPVersion {
		t.Fatalf("loaded GSAP version = %q, want %q", got, wantGSAPVersion)
	}
}

// The render subcommand must lead the CLI args; without it the CLI reads the
// output path as an unknown command. Regression test for the canvas_compose
// hyperframes dispatch found broken during C5 (facet#94) — deterministic, so
// it runs even where no HyperFrames install exists to render with.
func TestHyperframesRenderArgsLeadWithRender(t *testing.T) {
	args := hyperframesRenderArgs("/tmp/out.mp4", 30, "standard")
	want := []string{"render", "--output", "/tmp/out.mp4", "--fps", "30", "--quality", "standard"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args = %v, want %v", args, want)
		}
	}
}
