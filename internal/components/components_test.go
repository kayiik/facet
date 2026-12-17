package components

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	facet "github.com/kayiik/facet"
	"github.com/kayiik/facet/internal/toolbox"
)

// fakeRuntime lays out <runtime>/bin/facet in a temporary folder and makes
// the toolbox resolve its runtime there, with nothing on PATH.
func fakeRuntime(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	exe := filepath.Join(root, "bin", "facet")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(toolbox.UseExecutable(exe))
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{"REMOTION_BROWSER_EXECUTABLE", "PUPPETEER_EXECUTABLE_PATH", "CHROME_PATH", "FACET_REMOTION_COMPOSER", "FACET_HYPERFRAMES"} {
		t.Setenv(name, "")
	}
	return root
}

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func zipOf(t *testing.T, files map[string]string, modes map[string]fs.FileMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		mode := modes[name]
		if mode == 0 {
			mode = 0o644
		}
		h.SetMode(mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[name]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// serve answers each path with its body.
func serve(t *testing.T, bodies map[string][]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func allPins() map[string][]download {
	all := map[string][]download{"voice": voicePins}
	for component, pins := range map[string]map[string][]download{"node": nodePins, "ffmpeg": ffmpegPins, "browser": browserPins, "bonedry": bonedryPins, "sculta": scultaPins, "hullyeah": hullyeahPins} {
		for p, ds := range pins {
			all[component+" "+p] = ds
		}
	}
	return all
}

var hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Every pin is an https download with a SHA-256 and a name of its own, and
// the downloaded programs cover all six platforms facet is built for.
func TestPinsAreCompleteAndChecked(t *testing.T) {
	names := map[string]string{}
	for owner, ds := range allPins() {
		for _, d := range ds {
			if !strings.HasPrefix(d.URL, "https://") || !hexDigest.MatchString(d.SHA256) || d.Name == "" {
				t.Errorf("%s: pin %+v lacks an https URL, a SHA-256 or a name", owner, d)
			}
			if other, ok := names[d.Name]; ok && other != d.SHA256 {
				t.Errorf("%s: two pins share the name %s", owner, d.Name)
			}
			names[d.Name] = d.SHA256
		}
	}
	for _, p := range []string{"windows/amd64", "windows/arm64", "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"} {
		for component, pins := range map[string]map[string][]download{"node": nodePins, "ffmpeg": ffmpegPins, "browser": browserPins} {
			if len(pins[p]) == 0 {
				t.Errorf("no %s pin for %s", component, p)
			}
		}
		for _, d := range ffmpegPins[p] {
			for _, dest := range d.Files {
				if !strings.HasPrefix(dest, "bin/") {
					t.Errorf("ffmpeg %s puts %s outside bin/", p, dest)
				}
			}
		}
	}
}

// The HyperFrames files pin the versions Facet reports — HyperFrames, the
// GSAP staged beside it, and the Node.js floor both declare — in the
// package and its lockfile alike. These are the exact files `facet install
// hyperframes` stages and runs `npm ci` on, so a drift here is a drift in
// what renders.
func TestHyperFramesPinMatchesItsFiles(t *testing.T) {
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
		Engines      map[string]string `json:"engines"`
		AllowScripts map[string]bool   `json:"allowScripts"`
	}
	data, _ := hyperframesFiles.ReadFile("hyperframes/package.json")
	if err := json.Unmarshal(data, &pkg); err != nil || pkg.Dependencies["hyperframes"] != hyperframesVersion {
		t.Fatalf("package.json pins hyperframes %q (%v), want %s", pkg.Dependencies["hyperframes"], err, hyperframesVersion)
	}
	if pkg.Dependencies["gsap"] != gsapVersion {
		t.Fatalf("package.json pins gsap %q, want %s", pkg.Dependencies["gsap"], gsapVersion)
	}
	if want := ">=" + nodeMinimumVersion; pkg.Engines["node"] != want {
		t.Fatalf("package.json engines.node = %q, want %q", pkg.Engines["node"], want)
	}
	var lock struct {
		Packages map[string]struct {
			Version          string            `json:"version"`
			Dependencies     map[string]string `json:"dependencies"`
			Engines          map[string]string `json:"engines"`
			HasInstallScript bool              `json:"hasInstallScript"`
		} `json:"packages"`
	}
	data, _ = hyperframesFiles.ReadFile("hyperframes/package-lock.json")
	if err := json.Unmarshal(data, &lock); err != nil || lock.Packages["node_modules/hyperframes"].Version != hyperframesVersion {
		t.Fatalf("the lockfile does not pin hyperframes %s: %v", hyperframesVersion, err)
	}
	if got := lock.Packages["node_modules/gsap"].Version; got != gsapVersion {
		t.Fatalf("the lockfile pins gsap %q, want %s", got, gsapVersion)
	}
	// The lockfile root is what `npm ci` checks the staged package.json
	// against; it must carry the same pins and floor.
	root := lock.Packages[""]
	if root.Dependencies["hyperframes"] != hyperframesVersion || root.Dependencies["gsap"] != gsapVersion {
		t.Fatalf("the lockfile root pins %v, want hyperframes %s and gsap %s", root.Dependencies, hyperframesVersion, gsapVersion)
	}
	if want := ">=" + nodeMinimumVersion; root.Engines["node"] != want {
		t.Fatalf("the lockfile root engines.node = %q, want %q", root.Engines["node"], want)
	}
	// The floor Facet enforces is the one the pinned HyperFrames itself
	// declares, not a number Facet invented beside it.
	if want := ">=" + nodeMinimumVersion; lock.Packages["node_modules/hyperframes"].Engines["node"] != want {
		t.Fatalf("hyperframes %s declares engines.node %q, want %q (nodeMinimumVersion)", hyperframesVersion, lock.Packages["node_modules/hyperframes"].Engines["node"], want)
	}
	if !versionAtLeast(nodeVersion, nodeMinimumVersion) {
		t.Fatalf("Facet's pinned Node.js %s is below its own minimum %s", nodeVersion, nodeMinimumVersion)
	}
	// Every package with an install script is approved by name and version,
	// so a future npm that blocks unreviewed scripts installs the same tree,
	// and no approval outlives the package it approved.
	approved := map[string]bool{}
	for name, p := range lock.Packages {
		if p.HasInstallScript {
			key := path.Base(name)
			if scope := path.Base(path.Dir(name)); strings.HasPrefix(scope, "@") {
				key = scope + "/" + key
			}
			approved[key+"@"+p.Version] = true
			if !pkg.AllowScripts[key+"@"+p.Version] {
				t.Errorf("%s@%s runs an install script that allowScripts does not approve", key, p.Version)
			}
		}
	}
	for key := range pkg.AllowScripts {
		if !approved[key] {
			t.Errorf("allowScripts approves %s, which no locked package with an install script matches", key)
		}
	}
}

// The M1.3 chosen stack (facet#125, docs/testing/m1-chosen-stack.md):
// the adopted candidates move together or not at all. Every browser pin
// is the same Chrome for Testing version on every platform (no
// per-platform exception), and every Remotion package in the composer —
// direct and transitive, package.json and lockfile alike — is one
// version, so a partial bump cannot render with a mixed stack.
func TestChosenStackPinsTogether(t *testing.T) {
	for platform, ds := range browserPins {
		for _, d := range ds {
			if !strings.Contains(d.Name, browserVersion) || !strings.Contains(d.URL, "/"+browserVersion+"/") {
				t.Errorf("browser %s pin %s (%s) is not Chrome %s", platform, d.Name, d.URL, browserVersion)
			}
		}
	}
	if len(browserVersions) != 0 {
		t.Errorf("browserVersions = %v, want no per-platform exception in the chosen stack", browserVersions)
	}
	if piperVersion == "" {
		t.Error("the chosen stack names no Piper version")
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	data, err := composerFile("package.json")
	if err != nil || json.Unmarshal(data, &pkg) != nil {
		t.Fatalf("read composer package.json: %v", err)
	}
	remotion := pkg.Dependencies["remotion"]
	if remotion == "" {
		t.Fatal("the composer pins no remotion version")
	}
	for name, version := range pkg.Dependencies {
		if name == "remotion" || strings.HasPrefix(name, "@remotion/") {
			if version != remotion {
				t.Errorf("composer package.json pins %s %s, want remotion %s (all packages together)", name, version, remotion)
			}
		}
	}
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	data, err = composerFile("package-lock.json")
	if err != nil || json.Unmarshal(data, &lock) != nil {
		t.Fatalf("read composer package-lock.json: %v", err)
	}
	seen := 0
	for name, p := range lock.Packages {
		base := path.Base(name)
		if base == "remotion" || strings.Contains(name, "node_modules/@remotion/") {
			seen++
			if p.Version != remotion {
				t.Errorf("composer lockfile pins %s %s, want %s (all packages together)", name, p.Version, remotion)
			}
		}
	}
	if seen == 0 {
		t.Error("the composer lockfile holds no Remotion packages")
	}
}

func TestVersionAtLeast(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"22.19.0", true}, {"22.19", true}, {"22.19.1", true},
		{"22.20.0", true}, {"23.0.0", true}, {"24.24.0", true},
		{"22.18.0", false}, {"22.18.9", false}, {"22.0.0", false},
		{"21.99.99", false}, {"", false}, {"garbage", false},
	} {
		if got := versionAtLeast(c.version, nodeMinimumVersion); got != c.want {
			t.Errorf("versionAtLeast(%q, %q) = %v, want %v", c.version, nodeMinimumVersion, got, c.want)
		}
	}
}

// The composer facet writes is exactly what composer-manifest.json allows,
// with its package files.
func TestEmbeddedComposerIsTheAllowlist(t *testing.T) {
	var manifest struct {
		AllowedSourcePaths []string `json:"allowedSourcePaths"`
	}
	data, err := composerFile("composer-manifest.json")
	if err != nil || json.Unmarshal(data, &manifest) != nil {
		t.Fatalf("composer-manifest.json: %v", err)
	}
	want := append([]string{"composer-manifest.json", "package-lock.json", "package.json", "tsconfig.json"}, manifest.AllowedSourcePaths...)
	var got []string
	fs.WalkDir(facet.Composer, "remotion-composer", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			got = append(got, strings.TrimPrefix(name, "remotion-composer/"))
		}
		return err
	})
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("embedded composer:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if remotionVersion() == "" {
		t.Fatal("the composer names no remotion version")
	}
}

