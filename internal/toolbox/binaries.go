package toolbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kayiik/facet/internal/facethome"
)

// Runtime layout.
//
// A user-wide install keeps everything Facet ships or installs under one
// runtime directory, the parent of the directory holding the executable:
//
//	<runtime>/bin/facet[.exe]
//	<runtime>/dependencies/ffmpeg/bin/        private FFmpeg and FFprobe
//	<runtime>/dependencies/node/              optional private Node (node.exe, or bin/node)
//	<runtime>/dependencies/browser/           Chrome headless shell both renderers use
//	<runtime>/dependencies/remotion-composer/ composer sources (+ node_modules)
//	<runtime>/dependencies/piper/             Python venv (Scripts\piper.exe, or bin/piper)
//	<runtime>/dependencies/voices/<voice>.onnx (+ .onnx.json)
//	<runtime>/dependencies/hyperframes/node_modules/hyperframes/bin/hyperframes.mjs
//	<runtime>/dependencies/bonedry/bin/       optional BoneDry (facet install bonedry)
//	<runtime>/dependencies/sculta/bin/forma   optional Sculta, whose executable is forma
//	<runtime>/dependencies/hullyeah/bin/      optional Hullyeah
//
// `facet install` puts the components there. Resolving them relative to the
// executable makes an installed Facet independent of PATH, of the working
// directory and of whatever launcher started it, while a development build
// still finds tools on PATH.

// executablePath locates the running executable. A variable so tests can
// place a fake runtime around a fake executable.
var executablePath = os.Executable

// Executable returns the running facet, resolved through links, or "" when it
// cannot be located. An installed facet lives in its runtime, which upgrades
// replace in place, so CLIs can register this path for good.
func Executable() string {
	exe, err := executablePath()
	if err != nil || exe == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Clean(exe)
}

// runtimeRoot returns <runtime>, or "" when the executable cannot be located.
func runtimeRoot() string {
	exe := Executable()
	if exe == "" {
		return ""
	}
	return filepath.Dir(filepath.Dir(exe))
}

// RuntimeRoot returns the runtime directory this facet belongs to, or "".
func RuntimeRoot() string { return runtimeRoot() }

// UseExecutable makes the toolbox resolve its runtime as if it ran from exe,
// and returns the function that undoes it. Tests of packages built on the
// toolbox use it to lay out a runtime of their own.
func UseExecutable(exe string) (restore func()) {
	previous := executablePath
	executablePath = func() (string, error) { return exe, nil }
	return func() { executablePath = previous }
}

// runtimeDependency joins parts under <runtime>/dependencies, or returns ""
// when the runtime directory is unknown. This is the install target: where
// `facet install` puts a component for this executable.
func runtimeDependency(parts ...string) string {
	root := runtimeRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(append([]string{root, "dependencies"}, parts...)...)
}

// RuntimeDependency joins parts under <runtime>/dependencies, or returns "".
func RuntimeDependency(parts ...string) string { return runtimeDependency(parts...) }

