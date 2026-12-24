package recipes

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mockRegistry is a loopback registry: an index.json plus one archive per
// pack, built in memory. serveBad, when set, serves a corrupted archive
// for the named pack, so the pin no longer matches.
type mockRegistry struct {
	t            *testing.T
	index        Index
	archives     map[string][]byte
	archiveNames map[string]string
	serveBad     map[string]bool
}

func newMockRegistry(t *testing.T) *mockRegistry {
	t.Helper()
	m := &mockRegistry{t: t, archives: map[string][]byte{}, archiveNames: map[string]string{}, serveBad: map[string]bool{}}
	m.index = Index{SchemaVersion: 1, Packs: []Pack{
		{
			ID: "editorial-explainer", Version: "0.1.0", Title: "Editorial Explainer",
			Summary: "Step-pipeline decks and spatial-board maps.", License: "MIT",
			Recipes: []Summary{
				{ID: "step-pipeline", Pack: "editorial-explainer", Version: "0.1.0", Title: "Step Pipeline Deck", Summary: "A deck that walks through steps.", Contract: ContractRemotion, Entry: "src/index.tsx", Tags: []string{"explainer", "steps"}, Shapes: []string{"text_card"}, DefaultFPS: 30, License: "MIT", Preview: Preview{Kind: "image", URL: "https://example.test/preview/step-pipeline.png", Width: 640, Height: 360}},
				{ID: "rough-map", Pack: "editorial-explainer", Version: "0.1.0", Title: "Rough.js Map", Summary: "A hand-drawn spatial board map.", Contract: ContractCanvasFrame, Tags: []string{"explainer", "map"}, Shapes: []string{"image"}, DefaultFPS: 30, License: "MIT"},
			},
		},
		{
			ID: "launch-kinetic", Version: "0.2.0", Title: "Launch Kinetic",
			Summary: "Kinetic typography for launch reels.", License: "Apache-2.0",
			Recipes: []Summary{
				{ID: "kinetic-title", Pack: "launch-kinetic", Version: "0.2.0", Title: "Kinetic Title", Summary: "Big type that punches in.", Contract: ContractHyperFrames, Tags: []string{"kinetic", "title"}, Shapes: []string{"hero_title"}, DefaultFPS: 30, License: "Apache-2.0"},
			},
		},
		{
			// A tar.gz pack served behind a signed-URL query string: the
			// install must strip the query and keep the full .tar.gz suffix.
			ID: "art-motion", Version: "0.1.0", Title: "Art Motion",
			Summary: "Ink-on-paper walkers.", License: "MIT",
			Recipes: []Summary{
				{ID: "ink-walker", Pack: "art-motion", Version: "0.1.0", Title: "Ink Walker", Summary: "A walker drawn in ink.", Contract: ContractRemotion, Tags: []string{"art", "ink"}, Shapes: []string{"image"}, DefaultFPS: 30, License: "MIT"},
			},
		},
	}}
	for _, p := range m.index.Packs {
		if p.ID == "art-motion" {
			m.archives[p.ID] = m.buildTarArchive(p)
			m.archiveNames[p.ID] = p.ID + ".tar.gz"
			continue
		}
		m.archives[p.ID] = m.buildArchive(p)
		m.archiveNames[p.ID] = p.ID + ".zip"
	}
	return m
}

func (m *mockRegistry) buildArchive(p Pack) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, r := range p.Recipes {
		recipe := Recipe{
			SchemaVersion: 1, ID: r.ID, Pack: p.ID, Version: p.Version,
			Title: r.Title, Summary: r.Summary, Contract: r.Contract,
			Entry: "src/index.js", Tags: r.Tags, Shapes: r.Shapes,
			DefaultFPS: r.DefaultFPS, License: r.License, Preview: r.Preview,
			Attribution: "Test fixture",
		}
		data, err := json.MarshalIndent(recipe, "", "  ")
		if err != nil {
			m.t.Fatal(err)
		}
		fw, err := w.Create(r.ID + "/recipe.json")
		if err != nil {
			m.t.Fatal(err)
		}
		if _, err := fw.Write(data); err != nil {
			m.t.Fatal(err)
		}
		fw, err = w.Create(r.ID + "/src/index.js")
		if err != nil {
			m.t.Fatal(err)
		}
		if _, err := fw.Write([]byte("// " + r.ID + "\n")); err != nil {
			m.t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		m.t.Fatal(err)
	}
	return buf.Bytes()
}