func TestFetchChecksTheDigest(t *testing.T) {
	body := []byte("the pinned bytes")
	srv := serve(t, map[string][]byte{"/file.zip": body})
	dir := t.TempDir()
	good := download{Name: "file.zip", URL: srv.URL + "/file.zip", SHA256: sha(body)}
	if got, err := fetch(context.Background(), good, dir, Options{}); err != nil || filepath.Base(got) != "file.zip" {
		t.Fatalf("fetch = %q, %v", got, err)
	}
	bad := good
	bad.SHA256 = sha([]byte("other bytes"))
	os.Remove(filepath.Join(dir, "file.zip"))
	_, err := fetch(context.Background(), bad, dir, Options{})
	var mismatch *checksumError
	if !errors.As(err, &mismatch) {
		t.Fatalf("a wrong digest was accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "file.zip")); err == nil {
		t.Fatal("a download that failed its checksum was kept")
	}
}

func TestFetchFromAFolder(t *testing.T) {
	body := []byte("offline bytes")
	from := t.TempDir()
	os.WriteFile(filepath.Join(from, "pinned.zip"), body, 0o644)
	d := download{Name: "pinned.zip", URL: "https://example.invalid/pinned.zip", SHA256: sha(body)}
	if _, err := fetch(context.Background(), d, t.TempDir(), Options{From: from, Offline: true}); err != nil {
		t.Fatalf("a matching file in --from was refused: %v", err)
	}
	os.WriteFile(filepath.Join(from, "pinned.zip"), []byte("tampered"), 0o644)
	if _, err := fetch(context.Background(), d, t.TempDir(), Options{From: from, Offline: true}); err == nil {
		t.Fatal("a tampered file in --from was accepted")
	}
	missing := d
	missing.Name = "absent.zip"
	if _, err := fetch(context.Background(), missing, t.TempDir(), Options{From: from, Offline: true}); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("an offline install downloaded or failed unclearly: %v", err)
	}
}

