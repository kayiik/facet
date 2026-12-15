package components

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kayiik/facet/internal/scene3d"
	"github.com/kayiik/facet/internal/toolbox"
)

// The optional tools pin exactly the releases the M3 issues name, on the
// hosts those releases ship builds for — no more, so an unsupported host
// is refused instead of half-supported.
func TestOptionalToolPins(t *testing.T) {
	wantPlatforms := map[string][]string{
		"bonedry":  {"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64"},
		"sculta":   {"linux/amd64", "linux/arm64"},
		"hullyeah": {"darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64"},
	}
	for _, tool := range optionalTools {
		var platforms []string
		for p, ds := range tool.pins {
			platforms = append(platforms, p)
			if len(ds) != 1 {
				t.Errorf("%s %s: %d downloads, want 1", tool.id, p, len(ds))
			}
			for _, d := range ds {
				if !strings.HasPrefix(d.URL, "https://github.com/wrong-nebula/") ||
					!strings.Contains(d.URL, "/v"+tool.version+"/") ||
					!hexDigest.MatchString(d.SHA256) || d.Size <= 0 {
					t.Errorf("%s %s: pin %+v is not a verified release download", tool.id, p, d)
				}
				exe := tool.program
				if strings.HasPrefix(p, "windows/") {
					exe += ".exe"
				}
				found := false
				for _, dest := range d.Files {
					if dest == "bin/"+exe {
						found = true
					}
				}
				if !found {
					t.Errorf("%s %s: archive mapping %v does not install bin/%s", tool.id, p, d.Files, exe)
				}
				if strings.Contains(d.Name, "metal") || strings.Contains(d.Name, "server") || strings.Contains(d.Name, "sandbox") {
					t.Errorf("%s %s: pin %s is a variant Facet does not run", tool.id, p, d.Name)
				}
			}
		}
		sort.Strings(platforms)
		if strings.Join(platforms, " ") != strings.Join(wantPlatforms[tool.id], " ") {
			t.Errorf("%s platforms = %v, want %v", tool.id, platforms, wantPlatforms[tool.id])
		}
		c, ok := Lookup(tool.id)
		if !ok || c.Default || c.Version != tool.version {
			t.Errorf("%s component = %+v, want a non-default component at %s", tool.id, c, tool.version)
		}
	}
	if tool, _ := lookupOptionalTool("sculta"); tool.program != "forma" {
		t.Errorf("sculta program = %q, want forma (the Sculta 0.4.6 executable)", tool.program)
	}
}

// countingTransport records download attempts; discovery must make none.
type countingTransport struct{ calls atomic.Int32 }

func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls.Add(1)
	return nil, errors.New("no downloads in this test")
}

