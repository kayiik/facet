package recipes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/kayiik/facet/internal/facethome"
)

// DefaultRegistryURL is the recipe index used unless the caller selects a mirror.
const DefaultRegistryURL = "https://raw.githubusercontent.com/kayiik/facet-recipes/main/index.json"

// EnvRegistryURL names the environment variable that moves the registry.
const EnvRegistryURL = "FACET_RECIPES_REGISTRY_URL"

// RegistryURL resolves the index URL: a flag wins over the environment,
// which wins over the default.
func RegistryURL(flag string) string {
	if strings.TrimSpace(flag) != "" {
		return strings.TrimSpace(flag)
	}
	if env := strings.TrimSpace(os.Getenv(EnvRegistryURL)); env != "" {
		return env
	}
	return DefaultRegistryURL
}

// client fetches the registry; tests point it at a local server through
// Client.HTTP.
var httpClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	TLSHandshakeTimeout:   30 * time.Second,
	ResponseHeaderTimeout: time.Minute,
}}

// Client reads the recipe registry.
type Client struct {
	// RegistryURL is the index.json URL. Empty means the default.
	RegistryURL string
	// HTTP fetches the index and archives. Nil means the shared client.
	HTTP *http.Client
	// Version is this facet's version, sent with downloads.
	Version string
}

func (c *Client) url() string {
	if c == nil || strings.TrimSpace(c.RegistryURL) == "" {
		return RegistryURL("")
	}
	return strings.TrimSpace(c.RegistryURL)
}

func (c *Client) http() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return httpClient
}

func (c *Client) userAgent() string {
	if c != nil && c.Version != "" {
		return "facet/" + c.Version
	}
	return "facet"
}

// FetchIndex downloads and validates the registry index.
func (c *Client) FetchIndex(ctx context.Context) (*Index, error) {
	url := c.url()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch registry index %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch registry index %s: %s", url, resp.Status)
	}
	var ix Index
	if err := json.NewDecoder(resp.Body).Decode(&ix); err != nil {
		return nil, fmt.Errorf("registry index %s is not valid JSON: %w", url, err)
	}
	if err := ix.Validate(); err != nil {
		return nil, fmt.Errorf("registry index %s: %w", url, err)
	}
	return &ix, nil
}

// SearchOptions narrow a search.
type SearchOptions struct {
	// Query matches id, title, summary and tags (case-insensitive substring),
	// and the pack's id, title and summary too. If a multi-word query has no
	// phrase matches, rank recipes by the keywords that match their metadata.
	Query string
	// Contract, when set, keeps only recipes on that runtime.
	Contract Contract
	// Tags, when set, keeps only recipes carrying every tag.
	Tags []string
	// Limit caps the results; 0 means 10, over 50 means 50.
	Limit int
}

// Search returns the registry's recipe summaries matching opts, best match
// first: an id or title match outranks a summary or tag match. Multi-word
// queries with no phrase matches fall back to individual keywords.
func (c *Client) Search(ctx context.Context, opts SearchOptions) ([]Summary, error) {
	ix, err := c.FetchIndex(ctx)
	if err != nil {
		return nil, err
	}
	query := strings.ToLower(strings.TrimSpace(opts.Query))
	tags := lowerAll(opts.Tags)
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	type scored struct {
		Summary
		score int
	}
	terms := recipeSearchWords(query)
	var found, fallback []scored
	for _, p := range ix.Packs {
		for _, r := range p.Recipes {
			if opts.Contract != "" && r.Contract != opts.Contract {
				continue
			}
			if !hasAllTags(lowerAll(r.Tags), tags) {
				continue
			}
			score := 0
			switch {
			case query == "":
				score = 1
			case strings.Contains(strings.ToLower(r.ID), query):
				score = 4
			case strings.Contains(strings.ToLower(r.Title), query):
				score = 3
			case strings.Contains(strings.ToLower(p.ID), query):
				score = 3
			case strings.Contains(strings.ToLower(p.Title), query):
				score = 3
			case strings.Contains(strings.ToLower(r.Summary), query):
				score = 2
			case strings.Contains(strings.ToLower(p.Summary), query):
				score = 2
			case containsFold(r.Tags, query):
				score = 2
			}
			r.Pack, r.Version = p.ID, p.Version
			if r.License == "" {
				r.License = p.License
			}
			if score > 0 {
				found = append(found, scored{r, score})
			} else if len(terms) > 1 {
				// Rank recipe-specific matches ahead of pack-only matches.
				recipeWords := recipeSearchWords(strings.Join(append([]string{r.ID, r.Title, r.Summary}, r.Tags...), " "))
				packWords := recipeSearchWords(p.ID + " " + p.Title + " " + p.Summary)
				for _, term := range terms {
					if slices.Contains(recipeWords, term) {
						score += 2
					} else if slices.Contains(packWords, term) {
						score++
					}
				}
				if score > 0 {
					fallback = append(fallback, scored{r, score})
				}
			}
		}
	}
	if len(found) == 0 {
		found = fallback
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].ID < found[j].ID
	})
	if len(found) > limit {
		found = found[:limit]
	}
	out := make([]Summary, len(found))
	for i, f := range found {
		out[i] = f.Summary
	}
	return out, nil
}

func recipeSearchWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

// Detail is what `info` and recipe_describe report: a recipe with the pack
// that carries it, or a pack with the recipes inside it.
type Detail struct {
	// Kind is "recipe" or "pack".
	Kind string `json:"kind"`
	// Recipe fields, present when Kind is "recipe".
	Recipe *Recipe `json:"recipe,omitempty"`
	// Pack fields, present for both kinds: the pack that carries the recipe,
	// or the pack itself when Kind is "pack".
	Pack       Pack      `json:"pack"`
	Installed  bool      `json:"installed"`
	InstallDir string    `json:"install_dir,omitempty"`
	Recipes    []Summary `json:"recipes,omitempty"`
}

// Describe prefers the manifest that will actually render, even offline.
// Use Search for catalogue versions and FindPack for installation.
func (c *Client) Describe(ctx context.Context, id string) (*Detail, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("a recipe or pack id is required")
	}
	local, err := installedRecipe(id)
	if err != nil {
		return nil, err
	}
	if local != nil {
		r, err := ReadInstalledRecipe(local.Dir, id)
		if err != nil {
			return nil, err
		}
		p := Pack{ID: local.Pack, Version: local.Version, License: r.License,
			SizeBytes: local.SizeBytes, SHA256: local.SHA256, ArchiveURL: local.ArchiveURL}
		return &Detail{Kind: "recipe", Recipe: r, Pack: p, Installed: true, InstallDir: local.Dir}, nil
	}
	ix, err := c.FetchIndex(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ix.Packs {
		if p.ID == id {
			d := &Detail{Kind: "pack", Pack: p, Recipes: p.Recipes}
			d.Installed, d.InstallDir = c.installed(p.ID, p.Version)
			return d, nil
		}
		for _, r := range p.Recipes {
			if r.ID == id {
				d := &Detail{Kind: "recipe", Pack: p}
				d.Installed, d.InstallDir = c.installed(p.ID, p.Version)
				d.Recipe = &Recipe{
					SchemaVersion: CurrentSchemaVersion, ID: r.ID, Pack: p.ID, Version: p.Version,
					Title: r.Title, Summary: r.Summary, Contract: r.Contract,
					Entry: r.Entry,
					Tags:  r.Tags, Shapes: r.Shapes, DefaultFPS: r.DefaultFPS,
					License: r.License, Preview: r.Preview,
				}
				return d, nil
			}
		}
	}
	return nil, &PackNotFound{ID: id}
}

// FindPack resolves a pack id, or a recipe id to the pack that carries it,
// and the pack version wanted ("" means the latest the index lists).
func (c *Client) FindPack(ctx context.Context, id, version string) (*Pack, error) {
	ix, err := c.FetchIndex(ctx)
	if err != nil {
		return nil, err
	}
	var latest *Pack
	for i := range ix.Packs {
		p := &ix.Packs[i]
		if p.ID == id || hasRecipe(p, id) {
			if version == "" {
				// The index lists packs newest first; keep the first match.
				if latest == nil {
					latest = p
				}
				continue
			}
			if p.Version == version {
				return p, nil
			}
		}
	}
	if version == "" && latest != nil {
		return latest, nil
	}
	return nil, &PackNotFound{ID: id}
}