// buildTarArchive builds the same pack layout as buildArchive, as a tar.gz.
func (m *mockRegistry) buildTarArchive(p Pack) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for _, r := range p.Recipes {
		recipe := Recipe{
			SchemaVersion: 1, ID: r.ID, Pack: p.ID, Version: p.Version,
			Title: r.Title, Summary: r.Summary, Contract: r.Contract,
			Entry: "src/index.js", Tags: r.Tags, Shapes: r.Shapes,
			DefaultFPS: r.DefaultFPS, License: r.License, Preview: r.Preview,
			Attribution: "Test fixture",
		}
		data, err := json.MarshalIndent(recipe, "", "  ")
		if err != nil {
			m.t.Fatal(err)
		}
		for _, file := range []struct {
			name string
			body []byte
		}{
			{r.ID + "/recipe.json", data},
			{r.ID + "/src/index.js", []byte("// " + r.ID + "\n")},
		} {
			if err := w.WriteHeader(&tar.Header{Name: file.name, Mode: 0o644, Size: int64(len(file.body))}); err != nil {
				m.t.Fatal(err)
			}
			if _, err := w.Write(file.body); err != nil {
				m.t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		m.t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		m.t.Fatal(err)
	}
	return buf.Bytes()
}

// finalize fills in archive URLs and pins after the server URL is known.
func (m *mockRegistry) finalize(serverURL string) {
	for i := range m.index.Packs {
		p := &m.index.Packs[i]
		p.ArchiveURL = serverURL + "/packs/" + m.archiveNames[p.ID]
		if p.ID == "art-motion" {
			// A signed-URL query string: the install must strip it.
			p.ArchiveURL += "?token=test-token"
		}
		sum := sha256.Sum256(m.archives[p.ID])
		p.SHA256 = hex.EncodeToString(sum[:])
		p.SizeBytes = int64(len(m.archives[p.ID]))
	}
}

func (m *mockRegistry) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/index.json":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m.index)
	case strings.HasPrefix(r.URL.Path, "/packs/"):
		name := strings.TrimPrefix(r.URL.Path, "/packs/")
		var archive []byte
		var ok bool
		for id, file := range m.archiveNames {
			if file == name {
				archive, ok = m.archives[id], true
				if m.serveBad[id] {
					archive = []byte("this is not the pinned archive")
				}
			}
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(archive)
	default:
		http.NotFound(w, r)
	}
}

func setupMock(t *testing.T) (*Client, *mockRegistry) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("FACET_HOME", home)
	m := newMockRegistry(t)
	server := httptest.NewServer(http.HandlerFunc(m.handler))
	t.Cleanup(server.Close)
	m.finalize(server.URL)
	client := &Client{RegistryURL: server.URL + "/index.json", Version: "test"}
	return client, m
}

