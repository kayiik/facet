package recipes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// receipt records what `facet recipes install` put in a pack's folder; only
// a folder with one is verified or removed.
type receipt struct {
	Pack        string    `json:"pack"`
	Version     string    `json:"version"`
	SHA256      string    `json:"sha256"`
	ArchiveURL  string    `json:"archive_url"`
	SizeBytes   int64     `json:"size_bytes"`
	Archive     string    `json:"archive"`
	Recipes     []string  `json:"recipes"`
	InstalledAt time.Time `json:"installed_at"`
}

const receiptName = ".facet-recipe.json"

func readReceipt(dir string) (receipt, bool) {
	var r receipt
	data, err := os.ReadFile(filepath.Join(dir, receiptName))
	if err != nil || json.Unmarshal(data, &r) != nil || r.Pack == "" {
		return receipt{}, false
	}
	return r, true
}

func writeReceipt(dir string, r receipt) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, receiptName), append(data, '\n'), 0o644)
}

// InstallOptions say how to install a pack.
type InstallOptions struct {
	// Version pins the pack version; "" takes the latest the index lists.
	Version string
	// Force reinstalls a pack that is already installed.
	Force bool
	// Log receives progress for people; nil discards it.
	Log io.Writer
}

func (o InstallOptions) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, format+"\n", args...)
	}
}

// InstallResult is what an install reports.
type InstallResult struct {
	Pack             string   `json:"pack"`
	Version          string   `json:"version"`
	Installed        bool     `json:"installed"`
	AlreadyInstalled bool     `json:"already_installed"`
	Dir              string   `json:"dir"`
	Recipes          []string `json:"recipes"`
	SHA256           string   `json:"sha256"`
}

// Install downloads a pack, verifies it against its pinned SHA-256, unpacks
// it under ~/.facet/recipes/<pack>@<version>/, and runs npm ci with Facet's
// installed Node when the pack ships a package.json. A checksum mismatch, a
// bad recipe.json, or a failed npm install installs nothing.
func (c *Client) Install(ctx context.Context, id string, opts InstallOptions) (*InstallResult, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("a pack or recipe id is required")
	}
	pack, err := c.FindPack(ctx, id, opts.Version)
	if err != nil {
		return nil, err
	}
	dir := InstallDir(pack.ID, pack.Version)
	if dir == "" {
		return nil, errors.New("cannot locate Facet's home folder")
	}
	if r, ok := readReceipt(dir); ok && !opts.Force {
		return &InstallResult{
			Pack: pack.ID, Version: pack.Version, Installed: true,
			AlreadyInstalled: true, Dir: dir, Recipes: r.Recipes, SHA256: r.SHA256,
		}, nil
	}
	root := Dir()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(root, ".install-"+pack.ID+"-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	tree := filepath.Join(stage, "tree")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		return nil, err
	}
	opts.logf("Installing %s %s from the recipe marketplace", pack.ID, pack.Version)
	archive, err := c.downloadVerified(ctx, pack, stage)
	if err != nil {
		return nil, err
	}
	if err := unpack(archive, tree); err != nil {
		return nil, err
	}
	recipes, err := validatePackTree(tree, pack)
	if err != nil {
		return nil, err
	}
	if err := npmInstall(ctx, tree, opts); err != nil {
		return nil, err
	}
	// Keep the verified archive beside the unpacked files, so verify can
	// re-check the install against its pin without downloading again. The
	// kept name preserves the archive's full suffix: ".tar.gz" is not an
	// extension filepath.Ext understands.
	archiveName := keptArchiveName(archive)
	if err := os.Rename(archive, filepath.Join(tree, archiveName)); err != nil {
		return nil, err
	}
	r := receipt{
		Pack: pack.ID, Version: pack.Version, SHA256: pack.SHA256,
		ArchiveURL: pack.ArchiveURL, SizeBytes: pack.SizeBytes,
		Archive: archiveName, Recipes: recipes, InstalledAt: time.Now().UTC(),
	}
	if err := writeReceipt(tree, r); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(dir); err == nil {
		old := filepath.Join(stage, "previous")
		if err := os.Rename(dir, old); err != nil {
			return nil, fmt.Errorf("cannot move the previous %s aside (is a program using it?): %w", pack.ID, err)
		}
		if err := os.Rename(tree, dir); err != nil {
			_ = os.Rename(old, dir)
			return nil, err
		}
	} else if err := os.Rename(tree, dir); err != nil {
		return nil, err
	}
	opts.logf("  %s %s is installed at %s", pack.ID, pack.Version, dir)
	return &InstallResult{
		Pack: pack.ID, Version: pack.Version, Installed: true,
		Dir: dir, Recipes: recipes, SHA256: pack.SHA256,
	}, nil
}

