// Package recipes is the Recipe Marketplace client: it searches, describes
// and installs curated motion recipe packs from the kayiik/facet-recipes
// registry, on demand, so a coding agent never has to hold 200 recipes in
// prompt context.
//
// A pack is a SHA-256-pinned archive (zip or tar.gz) listed in the registry's
// index.json. Installing one verifies the archive against its pin before
// anything is unpacked, keeps the verified archive beside the unpacked files
// so `facet recipes verify` can re-check it, and runs `npm ci` with Facet's
// installed Node when the pack ships a package.json. Installs live under
// ~/.facet/recipes/<pack>@<version>/, each with a receipt only Facet wrote.
package recipes

import (
	"errors"
	"fmt"
	"strings"
)

// Contract is the deterministic JS runtime a recipe runs on.
type Contract string

const (
	// ContractRemotion is a React/TSX composition driven by useCurrentFrame().
	ContractRemotion Contract = "remotion"
	// ContractHyperFrames is HTML + locally installed GSAP timelines.
	ContractHyperFrames Contract = "hyperframes"
	// ContractCanvasFrame is pure JS/TS renderFrame(ctx, state), captured
	// through stopped-clock Chromium CDP.
	ContractCanvasFrame Contract = "canvas-frame"
)

// Contracts lists every contract a recipe may declare.
func Contracts() []Contract {
	return []Contract{ContractRemotion, ContractHyperFrames, ContractCanvasFrame}
}

func (c Contract) valid() bool {
	switch c {
	case ContractRemotion, ContractHyperFrames, ContractCanvasFrame:
		return true
	}
	return false
}

// CurrentSchemaVersion is the only recipe.json / index.json schema this
// client understands.
const CurrentSchemaVersion = 1