func TestSearchFindsByTitleSummaryAndTag(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()

	found, err := client.Search(ctx, SearchOptions{Query: "kinetic"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "kinetic-title" {
		t.Fatalf("search kinetic = %v, want [kinetic-title]", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Query: "steps"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "step-pipeline" {
		t.Fatalf("search steps = %v, want [step-pipeline]", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Query: "explainer"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("search explainer = %v, want 2 recipes", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Tags: []string{"map"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "rough-map" {
		t.Fatalf("search tag map = %v, want [rough-map]", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Contract: ContractCanvasFrame})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "rough-map" {
		t.Fatalf("search contract canvas-frame = %v, want [rough-map]", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Query: "nothing matches this"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Fatalf("search no-match = %v, want none", ids(found))
	}
}

func TestSearchFindsKeywordsWhenPhraseIsAbsent(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()
	found, err := client.Search(ctx, SearchOptions{Query: "product launch kinetic title"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "kinetic-title" {
		t.Fatalf("keyword search = %v, want [kinetic-title]", ids(found))
	}
	found, err = client.Search(ctx, SearchOptions{Query: "product launch kinetic title", Contract: ContractCanvasFrame})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Fatalf("keyword search with canvas filter = %v, want none", ids(found))
	}
}

// A search matches the pack too: the pack id is what install takes, so
// searching for it must find its recipes instead of saying none match
// (F-D-2).
func TestSearchFindsByPackName(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()

	found, err := client.Search(ctx, SearchOptions{Query: "launch-kinetic"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "kinetic-title" {
		t.Fatalf("search launch-kinetic = %v, want [kinetic-title]", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Query: "launch reels"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "kinetic-title" {
		t.Fatalf("search launch reels = %v, want [kinetic-title]", ids(found))
	}

	found, err = client.Search(ctx, SearchOptions{Query: "editorial-explainer"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("search editorial-explainer = %v, want 2 recipes", ids(found))
	}
}

func ids(found []Summary) []string {
	var out []string
	for _, r := range found {
		out = append(out, r.ID)
	}
	return out
}

func TestDescribeRecipeAndPack(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()

	d, err := client.Describe(ctx, "step-pipeline")
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "recipe" || d.Recipe == nil || d.Recipe.Contract != ContractRemotion {
		t.Fatalf("describe step-pipeline = %+v, want a remotion recipe", d)
	}
	// The index summary carries the entry, so info reports it without an
	// install; the installed manifest stays the fallback.
	if d.Recipe.Entry != "src/index.tsx" {
		t.Fatalf("describe step-pipeline entry = %q, want src/index.tsx", d.Recipe.Entry)
	}
	if d.Pack.ID != "editorial-explainer" || d.Installed {
		t.Fatalf("describe step-pipeline pack = %s installed=%v, want editorial-explainer false", d.Pack.ID, d.Installed)
	}

	d, err = client.Describe(ctx, "launch-kinetic")
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "pack" || len(d.Recipes) != 1 || d.Recipes[0].ID != "kinetic-title" {
		t.Fatalf("describe launch-kinetic = %+v, want a pack with kinetic-title", d)
	}

	if _, err := client.Describe(ctx, "no-such-recipe"); err == nil {
		t.Fatal("describe of an unknown id succeeded")
	} else if _, ok := err.(*PackNotFound); !ok {
		t.Fatalf("describe unknown id: err = %v, want PackNotFound", err)
	}
}

func TestInstalledRecipeAfterUpgrade(t *testing.T) {
	t.Setenv("FACET_HOME", t.TempDir())
	installed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(pack, version string, at time.Time) string {
		t.Helper()
		dir := InstallDir(pack, version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeReceipt(dir, receipt{Pack: pack, Version: version, Recipes: []string{"quick-hook"}, InstalledAt: at}); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, "quick-hook")
	}
	add("launch", "0.2.2", installed)
	want := add("launch", "0.2.3", installed.Add(100*time.Millisecond))
	if got, err := InstalledDir("quick-hook"); err != nil || got != want {
		t.Fatalf("lookup after upgrade = %q, %v; want %q", got, err, want)
	}
	add("other-pack", "0.1.0", installed)
	if _, err := InstalledDir("quick-hook"); err == nil || !strings.Contains(err.Error(), "multiple packs") {
		t.Fatalf("duplicate recipe across packs = %v", err)
	}
}

func TestInstallVerifyAndRemove(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()

	res, err := client.Install(ctx, "editorial-explainer", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pack != "editorial-explainer" || res.Version != "0.1.0" || len(res.Recipes) != 2 {
		t.Fatalf("install = %+v, want editorial-explainer 0.1.0 with 2 recipes", res)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "step-pipeline", "recipe.json")); err != nil {
		t.Fatalf("installed recipe.json is missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "archive.zip")); err != nil {
		t.Fatalf("kept archive is missing: %v", err)
	}
	// The installed recipe.json is the full manifest, not the index summary.
	full, err := ReadInstalledRecipe(res.Dir, "rough-map")
	if err != nil {
		t.Fatal(err)
	}
	if full.Contract != ContractCanvasFrame || full.Entry != "src/index.js" || full.Attribution == "" {
		t.Fatalf("installed rough-map = %+v, want the full manifest", full)
	}

	// Installing again without --force reports already installed, and does
	// not touch the directory.
	again, err := client.Install(ctx, "editorial-explainer", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !again.AlreadyInstalled || again.Dir != res.Dir {
		t.Fatalf("second install = %+v, want already-installed at %s", again, res.Dir)
	}

	installed, err := ListInstalled()
	if err != nil {
		t.Fatal(err)
	}
	if len(installed) != 1 || installed[0].Pack != "editorial-explainer" {
		t.Fatalf("list installed = %+v, want [editorial-explainer]", installed)
	}

	if dir, err := InstalledDir("rough-map"); err != nil || dir != filepath.Join(res.Dir, "rough-map") {
		t.Fatalf("local recipe lookup = %q, %v", dir, err)
	}
	// Installed info works without a reachable registry.
	offline := Client{RegistryURL: "offline://no-registry"}
	d, err := offline.Describe(ctx, "step-pipeline")
	if err != nil {
		t.Fatal(err)
	}
	if !d.Installed || d.InstallDir != res.Dir || d.Recipe.Entry != "src/index.js" {
		t.Fatalf("describe after install = installed=%v dir=%q entry=%q", d.Installed, d.InstallDir, d.Recipe.Entry)
	}

	ver, err := Verify("editorial-explainer", "")
	if err != nil {
		t.Fatal(err)
	}
	if !ver.OK {
		t.Fatalf("verify = %+v, want ok", ver)
	}

	// Corrupting the kept archive must fail verify.
	archive := filepath.Join(res.Dir, "archive.zip")
	if err := os.WriteFile(archive, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	ver, err = Verify("editorial-explainer", "")
	if err != nil {
		t.Fatal(err)
	}
	if ver.OK || len(ver.Problems) == 0 {
		t.Fatalf("verify after tampering = %+v, want not ok", ver)
	}

	dir, err := Remove("editorial-explainer", "")
	if err != nil {
		t.Fatal(err)
	}
	if dir != res.Dir {
		t.Fatalf("remove = %q, want %q", dir, res.Dir)
	}
	if _, err := os.Stat(res.Dir); !os.IsNotExist(err) {
		t.Fatalf("install dir still exists after remove: %v", err)
	}
	if _, err := InstalledDir("rough-map"); err == nil {
		t.Fatal("removed recipe still resolves")
	}
	if _, err := Remove("editorial-explainer", ""); err == nil {
		t.Fatal("removing an uninstalled pack succeeded")
	}
	if _, err := Verify("editorial-explainer", ""); err == nil {
		t.Fatal("verifying an uninstalled pack succeeded")
	}
}

// TestInstallRejectsChecksumMismatch is the negative control: the registry
// pins one SHA-256 and the server answers with different bytes. Nothing may
// be installed.
func TestPackValidateRejectsTraversal(t *testing.T) {
	good := Pack{
		ID: "launch-kinetic", Version: "0.2.0", Title: "Launch Kinetic",
		Summary: "x", ArchiveURL: "https://example.test/pack.zip",
		SHA256: strings.Repeat("a", 64), SizeBytes: 10, License: "MIT",
		Recipes: []Summary{{ID: "kinetic-title", Contract: ContractHyperFrames}},
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("a good pack failed validation: %v", err)
	}
	bad := func(mut func(*Pack)) Pack {
		p := good
		mut(&p)
		return p
	}
	for name, p := range map[string]Pack{
		"pack id with a slash":     bad(func(p *Pack) { p.ID = "evil/pack" }),
		"pack id with a backslash": bad(func(p *Pack) { p.ID = `evil\pack` }),
		"pack id with ..":          bad(func(p *Pack) { p.ID = ".." }),
		"empty pack id":            bad(func(p *Pack) { p.ID = "" }),
		"version with a slash":     bad(func(p *Pack) { p.Version = "1.0/x" }),
		"version with ..":          bad(func(p *Pack) { p.Version = ".." }),
		"empty recipe id":          bad(func(p *Pack) { p.Recipes[0].ID = "" }),
		"recipe id with a slash":   bad(func(p *Pack) { p.Recipes[0].ID = "a/b" }),
		"recipe id with ..":        bad(func(p *Pack) { p.Recipes[0].ID = "../escape" }),
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%s: Validate passed, want rejection", name)
		}
	}
}

func TestArchiveFileNameStripsQuery(t *testing.T) {
	pack := &Pack{ID: "launch-kinetic", Version: "0.2.0"}
	for url, want := range map[string]string{
		"https://example.test/packs/launch-kinetic.zip?token=secret": "launch-kinetic.zip",
		"https://example.test/packs/art-motion.tar.gz?token=secret":  "art-motion.tar.gz",
		"https://example.test/packs/pack.zip":                        "pack.zip",
		"https://example.test/":                                      "launch-kinetic-0.2.0.zip",
		"::not a url::":                                              "launch-kinetic-0.2.0.zip",
	} {
		if got := archiveFileName(url, pack); got != want {
			t.Errorf("archiveFileName(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestKeptArchiveName(t *testing.T) {
	for in, want := range map[string]string{
		"/tmp/stage/launch-kinetic.zip": "archive.zip",
		"/tmp/stage/art-motion.tar.gz":  "archive.tar.gz",
		"/tmp/stage/pack.tgz":           "archive.tgz",
	} {
		if got := keptArchiveName(in); got != want {
			t.Errorf("keptArchiveName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestInstallTarGzPackBehindQueryURL installs the tar.gz pack whose archive
// URL carries a signed-URL query string: the download must strip the query
// and the kept archive must keep the full .tar.gz suffix.
func TestInstallTarGzPackBehindQueryURL(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()

	res, err := client.Install(ctx, "art-motion", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pack != "art-motion" || len(res.Recipes) != 1 || res.Recipes[0] != "ink-walker" {
		t.Fatalf("install = %+v, want art-motion with ink-walker", res)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "archive.tar.gz")); err != nil {
		t.Fatalf("kept archive is not archive.tar.gz: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "ink-walker", "recipe.json")); err != nil {
		t.Fatalf("installed recipe.json is missing: %v", err)
	}
	ver, err := Verify("art-motion", "")
	if err != nil {
		t.Fatal(err)
	}
	if !ver.OK {
		t.Fatalf("verify = %+v, want ok", ver)
	}
}

func TestInstallRejectsChecksumMismatch(t *testing.T) {
	client, m := setupMock(t)
	ctx := context.Background()
	m.serveBad["launch-kinetic"] = true

	_, err := client.Install(ctx, "launch-kinetic", InstallOptions{})
	if err == nil {
		t.Fatal("install with a mismatched archive succeeded")
	}
	if !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("install mismatch: err = %v, want a SHA-256 complaint", err)
	}
	installed, err := ListInstalled()
	if err != nil {
		t.Fatal(err)
	}
	if len(installed) != 0 {
		t.Fatalf("list installed = %+v, want none after a rejected install", installed)
	}
	if _, err := os.Stat(InstallDir("launch-kinetic", "0.2.0")); !os.IsNotExist(err) {
		t.Fatalf("install dir exists after a rejected install: %v", err)
	}
}

func TestInstallByRecipeIDAndVersion(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()

	// A recipe id installs the pack that carries it.
	res, err := client.Install(ctx, "kinetic-title", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pack != "launch-kinetic" || res.Version != "0.2.0" {
		t.Fatalf("install kinetic-title = %+v, want launch-kinetic 0.2.0", res)
	}

	// A wrong version is not found.
	if _, err := client.Install(ctx, "launch-kinetic", InstallOptions{Version: "9.9.9"}); err == nil {
		t.Fatal("install of a missing version succeeded")
	}
}

func TestInstallRejectsUnlistedRecipe(t *testing.T) {
	client, m := setupMock(t)
	ctx := context.Background()
	// Rebuild the launch-kinetic archive with an extra recipe the index
	// never lists: the pack must not install.
	pack := m.index.Packs[1]
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	fw, err := w.Create("kinetic-title/recipe.json")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(Recipe{SchemaVersion: 1, ID: "kinetic-title", Pack: pack.ID, Version: pack.Version, Title: "Kinetic Title", Summary: "x", Contract: ContractHyperFrames, Entry: "src/index.js", License: "Apache-2.0"})
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	fw, err = w.Create("sneaky/recipe.json")
	if err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(Recipe{SchemaVersion: 1, ID: "sneaky", Pack: pack.ID, Version: pack.Version, Title: "Sneaky", Summary: "x", Contract: ContractHyperFrames, Entry: "src/index.js", License: "MIT"})
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m.archives[pack.ID] = buf.Bytes()
	sum := sha256.Sum256(buf.Bytes())
	m.index.Packs[1].SHA256 = hex.EncodeToString(sum[:])
	m.index.Packs[1].SizeBytes = int64(len(buf.Bytes()))

	if _, err := client.Install(ctx, "launch-kinetic", InstallOptions{}); err == nil {
		t.Fatal("install of a pack with an unlisted recipe succeeded")
	} else if !strings.Contains(err.Error(), "does not list") {
		t.Fatalf("install unlisted recipe: err = %v", err)
	}
}

func TestRegistryURLResolution(t *testing.T) {
	if got := RegistryURL("https://example.test/index.json"); got != "https://example.test/index.json" {
		t.Fatalf("flag URL = %q", got)
	}
	t.Setenv("FACET_RECIPES_REGISTRY_URL", "https://env.test/index.json")
	if got := RegistryURL(""); got != "https://env.test/index.json" {
		t.Fatalf("env URL = %q", got)
	}
	if got := RegistryURL("https://flag.test/index.json"); got != "https://flag.test/index.json" {
		t.Fatalf("flag over env = %q", got)
	}
	t.Setenv("FACET_RECIPES_REGISTRY_URL", "")
	if got := RegistryURL(""); got != DefaultRegistryURL {
		t.Fatalf("default URL = %q", got)
	}
}

func TestCLIEndToEndAgainstMockRegistry(t *testing.T) {
	client, _ := setupMock(t)
	ctx := context.Background()
	var stdout, stderr bytes.Buffer

	// list is empty before any install.
	if code := listCLI(nil, false, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "No recipe packs") {
		t.Fatalf("list empty: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()

	// search prints a clean table and nothing on stderr.
	if code := searchCLI(ctx, client, []string{"kinetic"}, "", "", 0, false, &stdout, &stderr); code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "kinetic-title") {
		t.Fatalf("search: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()

	// info as JSON parses and names the recipe.
	if code := infoCLI(ctx, client, []string{"step-pipeline"}, true, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("info --json: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("info --json is not JSON: %v\n%s", err, stdout.String())
	}
	if envelope["ok"] != true || envelope["operation"] != "recipes_info" {
		t.Fatalf("info --json envelope = %v", envelope)
	}
	stdout.Reset()

	// install, verify and remove through the CLI functions.
	if code := installCLI(ctx, client, []string{"launch-kinetic"}, "", false, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("install: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := verifyCLI([]string{"launch-kinetic"}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("verify: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := removeCLI([]string{"launch-kinetic"}, &stdout, &stderr); code != 0 {
		t.Fatalf("remove: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
