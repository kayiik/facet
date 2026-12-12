package toolbox

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeRuntime lays out <runtime>/bin/facet[.exe] in a temporary directory and
// makes the toolbox believe it is that executable, so runtime-relative
// discovery is tested without touching a real install.
func fakeRuntime(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	exe := filepath.Join(root, "bin", "facet"+exeSuffix())
	writeExecutable(t, exe)
	previous := executablePath
	executablePath = func() (string, error) { return exe, nil }
	t.Cleanup(func() { executablePath = previous })
	// Isolate Facet's home too: resolution falls back to the installed
	// runtime under it, and a test must not find the real ~/.facet.
	t.Setenv("FACET_HOME", filepath.Join(root, "facet-home"))
	return root
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a real program"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// sameFile compares files rather than spellings, which differ across
// symlinked temporary directories.
func sameFile(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func privateNodePath(root string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(root, "dependencies", "node", "node.exe")
	}
	return filepath.Join(root, "dependencies", "node", "bin", "node")
}

func privatePiperPath(root string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(root, "dependencies", "piper", "Scripts", "piper.exe")
	}
	return filepath.Join(root, "dependencies", "piper", "bin", "piper")
}

// The runtime's private copies win over PATH, so an installed Facet runs the
// FFmpeg, Node and Piper it installed rather than whatever the shell happens
// to have.
func TestLookPathPrefersRuntimeDependencies(t *testing.T) {
	root := fakeRuntime(t)
	onPath := t.TempDir()
	private := map[string]string{
		"node": privateNodePath(root), "piper": privatePiperPath(root),
		"ffmpeg":  filepath.Join(root, "dependencies", "ffmpeg", "bin", "ffmpeg"+exeSuffix()),
		"ffprobe": filepath.Join(root, "dependencies", "ffmpeg", "bin", "ffprobe"+exeSuffix()),
	}
	for name := range private {
		writeExecutable(t, filepath.Join(onPath, name+exeSuffix()))
	}
	t.Setenv("PATH", onPath)

	for name, private := range private {
		got, err := lookPath(name)
		if err != nil || !sameFile(got, filepath.Join(onPath, name+exeSuffix())) {
			t.Fatalf("without a private %s, lookPath = %q, %v; want the PATH copy", name, got, err)
		}
		writeExecutable(t, private)
		if got, err := lookPath(name); err != nil || !sameFile(got, private) {
			t.Errorf("lookPath(%q) = %q, %v; want the runtime's private copy %q", name, got, err, private)
		}
	}
}

// Only what the installer places under dependencies, where it places it, is
// looked up there; any other program still comes from PATH.
func TestLookPathUsesRuntimeOnlyForInstalledDependencies(t *testing.T) {
	root := fakeRuntime(t)
	writeExecutable(t, filepath.Join(root, "dependencies", "ffmpeg", "ffmpeg"+exeSuffix()))
	writeExecutable(t, filepath.Join(root, "dependencies", "gflow", "bin", "gflow"+exeSuffix()))
	t.Setenv("PATH", t.TempDir())
	if got, err := lookPath("ffmpeg"); err == nil {
		t.Fatalf("ffmpeg resolved to %q from an undeclared runtime location", got)
	}
	if got, err := lookPath("gflow"); err == nil {
		t.Fatalf("gflow resolved to %q from the runtime, which never installs it", got)
	}
	if _, err := lookPath("definitely-not-a-real-binary-xyz"); err == nil {
		t.Fatal("an unknown binary resolved")
	}
}

// The browser Facet installed is found under either name it ships with, and
// both renderers are handed it, HyperFrames unless the person named a
// browser for it themselves.
func TestPrivateBrowserIsSharedWithHyperFrames(t *testing.T) {
	root := fakeRuntime(t)
	t.Setenv(hyperframesBrowserEnv, "")
	for _, name := range []string{"REMOTION_BROWSER_EXECUTABLE", "PUPPETEER_EXECUTABLE_PATH", "CHROME_PATH"} {
		t.Setenv(name, "")
	}
	if privateBrowser() != "" {
		t.Fatal("a browser was found in an empty runtime")
	}
	name := "chrome-headless-shell" + exeSuffix()
	if runtime.GOOS != "windows" {
		name = "headless_shell"
	}
	browser := filepath.Join(root, "dependencies", "browser", name)
	writeExecutable(t, browser)
	if got := privateBrowser(); !sameFile(got, browser) {
		t.Fatalf("privateBrowser() = %q, want %q", got, browser)
	}
	if got := findBrowserExecutable(); !sameFile(got, browser) {
		t.Fatalf("a Remotion render would use %q, not the private browser", got)
	}
	env := hyperframesEnvironment()
	if len(env) == 0 || env[len(env)-1] != hyperframesBrowserEnv+"="+privateBrowser() {
		t.Fatalf("HyperFrames is not handed the private browser: %v", env[max(0, len(env)-1):])
	}
	t.Setenv(hyperframesBrowserEnv, "/the/person's/chrome")
	if hyperframesEnvironment() != nil {
		t.Fatal("the person's own HYPERFRAMES_BROWSER_PATH was overridden")
	}
}

// A directory, or on POSIX a file without an execute bit, is not a program.
func TestRuntimeDependencyMustBeAnExecutableFile(t *testing.T) {
	root := fakeRuntime(t)
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(privateNodePath(root), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := lookPath("node"); err == nil {
		t.Fatalf("a directory was resolved as node: %q", got)
	}
	if runtime.GOOS != "windows" {
		piper := privatePiperPath(root)
		if err := os.MkdirAll(filepath.Dir(piper), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(piper, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := lookPath("piper"); err == nil {
			t.Fatalf("a non-executable file was resolved as piper: %q", got)
		}
	}
}

// The listing reports the binary a run would actually use.
func TestListingReportsRuntimeNode(t *testing.T) {
	root := fakeRuntime(t)
	t.Setenv("PATH", t.TempDir())
	node := privateNodePath(root)
	writeExecutable(t, node)
	deps, _ := summary("video_compose")["dependencies"].([]any)
	for _, d := range deps {
		m := d.(map[string]any)
		if m["name"] == "node" {
			path, _ := m["path"].(string)
			if !sameFile(path, node) || m["available"] != true || m["resolution"] != ResolutionSatisfied {
				t.Fatalf("node dependency does not report the runtime copy: %#v", m)
			}
			return
		}
	}
	t.Fatal("video_compose does not declare node")
}

func TestRuntimeRootIsParentOfExecutableDirectory(t *testing.T) {
	root := fakeRuntime(t)
	if got := runtimeRoot(); !sameFile(got, root) {
		t.Fatalf("runtimeRoot() = %q, want %q", got, root)
	}
}

// The renderers declare the browser they draw frames with, so Readiness
// names it among what is missing (v0.0.3-uat caveat 4).
func TestRenderToolsDeclareTheBrowser(t *testing.T) {
	for _, tool := range []string{"video_compose", "hyperframes_compose"} {
		deps, _ := summary(tool)["dependencies"].([]any)
		found := false
		for _, d := range deps {
			m := d.(map[string]any)
			if m["name"] != "browser" {
				continue
			}
			found = true
			if m["type"] != "runtime" {
				t.Errorf("%s browser dependency type = %v, want runtime", tool, m["type"])
			}
			if m["available"] != (BrowserExecutable() != "") {
				t.Errorf("%s browser available = %v, want whether a browser resolves", tool, m["available"])
			}
		}
		if !found {
			t.Errorf("%s does not declare a browser dependency", tool)
		}
	}
}