func TestUnzipStripsMapsAndStaysInside(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(archive, zipOf(t, map[string]string{
		"top/bin/tool":     "program",
		"top/doc/readme":   "text",
		"top/../../escape": "outside",
	}, map[string]fs.FileMode{"top/bin/tool": 0o755}), 0o644)
	dir := t.TempDir()
	if err := unpack(archive, dir, download{Name: "a.zip", Strip: 1}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"bin/tool", "doc/readme"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("missing %s", want)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Fatal("an archive path left the folder")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(dir, "bin", "tool")); info == nil || info.Mode()&0o111 == 0 {
			t.Error("the program lost its execute bit")
		}
	}
	mapped := t.TempDir()
	if err := unpack(archive, mapped, download{Name: "a.zip", Strip: 1, Files: map[string]string{"bin/tool": "bin/renamed"}}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(mapped, "bin"))
	if len(entries) != 1 || entries[0].Name() != "renamed" {
		t.Fatalf("Files took %v", entries)
	}
	if _, err := os.Stat(filepath.Join(mapped, "doc")); err == nil {
		t.Fatal("Files took a path it does not name")
	}
	if err := unpack(archive, t.TempDir(), download{Name: "a.zip", Strip: 1, Files: map[string]string{"bin/absent": "bin/absent"}}); err == nil {
		t.Fatal("an archive without a named file unpacked")
	}
}