// A clean base install works with all three tools absent, and neither
// discovery nor reopening a baked scene downloads an authoring tool.
func TestOptionalToolsAbsentAndBakedReopenNeverDownloads(t *testing.T) {
	root := fakeRuntime(t)
	transport := &countingTransport{}
	saved := client
	client = &http.Client{Transport: transport}
	t.Cleanup(func() { client = saved })

	for _, tool := range optionalTools {
		c, _ := Lookup(tool.id)
		s := StatusOf(c)
		want := Missing
		if len(tool.pins[platform]) == 0 {
			want = Unavailable
		}
		if s.State != want {
			t.Errorf("%s absent: state %s, want %s (%+v)", tool.id, s.State, want, s)
		}
	}
	_ = Statuses()

	// Reopen a baked scene: parse and validate it with the tools absent.
	scene := &scene3d.Scene{
		Version: scene3d.Version, ID: "kick", Units: "meters", Axes: "right_handed_y_up",
		Cameras:  []scene3d.Camera{{ID: "cam-a", FocalLengthMM: 35}},
		Shots:    []scene3d.Shot{{ID: "shot-1", CameraID: "cam-a", StartFrame: 0, EndFrame: 1080}},
		Delivery: scene3d.Delivery{FPS: 30, Width: 1920, Height: 1080, StartFrame: 0, EndFrame: 1080},
	}
	data, err := scene.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := scene3d.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if got := transport.calls.Load(); got != 0 {
		t.Fatalf("discovery/reopen attempted %d downloads, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(root, "dependencies")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("discovery/reopen created a dependencies folder: %v", err)
	}
}

// fakeToolArchive builds an archive with the layout the tool's pin for this
// platform expects, holding a script that answers --version.
func fakeToolArchive(t *testing.T, tool optionalTool) []byte {
	t.Helper()
	d := tool.pins[platform][0]
	files := map[string]string{}
	modes := map[string]fs.FileMode{}
	for src := range d.Files {
		name := src
		if d.Strip > 0 {
			name = "top/" + src
		}
		files[name] = "fixture\n"
		modes[name] = 0o644
		if strings.HasSuffix(src, tool.program) || strings.HasSuffix(src, tool.program+".exe") {
			files[name] = "#!/bin/sh\necho \"" + tool.program + " " + tool.version + "\"\n"
			modes[name] = 0o755
		}
	}
	if strings.HasSuffix(d.Name, ".zip") {
		return zipOf(t, files, modes)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(modes[name]), Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// serveToolPins points each supported tool's pin for this platform at a
// local fixture archive and returns the tools that can install here.
func serveToolPins(t *testing.T) []optionalTool {
	t.Helper()
	bodies := map[string][]byte{}
	var tools []optionalTool
	for _, tool := range optionalTools {
		if len(tool.pins[platform]) == 0 {
			continue
		}
		archive := fakeToolArchive(t, tool)
		bodies["/"+tool.id] = archive
		tools = append(tools, tool)
	}
	srv := serve(t, bodies)
	for _, tool := range tools {
		d := tool.pins[platform][0]
		d.URL = srv.URL + "/" + tool.id
		d.SHA256 = sha(bodies["/"+tool.id])
		d.Size = int64(len(bodies["/"+tool.id]))
		saved := tool.pins[platform]
		tool.pins[platform] = []download{d}
		t.Cleanup(func() { tool.pins[platform] = saved })
	}
	return tools
}

// Installing or removing one tool leaves the others usable, with the
// receipt recording source and digest provenance.
func TestOptionalToolsInstallAndRemoveIndependently(t *testing.T) {
	root := fakeRuntime(t)
	tools := serveToolPins(t)
	if len(tools) == 0 {
		t.Skipf("no optional tool ships for %s", platform)
	}
	var ids []string
	for _, tool := range tools {
		ids = append(ids, tool.id)
	}
	var log bytes.Buffer
	if err := Install(context.Background(), ids, Options{Log: &log}); err != nil {
		t.Fatalf("install %v: %v\n%s", ids, err, log.String())
	}
	for _, tool := range tools {
		c, _ := Lookup(tool.id)
		s := StatusOf(c)
		want := filepath.Join(root, "dependencies", tool.id, optionalToolExecutable(tool))
		if s.State != Installed || !sameFile(s.Path, want) || s.Found != tool.version {
			t.Fatalf("%s after install: %+v, want installed at %s", tool.id, s, want)
		}
		if resolved, err := toolbox.ResolveProgram(tool.program); err != nil || !sameFile(resolved, want) {
			t.Fatalf("toolbox resolves %s to %q (%v), want %s", tool.program, resolved, err, want)
		}
		r, ok := readReceipt(filepath.Join(root, "dependencies", tool.id))
		if !ok || r.Component != tool.id || r.Version != tool.version || r.Platform != platform ||
			len(r.Sources) != 1 || len(r.Digests) != 1 || !hexDigest.MatchString(r.Digests[0]) {
			t.Fatalf("%s receipt = %+v (ok=%v), want provenance with source and digest", tool.id, r, ok)
		}
	}
	// Remove the first; the rest stay installed and resolvable.
	first := tools[0]
	if err := Remove([]string{first.id}, Options{}); err != nil {
		t.Fatal(err)
	}
	if s := StatusOf(mustLookup(t, first.id)); s.State == Installed {
		t.Fatalf("%s still installed after remove: %+v", first.id, s)
	}
	for _, tool := range tools[1:] {
		if s := StatusOf(mustLookup(t, tool.id)); s.State != Installed {
			t.Fatalf("removing %s broke %s: %+v", first.id, tool.id, s)
		}
		if _, err := toolbox.ResolveProgram(tool.program); err != nil {
			t.Fatalf("removing %s broke resolving %s: %v", first.id, tool.program, err)
		}
	}
}

func mustLookup(t *testing.T, id string) Component {
	t.Helper()
	c, ok := Lookup(id)
	if !ok {
		t.Fatalf("no component %s", id)
	}
	return c
}

// A bad hash is refused and the previous install is preserved.
func TestOptionalToolBadHashRefusedAndPreservesPrevious(t *testing.T) {
	root := fakeRuntime(t)
	tools := serveToolPins(t)
	if len(tools) == 0 {
		t.Skipf("no optional tool ships for %s", platform)
	}
	tool := tools[0]
	if err := Install(context.Background(), []string{tool.id}, Options{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "dependencies", tool.id, receiptName))
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt the pin: the served bytes no longer match it.
	d := tool.pins[platform][0]
	d.SHA256 = sha([]byte("not the archive"))
	tool.pins[platform] = []download{d}
	err = Install(context.Background(), []string{tool.id}, Options{Force: true})
	var mismatch *checksumError
	if !errors.As(err, &mismatch) {
		t.Fatalf("bad hash install error = %v, want a checksum refusal", err)
	}
	if s := StatusOf(mustLookup(t, tool.id)); s.State != Installed || s.Found != tool.version {
		t.Fatalf("previous install not preserved: %+v", s)
	}
	after, err := os.ReadFile(filepath.Join(root, "dependencies", tool.id, receiptName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("receipt changed after refused install: %v", err)
	}
}

// An unsupported host is refused before any download: Sculta 0.4.6 ships
// Linux builds only.
func TestOptionalToolUnsupportedHostRefusedPreDownload(t *testing.T) {
	fakeRuntime(t)
	transport := &countingTransport{}
	savedClient := client
	client = &http.Client{Transport: transport}
	t.Cleanup(func() { client = savedClient })
	savedPlatform := platform
	platform = "windows/amd64"
	t.Cleanup(func() { platform = savedPlatform })

	c := mustLookup(t, "sculta")
	if s := StatusOf(c); s.State != Unavailable || !strings.Contains(s.Detail, "windows/amd64") {
		t.Fatalf("sculta on windows/amd64: %+v, want unavailable naming the host", s)
	}
	if _, err := Plan([]string{"sculta"}, false); err == nil {
		t.Fatal("planning sculta on an unsupported host succeeded")
	}
	if err := Install(context.Background(), []string{"sculta"}, Options{}); err == nil {
		t.Fatal("installing sculta on an unsupported host succeeded")
	}
	// `all` skips what this host cannot run instead of failing on it.
	ids, err := expand([]string{"all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if id == "sculta" {
			t.Fatalf("expand(all) on windows/amd64 includes sculta: %v", ids)
		}
	}
	if got := transport.calls.Load(); got != 0 {
		t.Fatalf("unsupported host attempted %d downloads, want 0", got)
	}
}

// A copy already on the computer counts only at the pinned version.
func TestOptionalToolSystemCopyMustMatchPin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake system program is a shell script")
	}
	fakeRuntime(t)
	tool, _ := lookupOptionalTool("bonedry")
	if len(tool.pins[platform]) == 0 {
		t.Skipf("bonedry does not ship for %s", platform)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "bonedry")
	write := func(version string) {
		t.Helper()
		script := "#!/bin/sh\necho \"bonedry " + version + "\"\n"
		if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	write("0.1.0")
	if s := StatusOf(mustLookup(t, "bonedry")); s.State != Missing || !strings.Contains(s.Detail, bonedryVersion) {
		t.Fatalf("wrong-version system bonedry: %+v, want missing naming the pin", s)
	}
	write(bonedryVersion)
	if s := StatusOf(mustLookup(t, "bonedry")); s.State != System || s.Found != bonedryVersion {
		t.Fatalf("pinned system bonedry: %+v, want system at %s", s, bonedryVersion)
	}
	// The receipt JSON shape stays readable for older receipts without
	// digests (provenance is additive).
	var r receipt
	if err := json.Unmarshal([]byte(`{"component":"bonedry","version":"0.2.0","platform":"linux/amd64","installed_at":"2026-12-15T00:00:00Z"}`), &r); err != nil {
		t.Fatal(err)
	}
}