func hasRecipe(p *Pack, id string) bool {
	for _, r := range p.Recipes {
		if r.ID == id {
			return true
		}
	}
	return false
}

// Dir is where recipe packs are installed for the current user:
// ~/.facet/recipes (FACET_HOME moves it).
func Dir() string {
	home := facethome.Dir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, "recipes")
}

// InstalledPack is one pack on disk, from its receipt.
type InstalledPack struct {
	Pack        string   `json:"pack"`
	Version     string   `json:"version"`
	SHA256      string   `json:"sha256"`
	ArchiveURL  string   `json:"archive_url"`
	SizeBytes   int64    `json:"size_bytes"`
	InstalledAt string   `json:"installed_at"`
	Recipes     []string `json:"recipes"`
	Dir         string   `json:"dir"`

	installedAt time.Time
}

// ListInstalled returns every installed pack, newest install first.
func ListInstalled() ([]InstalledPack, error) {
	dir := Dir()
	if dir == "" {
		return nil, fmt.Errorf("cannot locate Facet's home folder")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []InstalledPack{}, nil
		}
		return nil, err
	}
	var out []InstalledPack
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		r, ok := readReceipt(filepath.Join(dir, e.Name()))
		if !ok {
			continue
		}
		out = append(out, InstalledPack{
			Pack: r.Pack, Version: r.Version, SHA256: r.SHA256, ArchiveURL: r.ArchiveURL,
			SizeBytes: r.SizeBytes, InstalledAt: r.InstalledAt.Format(time.RFC3339),
			Recipes: r.Recipes, Dir: filepath.Join(dir, e.Name()), installedAt: r.InstalledAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].installedAt.After(out[j].installedAt) })
	return out, nil
}

// installedRecipe shares lookup between discovery and rendering. Within one
// pack, the most recent install wins. Different packs must not share an ID.
func installedRecipe(id string) (*InstalledPack, error) {
	if !plainName(id) || !filepath.IsLocal(id) || id == "." {
		return nil, fmt.Errorf("expected a recipe ID, not a path")
	}
	packs, err := ListInstalled()
	if err != nil {
		return nil, err
	}
	var match *InstalledPack
	for i := range packs {
		if !slices.Contains(packs[i].Recipes, id) {
			continue
		}
		if match == nil {
			match = &packs[i]
		} else if match.Pack != packs[i].Pack {
			return nil, fmt.Errorf("recipe %q occurs in multiple packs: choose a recipe_dir from facet recipes list --json", id)
		}
	}
	return match, nil
}

// InstalledDir resolves an installed recipe without a network request.
func InstalledDir(id string) (string, error) {
	pack, err := installedRecipe(id)
	if err != nil {
		return "", err
	}
	if pack == nil {
		return "", fmt.Errorf("recipe %q is not installed: use facet recipes install first", id)
	}
	return filepath.Join(pack.Dir, id), nil
}

// installed reports whether pack@version is installed, and where.
func (c *Client) installed(pack, version string) (bool, string) {
	dir := InstallDir(pack, version)
	if dir == "" {
		return false, ""
	}
	if _, ok := readReceipt(dir); ok {
		return true, dir
	}
	return false, ""
}

// InstallDir is the folder pack@version installs into.
func InstallDir(pack, version string) string {
	dir := Dir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, pack+"@"+version)
}

// ReadInstalledRecipe reads an installed pack's recipe.json for id.
func ReadInstalledRecipe(installDir, id string) (*Recipe, error) {
	data, err := os.ReadFile(filepath.Join(installDir, id, "recipe.json"))
	if err != nil {
		return nil, err
	}
	var r Recipe
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("installed recipe %s: %w", id, err)
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

func lowerAll(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func hasAllTags(have, want []string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			if h == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func containsFold(values []string, query string) bool {
	for _, v := range values {
		if strings.Contains(strings.ToLower(v), query) {
			return true
		}
	}
	return false
}