// Preview describes a recipe's preview: a still, a clip, or a strip an agent
// can look at before installing.
type Preview struct {
	// Kind is "image", "video" or "strip".
	Kind string `json:"kind,omitempty"`
	// URL is where the preview lives; it is fetched only when asked for.
	URL    string `json:"url,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// Recipe is one recipe.json: the full manifest a pack archive carries for
// each recipe it contains.
type Recipe struct {
	SchemaVersion int               `json:"schema_version"`
	ID            string            `json:"id"`
	Pack          string            `json:"pack"`
	Version       string            `json:"version"`
	Title         string            `json:"title"`
	Summary       string            `json:"summary"`
	Contract      Contract          `json:"contract"`
	Entry         string            `json:"entry"`
	Tags          []string          `json:"tags,omitempty"`
	Shapes        []string          `json:"shapes,omitempty"`
	DefaultFPS    int               `json:"default_fps,omitempty"`
	Deps          map[string]string `json:"deps,omitempty"`
	PropsSchema   map[string]any    `json:"props_schema,omitempty"`
	Preview       Preview           `json:"preview,omitempty"`
	License       string            `json:"license"`
	Attribution   string            `json:"attribution,omitempty"`
}

// Validate reports what a recipe.json is missing or gets wrong. A pack whose
// recipe fails this never installs.
func (r Recipe) Validate() error {
	var missing []string
	for name, value := range map[string]string{
		"id": r.ID, "pack": r.Pack, "version": r.Version,
		"title": r.Title, "summary": r.Summary, "entry": r.Entry, "license": r.License,
	} {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("recipe %q is missing %s", r.ID, strings.Join(missing, ", "))
	}
	if r.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("recipe %q has schema_version %d, want %d", r.ID, r.SchemaVersion, CurrentSchemaVersion)
	}
	if !r.Contract.valid() {
		return fmt.Errorf("recipe %q has contract %q, want one of remotion, hyperframes, canvas-frame", r.ID, r.Contract)
	}
	if !plainName(r.ID) {
		return fmt.Errorf("recipe %q has an id that is not a plain name", r.ID)
	}
	return nil
}

// Summary is the compact recipe record the registry index carries: enough to
// search and choose without downloading a pack. Entry is the manifest entry
// the recipe renders from, when the index carries it; recipes info falls
// back to the installed recipe.json when it does not.
type Summary struct {
	ID         string   `json:"id"`
	Pack       string   `json:"pack"`
	Version    string   `json:"version"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Contract   Contract `json:"contract"`
	Entry      string   `json:"entry,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Shapes     []string `json:"shapes,omitempty"`
	DefaultFPS int      `json:"default_fps,omitempty"`
	License    string   `json:"license"`
	Preview    Preview  `json:"preview,omitempty"`
}

// Pack is one entry of the registry index: a pinned archive and the compact
// summaries of the recipes inside it.
type Pack struct {
	ID         string    `json:"id"`
	Version    string    `json:"version"`
	Title      string    `json:"title"`
	Summary    string    `json:"summary"`
	ArchiveURL string    `json:"archive_url"`
	SHA256     string    `json:"sha256"`
	SizeBytes  int64     `json:"size_bytes"`
	License    string    `json:"license"`
	Recipes    []Summary `json:"recipes"`
}

// Validate reports what a registry pack entry is missing or gets wrong.
func (p Pack) Validate() error {
	var missing []string
	for name, value := range map[string]string{
		"id": p.ID, "version": p.Version, "archive_url": p.ArchiveURL, "sha256": p.SHA256, "license": p.License,
	} {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("pack %q is missing %s", p.ID, strings.Join(missing, ", "))
	}
	if len(p.SHA256) != 64 || !isHex(p.SHA256) {
		return fmt.Errorf("pack %q has sha256 %q, want 64 hex characters", p.ID, p.SHA256)
	}
	if p.SizeBytes < 0 {
		return fmt.Errorf("pack %q has a negative size_bytes", p.ID)
	}
	// Pack ids, versions and recipe ids become directory names under
	// ~/.facet/recipes/ and under the unpack tree, so a registry entry
	// that smuggles in a separator or ".." could walk out of them. The
	// index is fetched from a URL the operator can point anywhere, so
	// the names are checked here, before any of them touches a path.
	if !plainName(p.ID) {
		return fmt.Errorf("pack %q has an id that is not a plain name", p.ID)
	}
	if !plainName(p.Version) {
		return fmt.Errorf("pack %q has a version %q that is not a plain name", p.ID, p.Version)
	}
	if len(p.Recipes) == 0 {
		return fmt.Errorf("pack %q lists no recipes", p.ID)
	}
	for _, r := range p.Recipes {
		if !plainName(r.ID) {
			return fmt.Errorf("pack %q lists recipe %q, which is not a plain name", p.ID, r.ID)
		}
		if r.Pack != "" && r.Pack != p.ID {
			return fmt.Errorf("pack %q lists recipe %q from pack %q", p.ID, r.ID, r.Pack)
		}
		if r.Version != "" && r.Version != p.Version {
			return fmt.Errorf("pack %q lists recipe %q at version %q", p.ID, r.ID, r.Version)
		}
		if !r.Contract.valid() {
			return fmt.Errorf("pack %q lists recipe %q with contract %q", p.ID, r.ID, r.Contract)
		}
	}
	return nil
}

// plainName reports whether s is safe to use as one path element: non-empty,
// with no separator and no "..". A version such as "0.1.0" passes; single
// dots are fine, only a doubled dot climbs.
func plainName(s string) bool {
	return s != "" && !strings.ContainsAny(s, "/\\") && !strings.Contains(s, "..")
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// Index is the registry's index.json: every pack the marketplace offers.
type Index struct {
	SchemaVersion int    `json:"schema_version"`
	Packs         []Pack `json:"packs"`
}

// Validate reports what an index gets wrong.
func (ix Index) Validate() error {
	if ix.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("registry index has schema_version %d, want %d", ix.SchemaVersion, CurrentSchemaVersion)
	}
	seen := map[string]bool{}
	for _, p := range ix.Packs {
		if seen[p.ID+"@"+p.Version] {
			return fmt.Errorf("registry index lists pack %s@%s twice", p.ID, p.Version)
		}
		seen[p.ID+"@"+p.Version] = true
		if err := p.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// PackNotFound is returned when no pack or recipe matches an id.
type PackNotFound struct{ ID string }

func (e *PackNotFound) Error() string { return fmt.Sprintf("no recipe pack %q in the registry", e.ID) }

// ErrChecksumMismatch is returned when a downloaded archive does not match
// its pinned SHA-256. Nothing is installed in that case.
var ErrChecksumMismatch = errors.New("archive does not match its pinned SHA-256")