// dependencyRoots are the runtimes whose installed components this facet may
// run, in order: its own runtime first, then the installed runtime under
// Facet's home (<home>/current, the installer's symlink to
// <home>/runtimes/<version>), then Facet's home itself when it is laid out
// as a runtime. A loose or development binary beside no components still
// finds the Piper, voices and HyperFrames the installer placed in
// ~/.facet, instead of reporting them missing while they sit on disk.
//
// Facet's home is FACET_HOME-scoped, so a second Toolkit with its own
// FACET_HOME (the Facet App's) never picks up the user-wide install: its
// fallback is its own home, or nothing.
func dependencyRoots() []string {
	var roots []string
	seen := map[string]bool{}
	add := func(root string) {
		if root == "" {
			return
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		root = filepath.Clean(root)
		if !seen[root] {
			seen[root] = true
			roots = append(roots, root)
		}
	}
	add(runtimeRoot())
	if home := facethome.Dir(); home != "" {
		add(filepath.Join(home, "current"))
		add(home)
	}
	return roots
}

// runtimeDependencyLookup returns the first existing copy of a dependency
// across dependencyRoots, or "". Resolution uses it; installation does not
// (runtimeDependency stays this executable's own runtime).
func runtimeDependencyLookup(parts ...string) string {
	for _, root := range dependencyRoots() {
		candidate := filepath.Join(append([]string{root, "dependencies"}, parts...)...)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// RuntimeDependencyLookup returns the first existing copy of a dependency
// this facet would run, or "".
func RuntimeDependencyLookup(parts ...string) string {
	return runtimeDependencyLookup(parts...)
}

// dependencySearchPaths names every place a dependency was looked for, for
// a dependency_missing report an agent can act on.
func dependencySearchPaths(parts ...string) []string {
	var paths []string
	for _, root := range dependencyRoots() {
		paths = append(paths, filepath.Join(append([]string{root, "dependencies"}, parts...)...))
	}
	return paths
}

// runtimeBinary returns the private copy of program installed under
// <runtime>/dependencies, or "" when there is none. Only programs the
// installer actually places there are looked up.
func runtimeBinary(program string) string {
	var parts []string
	switch name := strings.ToLower(strings.TrimSpace(program)); name {
	case "ffmpeg", "ffprobe":
		if runtime.GOOS == "windows" {
			parts = []string{"ffmpeg", "bin", name + ".exe"}
		} else {
			parts = []string{"ffmpeg", "bin", name}
		}
	case "node":
		if runtime.GOOS == "windows" {
			parts = []string{"node", "node.exe"}
		} else {
			parts = []string{"node", "bin", "node"}
		}
	case "piper":
		if runtime.GOOS == "windows" {
			parts = []string{"piper", "Scripts", "piper.exe"}
		} else {
			parts = []string{"piper", "bin", "piper"}
		}
	case "bonedry", "forma", "hullyeah":
		// The optional 3D authoring tools; Sculta's executable is forma
		// and lives under the sculta component folder.
		dir := name
		if name == "forma" {
			dir = "sculta"
		}
		exe := name
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		parts = []string{dir, "bin", exe}
	default:
		return ""
	}
	if candidate := runtimeDependencyLookup(parts...); candidate != "" && executableFile(candidate) {
		return candidate
	}
	return ""
}

// privateBrowser returns the Chrome headless shell installed under
// <runtime>/dependencies/browser, or "". Chrome for Testing names it
// chrome-headless-shell; the Linux arm64 build calls it headless_shell.
func privateBrowser() string {
	names := []string{"chrome-headless-shell", "headless_shell"}
	if runtime.GOOS == "windows" {
		names = []string{"chrome-headless-shell.exe"}
	}
	for _, name := range names {
		if candidate := runtimeDependencyLookup("browser", name); candidate != "" && executableFile(candidate) {
			return candidate
		}
	}
	return ""
}

// BrowserExecutable returns the browser a Remotion render uses, resolved
// exactly as the render resolves it, or "" when there is none.
func BrowserExecutable() string { return findBrowserExecutable() }

// PrivateBrowser returns the browser Facet installed, or "".
func PrivateBrowser() string { return privateBrowser() }

// HyperFramesEntry returns the HyperFrames CLI a hyperframes_compose run
// uses, resolved exactly as the run resolves it.
func HyperFramesEntry() (string, error) { return hyperframesEntry() }

// executableFile reports whether path is a regular file this process could
// execute. Windows has no execute bit, so a regular file is enough there.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0
}

// lookPath resolves a program: the runtime's private copy first, then PATH.
//
// This is the single resolution point for the whole toolbox, so a tool, its
// dependency report and `tools describe` can never disagree about which
// binary runs.
func lookPath(program string) (string, error) {
	if path := runtimeBinary(program); path != "" {
		return path, nil
	}
	return exec.LookPath(program)
}

// ResolveProgram returns the program the toolbox runs for name, resolved
// exactly as its tools resolve it, so a report (facet doctor) can never
// disagree with what a tool would run.
func ResolveProgram(name string) (string, error) { return lookPath(name) }

// ComposerStatus reports the Remotion composer this facet renders with and
// whether it can render: its render CLI must be installed, not merely its
// directory present.
func ComposerStatus() (dir string, usable bool, err error) {
	dir, err = findComposerDir()
	if err != nil || dir == "" {
		return dir, false, err
	}
	return dir, fileExists(filepath.Join(dir, "node_modules", "@remotion", "cli", "remotion-cli.js")), nil
}