// validatePackTree checks every recipe.json the pack claims, and that the
// archive holds no recipe the index does not list.
func validatePackTree(tree string, pack *Pack) ([]string, error) {
	want := map[string]bool{}
	for _, r := range pack.Recipes {
		want[r.ID] = true
	}
	var found []string
	for _, r := range pack.Recipes {
		data, err := os.ReadFile(filepath.Join(tree, r.ID, "recipe.json"))
		if err != nil {
			return nil, fmt.Errorf("pack %s %s has no recipe.json for %q", pack.ID, pack.Version, r.ID)
		}
		var recipe Recipe
		if err := json.Unmarshal(data, &recipe); err != nil {
			return nil, fmt.Errorf("pack %s %s recipe %q: invalid recipe.json: %w", pack.ID, pack.Version, r.ID, err)
		}
		if err := recipe.Validate(); err != nil {
			return nil, fmt.Errorf("pack %s %s: %w", pack.ID, pack.Version, err)
		}
		if recipe.Pack != pack.ID || recipe.Version != pack.Version || recipe.ID != r.ID {
			return nil, fmt.Errorf("pack %s %s recipe %q disagrees with the registry (pack %q version %q id %q)", pack.ID, pack.Version, r.ID, recipe.Pack, recipe.Version, recipe.ID)
		}
		found = append(found, r.ID)
	}
	// A recipe.json the index never listed is still a recipe the pack ships,
	// so it must be valid too — but it does not join the pack's recipe list.
	entries, err := os.ReadDir(tree)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || want[e.Name()] {
			continue
		}
		if _, err := os.Stat(filepath.Join(tree, e.Name(), "recipe.json")); err == nil {
			return nil, fmt.Errorf("pack %s %s ships recipe %q, which the registry index does not list", pack.ID, pack.Version, e.Name())
		}
	}
	return found, nil
}

// keptArchiveName is the name the verified archive is kept under in the
// install dir. A ".tar.gz" archive keeps its full suffix, so verify and
// unpack can still tell it from a zip.
func keptArchiveName(downloaded string) string {
	if strings.HasSuffix(downloaded, ".tar.gz") {
		return "archive.tar.gz"
	}
	if strings.HasSuffix(downloaded, ".tgz") {
		return "archive.tgz"
	}
	return "archive" + filepath.Ext(downloaded)
}

// archiveFileName is the local filename for pack's archive. The URL's path
// is used, not the raw URL: a signed release or CDN URL carries a query
// string (…/pack.zip?token=…), and the query is not part of the filename —
// leaving it in would make unpack reject the archive's extension.
func archiveFileName(archiveURL string, pack *Pack) string {
	fallback := pack.ID + "-" + pack.Version + ".zip"
	if u, err := url.Parse(archiveURL); err == nil {
		if name := path.Base(u.Path); name != "" && name != "." && name != "/" {
			return name
		}
	}
	return fallback
}

// downloadVerified fetches pack's archive into dir and returns its path once
// its SHA-256 matches the pin. A mismatch deletes the file and installs
// nothing.
func (c *Client) downloadVerified(ctx context.Context, pack *Pack, dir string) (string, error) {
	name := archiveFileName(pack.ArchiveURL, pack)
	dest := filepath.Join(dir, name)
	var last error
	for attempt := 1; attempt <= 3; attempt++ {
		last = c.downloadOnce(ctx, pack, dest)
		if last == nil {
			return dest, nil
		}
		if errors.Is(last, ErrChecksumMismatch) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(attempt) * 2 * time.Second):
		}
	}
	return "", last
}

func (c *Client) downloadOnce(ctx context.Context, pack *Pack, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pack.ArchiveURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", pack.ArchiveURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", pack.ArchiveURL, resp.Status)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hash), resp.Body); err != nil {
		out.Close()
		return fmt.Errorf("download %s: %w", pack.ArchiveURL, err)
	}
	if err := out.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, pack.SHA256) {
		os.Remove(dest)
		return fmt.Errorf("%w: pack %s %s (got %s, want %s)", ErrChecksumMismatch, pack.ID, pack.Version, got, pack.SHA256)
	}
	return nil
}

// npmInstall runs `npm ci` in tree when the pack ships a package.json, with
// Facet's installed Node. A pack without one needs no npm step.
func npmInstall(ctx context.Context, tree string, opts InstallOptions) error {
	if _, err := os.Stat(filepath.Join(tree, "package.json")); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	node, npm, err := nodeAndNPM()
	if err != nil {
		return err
	}
	opts.logf("  Installing the pack's npm packages with Node.js (npm ci)")
	cmd := exec.CommandContext(ctx, node, npm, "ci", "--no-audit", "--no-fund", "--loglevel=error")
	cmd.Dir = tree
	env := append(withPath(os.Environ(), filepath.Dir(node)), "npm_config_update_notifier=false")
	if os.Getenv("ONNXRUNTIME_NODE_INSTALL_CUDA") == "" {
		env = append(env, "ONNXRUNTIME_NODE_INSTALL_CUDA=skip")
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("npm ci failed: %v\n%s", err, tail(string(out), 40))
	}
	return nil
}