func TestUntarKeepsLinksInside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archives with links are unpacked on Linux and macOS only")
	}
	build := func(link string) string {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		tw.WriteHeader(&tar.Header{Name: "node/lib/cli.js", Mode: 0o755, Size: 2, Typeflag: tar.TypeReg})
		tw.Write([]byte("js"))
		tw.WriteHeader(&tar.Header{Name: "node/bin/npm", Linkname: link, Typeflag: tar.TypeSymlink})
		tw.Close()
		gz.Close()
		file := filepath.Join(t.TempDir(), "n.tar.gz")
		os.WriteFile(file, buf.Bytes(), 0o644)
		return file
	}
	dir := t.TempDir()
	if err := unpack(build("../lib/cli.js"), dir, download{Name: "n.tar.gz", Strip: 1}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bin", "npm")); err != nil || string(data) != "js" {
		t.Fatalf("the link does not lead to its target: %q, %v", data, err)
	}
	for _, link := range []string{"../../../etc/passwd", "/etc/passwd"} {
		if err := unpack(build(link), t.TempDir(), download{Name: "n.tar.gz", Strip: 1}); err == nil {
			t.Errorf("a link to %s was unpacked", link)
		}
	}
}

// facet install fetches, checks, unpacks and records a component, which
// Facet's tools then find; facet remove takes it away again.
func TestInstallAndRemoveTheBrowser(t *testing.T) {
	root := fakeRuntime(t)
	exe := "chrome-headless-shell"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	archive := zipOf(t, map[string]string{"chrome-headless-shell-test/" + exe: "browser", "chrome-headless-shell-test/lib.so": "lib"},
		map[string]fs.FileMode{"chrome-headless-shell-test/" + exe: 0o755})
	srv := serve(t, map[string][]byte{"/browser.zip": archive})
	saved := browserPins[platform]
	browserPins[platform] = []download{{Name: "browser-test.zip", URL: srv.URL + "/browser.zip", SHA256: sha(archive), Strip: 1}}
	t.Cleanup(func() { browserPins[platform] = saved })

	c, _ := Lookup("browser")
	if s := StatusOf(c); s.State == Installed {
		t.Fatalf("browser is installed before install: %+v", s)
	}
	// Forced: a desktop Chrome or Edge on the computer running the test
	// would otherwise count as the browser already being there.
	var log bytes.Buffer
	if err := Install(context.Background(), []string{"browser"}, Options{Force: true, Log: &log}); err != nil {
		t.Fatalf("install: %v\n%s", err, log.String())
	}
	s := StatusOf(c)
	want := filepath.Join(root, "dependencies", "browser", exe)
	if s.State != Installed || !sameFile(s.Path, want) || s.Found != c.Version {
		t.Fatalf("after install: %+v", s)
	}
	if !sameFile(toolbox.BrowserExecutable(), want) {
		t.Fatalf("a Remotion render would use %q", toolbox.BrowserExecutable())
	}
	leftovers, _ := filepath.Glob(filepath.Join(root, "dependencies", ".install-*"))
	if len(leftovers) != 0 {
		t.Fatalf("install left %v", leftovers)
	}
	// A second install does nothing; a forced one replaces it in place.
	if err := Install(context.Background(), []string{"browser"}, Options{}); err != nil {
		t.Fatal(err)
	}
	if err := Install(context.Background(), []string{"browser"}, Options{Force: true}); err != nil {
		t.Fatal(err)
	}
	if !sameFile(StatusOf(c).Path, want) {
		t.Fatal("a forced reinstall lost the browser")
	}
	if err := Remove([]string{"browser"}, Options{}); err != nil {
		t.Fatal(err)
	}
	if s := StatusOf(c); s.State == Installed {
		t.Fatalf("after remove: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(root, "dependencies", "browser")); err == nil {
		t.Fatal("remove left the folder")
	}
}

func sameFile(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// What facet install did not make, it neither replaces nor removes.
func TestInstallLeavesForeignFoldersAlone(t *testing.T) {
	root := fakeRuntime(t)
	foreign := filepath.Join(root, "dependencies", "browser")
	os.MkdirAll(foreign, 0o755)
	os.WriteFile(filepath.Join(foreign, "mine.txt"), []byte("the person's"), 0o644)
	if err := Remove([]string{"browser"}, Options{}); err == nil {
		t.Fatal("remove deleted a folder facet install did not make")
	}
	if err := replaceable(foreign, false); err == nil {
		t.Fatal("install would replace a folder facet install did not make")
	}
	if err := replaceable(foreign, true); err != nil {
		t.Fatalf("--force cannot replace it: %v", err)
	}
	if _, err := os.Stat(filepath.Join(foreign, "mine.txt")); err != nil {
		t.Fatal("the person's file is gone")
	}
}

// Installing a component installs the missing ones it runs on first.
func TestPlanAddsMissingNeedsInOrder(t *testing.T) {
	fakeRuntime(t)
	plan, err := Plan([]string{"remotion"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range plan {
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 || ids[len(ids)-1] != "remotion" || !strings.Contains(strings.Join(ids, " "), "node") {
		t.Fatalf("plan for remotion = %v; want node first and remotion last", ids)
	}
	if _, err := Plan([]string{"nonsense"}, false); err == nil {
		t.Fatal("an unknown component was planned")
	}
}

// A system Node.js without npm beside it is Missing, so Plan installs
// Facet's node instead of leaving a node the renderers cannot use
// (F-C6-1): npm ci runs with the npm beside the node it runs with, and a
// PATH-visible npm does not count.
func TestNodeWithoutNpmBesideItIsMissing(t *testing.T) {
	fakeRuntime(t)
	bin := t.TempDir()
	node := filepath.Join(bin, "node")
	content := "#!/bin/sh\necho v24.24.0\n"
	if runtime.GOOS == "windows" {
		// Windows only executes node through PATHEXT (.exe/.cmd); a bare
		// shell script is invisible to LookPath.
		node += ".cmd"
		content = "@echo v24.24.0\n"
	}
	if err := os.WriteFile(node, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	c, _ := Lookup("node")
	if s := StatusOf(c); s.State != Missing {
		t.Fatalf("node without npm beside it: %+v", s)
	}
	plan, err := Plan([]string{"remotion"}, false)
	if err != nil {
		t.Fatal(err)
	}
	planned := false
	for _, s := range plan {
		if s.ID == "node" {
			planned = true
		}
	}
	if !planned {
		t.Fatalf("plan for remotion does not include node: %v", plan)
	}
	// With npm beside the node, the system node counts again, and Plan
	// leaves it alone.
	npmDir := filepath.Join(bin, "node_modules", "npm", "bin")
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(npmDir, "npm-cli.js"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := StatusOf(c); s.State != System {
		t.Fatalf("node with npm beside it: %+v", s)
	}
	plan, err = Plan([]string{"remotion"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range plan {
		if s.ID == "node" {
			t.Fatalf("plan for remotion still includes a usable system node: %v", plan)
		}
	}
}

// A system Node.js below the HyperFrames floor is rejected even when its
// major version matches and npm sits beside it — 22.18 would pass a
// major-only check and then fail inside HyperFrames — with recovery
// instructions, and Plan installs Facet's pinned node instead. At the
// floor exactly, the system node counts.
func TestSystemNodeBelowHyperFramesFloorIsRejected(t *testing.T) {
	fakeRuntime(t)
	bin := t.TempDir()
	node := filepath.Join(bin, "node")
	if runtime.GOOS == "windows" {
		node += ".cmd"
	}
	writeNode := func(version string) {
		t.Helper()
		content := "#!/bin/sh\necho v" + version + "\n"
		if runtime.GOOS == "windows" {
			content = "@echo v" + version + "\n"
		}
		if err := os.WriteFile(node, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	npmDir := filepath.Join(bin, "node_modules", "npm", "bin")
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(npmDir, "npm-cli.js"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	c, _ := Lookup("node")

	writeNode("22.18.0")
	s := StatusOf(c)
	if s.State != Missing || s.Found != "22.18.0" {
		t.Fatalf("node 22.18.0: %+v, want Missing", s)
	}
	for _, want := range []string{"22.18.0", nodeMinimumVersion, "HyperFrames " + hyperframesVersion, "facet install node", nodeVersion} {
		if !strings.Contains(s.Detail, want) {
			t.Errorf("rejection detail %q does not mention %q (recovery instructions)", s.Detail, want)
		}
	}
	plan, err := Plan([]string{"hyperframes"}, false)
	if err != nil {
		t.Fatal(err)
	}
	planned := false
	for _, p := range plan {
		if p.ID == "node" {
			planned = true
		}
	}
	if !planned {
		t.Fatalf("plan for hyperframes does not install Facet's node over the rejected system node: %v", plan)
	}

	writeNode(nodeMinimumVersion)
	if s := StatusOf(c); s.State != System || s.Found != nodeMinimumVersion {
		t.Fatalf("node at the floor %s: %+v, want System", nodeMinimumVersion, s)
	}
}

// `facet verify` fails while a required component is missing, and names
// what to install (F-C6-2).
func TestVerifyFailsWhenRequiredComponentsAreMissing(t *testing.T) {
	fakeRuntime(t)
	var out bytes.Buffer
	if code := Verify(&out); code == 0 {
		t.Fatalf("verify passed with nothing installed:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "facet install") {
		t.Fatalf("verify does not say how to install what is missing:\n%s", out.String())
	}
	for _, id := range []string{"ffmpeg", "node", "browser", "remotion", "hyperframes"} {
		if !strings.Contains(out.String(), id) {
			t.Errorf("verify does not report %s:\n%s", id, out.String())
		}
	}
}

func TestDependenciesNameTheirComponents(t *testing.T) {
	for dep, want := range map[string]string{"ffprobe": "ffmpeg", "node": "node", "remotion-composer": "remotion", "hyperframes": "hyperframes", "piper": "piper", "OPENAI_API_KEY": "", "gflow": ""} {
		if got := ForDependency(dep); got != want {
			t.Errorf("ForDependency(%q) = %q, want %q", dep, got, want)
		}
	}
	if got := strings.Join(Minimal([]string{"node", "ffmpeg", "remotion", "node"}), " "); got != "ffmpeg remotion" {
		t.Errorf("Minimal = %q", got)
	}
}

func TestFlagsMayFollowTheComponents(t *testing.T) {
	got := strings.Join(flagsFirst([]string{"browser", "--from", "C:/pins", "node", "--force", "--from=x", "--", "--odd"}, "from"), " ")
	if got != "--from C:/pins --force --from=x browser node --odd" {
		t.Fatalf("flagsFirst = %q", got)
	}
}

func TestCLI(t *testing.T) {
	fakeRuntime(t)
	var out, errOut bytes.Buffer
	if code := CLI([]string{"components", "--json"}, nil, &out, &errOut, "test"); code != 0 {
		t.Fatalf("components --json exited %d: %s", code, errOut.String())
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Components []Status `json:"components"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil || !env.OK || len(env.Result.Components) != len(All()) {
		t.Fatalf("components --json: %v\n%s", err, out.String())
	}
	out.Reset()
	if code := CLI([]string{"components"}, nil, &out, &errOut, "test"); code != 0 || !strings.Contains(out.String(), "facet install") {
		t.Fatalf("components did not say how to install what is missing:\n%s", out.String())
	}
	errOut.Reset()
	if code := CLI([]string{"install", "nonsense"}, nil, &out, &errOut, "test"); code == 0 || !strings.Contains(errOut.String(), "unknown component") {
		t.Fatalf("install nonsense: %d %s", code, errOut.String())
	}
	errOut.Reset()
	if code := CLI([]string{"setup"}, strings.NewReader(""), &out, &errOut, "test"); code == 0 || !strings.Contains(errOut.String(), "--yes") {
		t.Fatalf("setup without a terminal: %d %s", code, errOut.String())
	}
}

// The components hint names every missing component, including ffmpeg and
// the browser, which the short form used to drop (v0.0.3-uat caveat 4).
// What is missing depends on the machine — a runner with a system browser
// has no browser to install — so the expectation is built from the same
// Statuses the hint is built from, never from a fixed list. Both worlds
// are checked: no browser here, and a browser via CHROME_PATH.
func TestComponentsHintNamesEveryMissingComponent(t *testing.T) {
	fakeRuntime(t)
	check := func(t *testing.T) {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := CLI([]string{"components"}, nil, &out, &errOut, "test"); code != 0 {
			t.Fatalf("components exited %d: %s", code, errOut.String())
		}
		hint := out.String()
		var missing []string
		for _, s := range Statuses() {
			if s.State == Missing {
				missing = append(missing, s.ID)
			}
		}
		if len(missing) == 0 {
			t.Fatal("no component is missing in the test runtime")
		}
		var listed []string
		for _, line := range strings.Split(hint, "\n") {
			if rest, ok := strings.CutPrefix(line, "Install what is missing with: facet install "); ok {
				listed = strings.Fields(rest)
			}
		}
		if strings.Join(listed, " ") != strings.Join(missing, " ") {
			t.Errorf("components hint lists %v, want every missing component %v:\n%s", listed, missing, hint)
		}
		has := func(id string) bool {
			for _, listedID := range listed {
				if listedID == id {
					return true
				}
			}
			return false
		}
		// ffmpeg is missing in the test runtime (PATH holds nothing), and
		// the old short form dropped it: it must be named.
		if !has("ffmpeg") {
			t.Errorf("components hint does not name ffmpeg:\n%s", hint)
		}
		// Likewise the browser, when no browser resolves on this machine.
		if toolbox.BrowserExecutable() == "" && !has("browser") {
			t.Errorf("components hint does not name the browser:\n%s", hint)
		}
		for _, want := range []string{"facet setup", "facet install defaults"} {
			if !strings.Contains(hint, want) {
				t.Errorf("components hint does not contain %q:\n%s", want, hint)
			}
		}
	}
	check(t)
	chrome := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHROME_PATH", chrome)
	check(t)
}