// nodeAndNPM returns the node a pack's packages install with, and npm's own
// script beside it.
//
// It resolves node exactly as the toolbox does (internal/toolbox/binaries.go
// is the authority): the runtime's private copy first —
// <runtime>/dependencies/node/bin/node beside this facet executable — then
// PATH. The recipes package cannot import the toolbox for it, because the
// toolbox imports this package for the recipe tools.
func nodeAndNPM() (string, string, error) {
	node, err := resolveNode()
	if err != nil {
		return "", "", errors.New("Node.js is missing; install the node component first (facet install node)")
	}
	var candidates []string
	for _, n := range []string{node, evalSymlinks(node)} {
		dir := filepath.Dir(n)
		candidates = append(candidates,
			filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js"),
			filepath.Join(filepath.Dir(dir), "lib", "node_modules", "npm", "bin", "npm-cli.js"))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.Mode().IsRegular() {
			return node, c, nil
		}
	}
	return "", "", fmt.Errorf("npm is not beside %s; reinstall Node.js with npm, or install Facet's node component", node)
}

// resolveNode finds node: the runtime's private copy, else PATH.
func resolveNode() (string, error) {
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		root := filepath.Dir(filepath.Dir(exe))
		name := "node"
		if runtime.GOOS == "windows" {
			name = "node.exe"
		}
		candidate := filepath.Join(root, "dependencies", "node", "bin", name)
		if runtime.GOOS == "windows" {
			candidate = filepath.Join(root, "dependencies", "node", name)
		}
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			if runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0 {
				return candidate, nil
			}
		}
	}
	return exec.LookPath("node")
}

func evalSymlinks(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func withPath(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	path := ""
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		if strings.EqualFold(key, "PATH") {
			path = value
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PATH="+dir+string(os.PathListSeparator)+path)
}

func tail(text string, lines int) string {
	all := strings.Split(strings.TrimSpace(text), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}

// VerifyResult is what a verify reports.
type VerifyResult struct {
	Pack     string   `json:"pack"`
	Version  string   `json:"version"`
	OK       bool     `json:"ok"`
	Dir      string   `json:"dir"`
	Checks   []string `json:"checks"`
	Problems []string `json:"problems,omitempty"`
}

// Verify re-checks an installed pack: its receipt, its kept archive against
// the pinned SHA-256, and every recipe.json it ships.
func Verify(pack, version string) (*VerifyResult, error) {
	installed, err := ListInstalled()
	if err != nil {
		return nil, err
	}
	var found *InstalledPack
	for i := range installed {
		if installed[i].Pack == pack && (version == "" || installed[i].Version == version) {
			found = &installed[i]
			break
		}
	}
	if found == nil {
		return nil, &PackNotFound{ID: pack}
	}
	res := &VerifyResult{Pack: found.Pack, Version: found.Version, Dir: found.Dir, OK: true}
	r, ok := readReceipt(found.Dir)
	if !ok {
		res.Problems = append(res.Problems, "no receipt (.facet-recipe.json)")
		res.OK = false
		return res, nil
	}
	res.Checks = append(res.Checks, "receipt present")
	archive := filepath.Join(found.Dir, r.Archive)
	f, err := os.Open(archive)
	if err != nil {
		res.Problems = append(res.Problems, "kept archive is missing: "+r.Archive)
		res.OK = false
		return res, nil
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		f.Close()
		return nil, err
	}
	f.Close()
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, r.SHA256) {
		res.Problems = append(res.Problems, fmt.Sprintf("archive SHA-256 mismatch (got %s, want %s)", got, r.SHA256))
		res.OK = false
	} else {
		res.Checks = append(res.Checks, "archive SHA-256 matches the pin")
	}
	for _, id := range r.Recipes {
		if _, err := ReadInstalledRecipe(found.Dir, id); err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("recipe %s: %v", id, err))
			res.OK = false
		} else {
			res.Checks = append(res.Checks, "recipe "+id+" parses")
		}
	}
	return res, nil
}

// Remove deletes an installed pack. A folder Facet did not install is left
// alone.
func Remove(pack, version string) (string, error) {
	installed, err := ListInstalled()
	if err != nil {
		return "", err
	}
	var found *InstalledPack
	for i := range installed {
		if installed[i].Pack == pack && (version == "" || installed[i].Version == version) {
			found = &installed[i]
			break
		}
	}
	if found == nil {
		return "", &PackNotFound{ID: pack}
	}
	dir := found.Dir
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return "", fmt.Errorf("%s is a link; Facet leaves it alone", dir)
	}
	if _, ok := readReceipt(dir); !ok {
		return "", fmt.Errorf("%s was not installed by facet recipes install; Facet leaves it alone", dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return dir, nil
}
