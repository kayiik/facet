package journeys

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kayiik/facet/internal/app/toolkit"
)

// The Director's Review Room: frame-pinned point-to-edit pins, A/B take
// comparison, live recipe knobs, and 3-second slice previews. Everything
// here stays inside one project, under the same confinement as
// ResolveMedia: a path that steps out, or a review directory that leads
// out through a link, is refused, and nothing is written beside the
// project.

// MaxPinCropBytes bounds one pin's annotated crop PNG.
const MaxPinCropBytes = 2 << 20

// MaxSliceSeconds bounds one preview slice: a slice is a short look at the
// current frame range, never a re-render.
const MaxSliceSeconds = 10

// Pin is one frame-pinned edit note: normalized coordinates on one frame of
// one render, the note the person wrote about it, and the annotated crop
// that shows exactly what they meant.
type Pin struct {
	// ID is "pin-<UTC timestamp>-<random hex>"; the files are
	// review/pins/<id>.json and review/pins/<id>.png.
	ID string `json:"id"`
	// Artifact is the reviewed file's project-relative path.
	Artifact string `json:"artifact"`
	// X, Y, W, H are normalized to the frame: 0..1, with X+W and Y+H at
	// most 1. A point pin has W and H zero.
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
	// TimestampSec is the frame's time in the render; Frame is its frame
	// number at the render's frame rate; Aspect is the frame's aspect
	// ratio, such as "16:9".
	TimestampSec float64 `json:"timestamp_sec"`
	Frame        int64   `json:"frame"`
	Aspect       string  `json:"aspect"`
	Note         string  `json:"note"`
	// Crop is the annotated crop's project-relative path.
	Crop      string    `json:"crop"`
	CreatedAt time.Time `json:"created_at"`
}

// PinRequest is what the window sends to save a pin. Crop is the annotated
// PNG as a data URL ("data:image/png;base64,...") or bare base64.
type PinRequest struct {
	// Path is the reviewed file, project-relative or an absolute path
	// inside the project.
	Path         string
	X, Y, W, H   float64
	TimestampSec float64
	Frame        int64
	Aspect       string
	Note         string
	Crop         string
}

var aspectPattern = regexp.MustCompile(`^[1-9][0-9]*:[1-9][0-9]*$`)

var pngMagic = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

func newReviewID(prefix string) string {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		suffix = [4]byte{byte(time.Now().UnixNano()), byte(time.Now().UnixNano() >> 8), byte(time.Now().UnixNano() >> 16), byte(time.Now().UnixNano() >> 24)}
	}
	return prefix + "-" + time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(suffix[:])
}

// SavePin persists a frame-pinned edit note and its annotated crop under
// review/pins/. The crop is checked as a PNG and bounded; the note is
// required, because a pin with nothing to say is not an edit.
func SavePin(projectDir string, req PinRequest) (*Pin, error) {
	if req.X < 0 || req.X > 1 || req.Y < 0 || req.Y > 1 || req.W < 0 || req.W > 1 || req.H < 0 || req.H > 1 ||
		req.X+req.W > 1 || req.Y+req.H > 1 || math.IsNaN(req.X) || math.IsNaN(req.Y) || math.IsNaN(req.W) || math.IsNaN(req.H) {
		return nil, fmt.Errorf("%w: the pin's region must stay inside the frame, as numbers from 0 to 1", ErrInvalidRequest)
	}
	if req.TimestampSec < 0 || math.IsNaN(req.TimestampSec) || math.IsInf(req.TimestampSec, 0) {
		return nil, fmt.Errorf("%w: the pin's timestamp must be a time in the render", ErrInvalidRequest)
	}
	if req.Frame < 0 {
		return nil, fmt.Errorf("%w: the pin's frame must be zero or more", ErrInvalidRequest)
	}
	if !aspectPattern.MatchString(req.Aspect) {
		return nil, fmt.Errorf("%w: the pin's aspect must look like 16:9", ErrInvalidRequest)
	}
	note := strings.TrimSpace(req.Note)
	if note == "" {
		return nil, fmt.Errorf("%w: say what to change before saving the pin", ErrInvalidRequest)
	}
	if len(note) > 2000 {
		return nil, fmt.Errorf("%w: the pin's note is too long; use at most 2000 characters", ErrInvalidRequest)
	}
	crop, err := decodePinCrop(req.Crop)
	if err != nil {
		return nil, err
	}
	target, err := resolveProjectFile(projectDir, req.Path)
	if err != nil {
		return nil, err
	}
	pinsDir, err := ensureProjectSubDir(target.root, filepath.Join("review", "pins"))
	if err != nil {
		return nil, err
	}
	id := newReviewID("pin")
	pin := &Pin{
		ID: id, Artifact: target.name,
		X: req.X, Y: req.Y, W: req.W, H: req.H,
		TimestampSec: req.TimestampSec, Frame: req.Frame, Aspect: req.Aspect,
		Note: note, Crop: "review/pins/" + id + ".png", CreatedAt: time.Now().UTC(),
	}
	encoded, err := json.MarshalIndent(pin, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(pinsDir, id+".png"), crop, 0o644); err != nil {
		return nil, fmt.Errorf("save the pin's crop: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(pinsDir, id+".json"), append(encoded, '\n'), 0o644); err != nil {
		_ = os.Remove(filepath.Join(pinsDir, id+".png"))
		return nil, fmt.Errorf("save the pin: %w", err)
	}
	return pin, nil
}

// decodePinCrop decodes a data-URL or bare base64 PNG, bounded and checked
// as a PNG, so a pin cannot smuggle another file type into the project.
func decodePinCrop(crop string) ([]byte, error) {
	encoded := strings.TrimSpace(crop)
	if rest, ok := strings.CutPrefix(encoded, "data:image/png;base64,"); ok {
		encoded = rest
	} else if strings.HasPrefix(encoded, "data:") {
		return nil, fmt.Errorf("%w: the pin's crop must be a PNG image", ErrInvalidRequest)
	}
	if encoded == "" {
		return nil, fmt.Errorf("%w: the pin needs its frame crop", ErrInvalidRequest)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: the pin's crop is not valid base64", ErrInvalidRequest)
	}
	if len(raw) > MaxPinCropBytes {
		return nil, fmt.Errorf("%w: the pin's crop is larger than the %d bytes a crop may have", ErrTooLarge, MaxPinCropBytes)
	}
	if len(raw) < len(pngMagic) || !bytes.Equal(raw[:len(pngMagic)], pngMagic) {
		return nil, fmt.Errorf("%w: the pin's crop must be a PNG image", ErrInvalidRequest)
	}
	return raw, nil
}

// ListPins returns the project's saved pins, oldest first. A pins directory
// that leads out of the project is refused, not listed.
func ListPins(projectDir string) ([]Pin, error) {
	_, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, err
	}
	dir, err := confinedDir(canonicalRoot, filepath.Join("review", "pins"))
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return []Pin{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	pins := []Pin{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var pin Pin
		if err := json.Unmarshal(raw, &pin); err != nil {
			continue
		}
		if pin.ID == "" || pin.ID != strings.TrimSuffix(entry.Name(), ".json") || pin.Artifact == "" {
			continue
		}
		pins = append(pins, pin)
	}
	sort.Slice(pins, func(i, j int) bool {
		if pins[i].CreatedAt.Equal(pins[j].CreatedAt) {
			return pins[i].ID < pins[j].ID
		}
		return pins[i].CreatedAt.Before(pins[j].CreatedAt)
	})
	return pins, nil
}

// PinMessage is the structured message a saved pin posts into the active
// Compa kernel turn: the frame, the region, the note, and the crop's path,
// so the agent can act on the exact frame without another round of
// questions.
func PinMessage(pin *Pin) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[review pin %s]\nRender: %s at %.2fs (frame %d, %s), region x=%.3f y=%.3f w=%.3f h=%.3f\nCrop: %s\nNote: %s\n",
		pin.ID, pin.Artifact, pin.TimestampSec, pin.Frame, pin.Aspect, pin.X, pin.Y, pin.W, pin.H, pin.Crop, pin.Note)
	payload, err := json.Marshal(map[string]any{
		"id": pin.ID, "artifact": pin.Artifact,
		"x": pin.X, "y": pin.Y, "w": pin.W, "h": pin.H,
		"timestamp_sec": pin.TimestampSec, "frame": pin.Frame, "aspect": pin.Aspect,
		"note": pin.Note, "crop": pin.Crop,
	})
	if err == nil {
		b.Write(payload)
	}
	return b.String()
}

// ensureProjectSubDir returns the directory rel directly inside the
// canonical project root, creating it when missing and refusing one that
// leads out of the project through a link, junction or mount point. Each
// component is resolved before the next is created, so a link at an upper
// level cannot carry a new directory outside the project.
func ensureProjectSubDir(root, rel string) (string, error) {
	clean := filepath.Clean(rel)
	if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
		return "", fmt.Errorf("%w: %s is not inside the project", ErrOutsideProject, rel)
	}
	dir := root
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		next := filepath.Join(dir, part)
		if info, err := os.Lstat(next); err != nil {
			if !missing(err) {
				return "", err
			}
			if err := os.Mkdir(next, 0o755); err != nil && !os.IsExist(err) {
				return "", err
			}
		} else if isJunction(info) {
			return "", fmt.Errorf("%w: the %s directory is a junction or mount point", ErrOutsideProject, clean)
		} else if info.Mode()&os.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(next)
			if err != nil {
				return "", fmt.Errorf("resolve the %s directory: %w", clean, err)
			}
			if !pathStrictlyWithin(root, resolved) && resolved != root {
				return "", fmt.Errorf("%w: the %s directory leaves the project", ErrOutsideProject, clean)
			}
			dir = resolved
			continue
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", fmt.Errorf("resolve the %s directory: %w", clean, err)
		}
		if !pathStrictlyWithin(root, resolved) && resolved != root {
			return "", fmt.Errorf("%w: the %s directory leaves the project", ErrOutsideProject, clean)
		}
		dir = resolved
	}
	return dir, nil
}

// confinedDir resolves rel inside the canonical project root for reading:
// "" when the directory is missing, an error when it leads out.
func confinedDir(root, rel string) (string, error) {
	dir := filepath.Join(root, rel)
	if info, err := os.Lstat(dir); err != nil {
		if missing(err) {
			return "", nil
		}
		return "", err
	} else if isJunction(info) {
		return "", fmt.Errorf("%w: the %s directory is a junction or mount point", ErrOutsideProject, rel)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve the %s directory: %w", rel, err)
	}
	if !pathStrictlyWithin(root, resolved) && resolved != root {
		return "", fmt.Errorf("%w: the %s directory leaves the project", ErrOutsideProject, rel)
	}
	return resolved, nil
}

// Take is one recorded take of a project: a render in takes/ with the
// recipe, props and QA metadata the take was made with.
type Take struct {
	// ID is the file's name without its extension, such as "take-001".
	ID string `json:"id"`
	// File is the take's project-relative path, such as
	// "takes/take-001.mp4".
	File         string         `json:"file"`
	Size         int64          `json:"size"`
	LastModified time.Time      `json:"last_modified"`
	Recipe       string         `json:"recipe,omitempty"`
	Props        map[string]any `json:"props,omitempty"`
	QA           map[string]any `json:"qa,omitempty"`
}

// takeMetadata is the optional takes/<id>.json beside a take.
type takeMetadata struct {
	Recipe string         `json:"recipe"`
	Props  map[string]any `json:"props"`
	QA     map[string]any `json:"qa"`
}

var takeIDPattern = regexp.MustCompile(`^take-[A-Za-z0-9_-]+$`)

// ListTakes returns the project's takes, in file order. A take is a
// non-empty video in takes/ named take-*; its metadata comes from the
// takes/<id>.json beside it when one exists and parses.
func ListTakes(projectDir string) ([]Take, error) {
	_, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, err
	}
	dir, err := confinedDir(canonicalRoot, "takes")
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return []Take{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	takes := []Take{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		if !takeIDPattern.MatchString(id) {
			continue
		}
		contentType, _ := MediaContentType(entry.Name())
		if !strings.HasPrefix(contentType, "video/") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		take := Take{ID: id, File: "takes/" + entry.Name(), Size: info.Size(), LastModified: info.ModTime()}
		if raw, err := os.ReadFile(filepath.Join(dir, id+".json")); err == nil {
			var meta takeMetadata
			if err := json.Unmarshal(raw, &meta); err == nil {
				take.Recipe = meta.Recipe
				take.Props = meta.Props
				take.QA = meta.QA
			}
		}
		takes = append(takes, take)
	}
	sort.Slice(takes, func(i, j int) bool { return takes[i].ID < takes[j].ID })
	return takes, nil
}

// TakeWinner is the take the person chose in the A/B comparison.
type TakeWinner struct {
	// Take is the winning take's ID, such as "take-002".
	Take      string    `json:"take"`
	File      string    `json:"file"`
	DecidedBy string    `json:"decided_by"`
	DecidedAt time.Time `json:"decided_at"`
}

// SelectTake records id as the project's winning take. The take must exist:
// a winner is never recorded for a file the project does not hold.
func SelectTake(projectDir, id, decidedBy string) (*TakeWinner, error) {
	if !takeIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: %q is not a take", ErrInvalidRequest, id)
	}
	takes, err := ListTakes(projectDir)
	if err != nil {
		return nil, err
	}
	var found *Take
	for i := range takes {
		if takes[i].ID == id {
			found = &takes[i]
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%w: the project has no take %q", ErrNotFound, id)
	}
	_, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, err
	}
	reviewDir, err := ensureProjectSubDir(canonicalRoot, "review")
	if err != nil {
		return nil, err
	}
	winner := &TakeWinner{Take: id, File: found.File, DecidedBy: orDefault(decidedBy, DefaultDecidedBy), DecidedAt: time.Now().UTC()}
	encoded, err := json.MarshalIndent(winner, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(reviewDir, "winner.json"), append(encoded, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("record the winning take: %w", err)
	}
	return winner, nil
}

// ReadWinner returns the project's recorded winning take, or nil when none
// was chosen. A record naming no known take is not reported.
func ReadWinner(projectDir string) (*TakeWinner, error) {
	_, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(canonicalRoot, "review", "winner.json"))
	if err != nil {
		if missing(err) {
			return nil, nil
		}
		return nil, err
	}
	var winner TakeWinner
	if err := json.Unmarshal(raw, &winner); err != nil || !takeIDPattern.MatchString(winner.Take) {
		return nil, nil
	}
	takes, err := ListTakes(projectDir)
	if err != nil {
		return nil, err
	}
	for _, take := range takes {
		if take.ID == winner.Take {
			return &winner, nil
		}
	}
	return nil, nil
}

// DefaultPropsSchema is the knob schema used when the project has no recipe
// schema of its own: the four knobs the Review Room draws (pace, palette,
// camera zoom, safe band), as a JSON Schema object.
func DefaultPropsSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pace": map[string]any{
				"type": "number", "title": "Pace", "minimum": 0.5, "maximum": 2.0, "default": float64(1),
				"description": "Playback pace multiplier for the recipe's timing.",
			},
			"palette": map[string]any{
				"type": "string", "title": "Palette", "enum": []any{"warm", "cool", "neutral", "mono"}, "default": "warm",
				"description": "Colour palette for the recipe's scenes.",
			},
			"camera_zoom": map[string]any{
				"type": "number", "title": "Camera zoom", "minimum": 0.8, "maximum": 1.5, "default": float64(1),
				"description": "Camera zoom factor for the recipe's framing.",
			},
			"safe_band": map[string]any{
				"type": "number", "title": "Safe band", "minimum": 0.0, "maximum": 0.25, "default": 0.05,
				"description": "Safe-area band as a fraction of the frame height.",
			},
		},
	}
}

// LoadPropsSchema returns the active recipe's props.schema.json: the
// recipe/props.schema.json in the project, else props.schema.json at its
// root, else the default schema. The second result reports whether a recipe
// schema was found. A schema that is present but not a JSON Schema object
// with properties is refused.
func LoadPropsSchema(projectDir string) (map[string]any, bool, error) {
	for _, name := range []string{filepath.Join("recipe", "props.schema.json"), "props.schema.json"} {
		target, err := resolveProjectFile(projectDir, name)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, false, err
		}
		raw, err := os.ReadFile(target.path)
		if err != nil {
			return nil, false, err
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			return nil, false, fmt.Errorf("%w: %s is not valid JSON", ErrInvalidRequest, name)
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok || len(properties) == 0 {
			return nil, false, fmt.Errorf("%w: %s has no properties to draw knobs from", ErrInvalidRequest, name)
		}
		return schema, true, nil
	}
	return DefaultPropsSchema(), false, nil
}

// ValidateKnobValues checks values against the schema's properties: only
// keys the schema names, of the type it states, within its minimum,
// maximum and enum. It returns the cleaned values.
func ValidateKnobValues(schema map[string]any, values map[string]any) (map[string]any, error) {
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) == 0 {
		return nil, fmt.Errorf("%w: the recipe schema has no properties to set", ErrInvalidRequest)
	}
	cleaned := map[string]any{}
	for key, value := range values {
		spec, ok := properties[key].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: the recipe has no knob %q", ErrInvalidRequest, key)
		}
		checked, err := checkKnobValue(key, spec, value)
		if err != nil {
			return nil, err
		}
		cleaned[key] = checked
	}
	return cleaned, nil
}

// enumOptions reads a schema's enum as []any, whether it arrived as JSON
// ([]any) or was built in Go ([]string), so a default-schema enum is
// enforced the same way as a recipe file's.
func enumOptions(spec map[string]any) ([]any, bool) {
	switch enum := spec["enum"].(type) {
	case []any:
		return enum, true
	case []string:
		options := make([]any, len(enum))
		for i, option := range enum {
			options[i] = option
		}
		return options, true
	default:
		return nil, false
	}
}

func checkKnobValue(key string, spec map[string]any, value any) (any, error) {
	kind, _ := spec["type"].(string)
	switch kind {
	case "number", "integer":
		number, ok := value.(float64)
		if !ok {
			return nil, fmt.Errorf("%w: knob %q must be a number", ErrInvalidRequest, key)
		}
		if kind == "integer" && number != math.Trunc(number) {
			return nil, fmt.Errorf("%w: knob %q must be a whole number", ErrInvalidRequest, key)
		}
		if min, ok := spec["minimum"].(float64); ok && number < min {
			return nil, fmt.Errorf("%w: knob %q must be at least %v", ErrInvalidRequest, key, min)
		}
		if max, ok := spec["maximum"].(float64); ok && number > max {
			return nil, fmt.Errorf("%w: knob %q must be at most %v", ErrInvalidRequest, key, max)
		}
	case "string":
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("%w: knob %q must be text", ErrInvalidRequest, key)
		}
		if enum, ok := enumOptions(spec); ok {
			allowed := false
			for _, option := range enum {
				if option == text {
					allowed = true
					break
				}
			}
			if !allowed {
				return nil, fmt.Errorf("%w: knob %q must be one of the recipe's options", ErrInvalidRequest, key)
			}
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return nil, fmt.Errorf("%w: knob %q must be true or false", ErrInvalidRequest, key)
		}
	default:
		return nil, fmt.Errorf("%w: knob %q has a type the drawer cannot draw", ErrInvalidRequest, key)
	}
	if enum, ok := enumOptions(spec); ok && kind != "string" {
		allowed := false
		for _, option := range enum {
			if option == value {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, fmt.Errorf("%w: knob %q must be one of the recipe's options", ErrInvalidRequest, key)
		}
	}
	return value, nil
}

// KnobValues returns the project's saved knob values, merged over the
// schema's defaults, so the drawer opens on what the person last set.
func KnobValues(projectDir string) (map[string]any, error) {
	schema, _, err := LoadPropsSchema(projectDir)
	if err != nil {
		return nil, err
	}
	values := map[string]any{}
	if properties, ok := schema["properties"].(map[string]any); ok {
		for key, raw := range properties {
			if spec, ok := raw.(map[string]any); ok {
				if def, ok := spec["default"]; ok {
					values[key] = def
				}
			}
		}
	}
	_, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(canonicalRoot, "review", "knobs.json"))
	if err != nil {
		if missing(err) {
			return values, nil
		}
		return nil, err
	}
	var stored struct {
		Values map[string]any `json:"values"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Values == nil {
		return values, nil
	}
	for key, value := range stored.Values {
		values[key] = value
	}
	return values, nil
}

// SaveKnobs validates values against the recipe schema and stores them in
// review/knobs.json, so the next render — and the next slice preview —
// starts from what the person set.
func SaveKnobs(projectDir string, values map[string]any) (map[string]any, error) {
	schema, _, err := LoadPropsSchema(projectDir)
	if err != nil {
		return nil, err
	}
	cleaned, err := ValidateKnobValues(schema, values)
	if err != nil {
		return nil, err
	}
	_, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, err
	}
	reviewDir, err := ensureProjectSubDir(canonicalRoot, "review")
	if err != nil {
		return nil, err
	}
	record := map[string]any{"values": cleaned, "updated_at": time.Now().UTC()}
	encoded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(reviewDir, "knobs.json"), append(encoded, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("save the knob values: %w", err)
	}
	merged, err := KnobValues(projectDir)
	if err != nil {
		return nil, err
	}
	return merged, nil
}

// SliceRequest is a preview slice of a render: the seconds to cut, from..to.
type SliceRequest struct {
	// Path is the render, project-relative or an absolute path inside the
	// project.
	Path     string
	From, To float64
}

// Slice is a rendered preview slice, stored under review/slices/.
type Slice struct {
	// File is the slice's project-relative path.
	File     string  `json:"file"`
	From     float64 `json:"from"`
	To       float64 `json:"to"`
	Duration float64 `json:"duration"`
}

// sliceRequest is the video_trimmer cut request.
type sliceRequest struct {
	Operation    string  `json:"operation"`
	InputPath    string  `json:"input_path"`
	OutputPath   string  `json:"output_path"`
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
	Codec        string  `json:"codec"`
}

// PreviewSlice cuts a short slice of a render with the Toolkit's
// video_trimmer, directly and without spending an LLM turn: the window may
// run that tool itself (R1), and the slice lands in review/slices/ for the
// person to watch. A tool failure is returned in the envelope (OK false)
// and leaves any previous slice in place.
func PreviewSlice(ctx context.Context, projectDir string, req SliceRequest) (*Slice, toolkit.Envelope, error) {
	if req.From < 0 || math.IsNaN(req.From) || math.IsInf(req.From, 0) || !positiveFinite(req.To) || req.To <= req.From {
		return nil, toolkit.Envelope{}, fmt.Errorf("%w: the slice must run from a time in the render to a later one", ErrInvalidRequest)
	}
	if req.To-req.From > MaxSliceSeconds {
		return nil, toolkit.Envelope{}, fmt.Errorf("%w: a preview slice is at most %d seconds", ErrInvalidRequest, MaxSliceSeconds)
	}
	target, err := resolveProjectFile(projectDir, req.Path)
	if err != nil {
		return nil, toolkit.Envelope{}, err
	}
	slicesDir, err := ensureProjectSubDir(target.root, filepath.Join("review", "slices"))
	if err != nil {
		return nil, toolkit.Envelope{}, err
	}
	name := newReviewID("slice") + ".mp4"
	output := filepath.Join(slicesDir, name)
	data, err := json.Marshal(sliceRequest{
		Operation: "cut", InputPath: target.path, OutputPath: output,
		StartSeconds: req.From, EndSeconds: req.To, Codec: "copy",
	})
	if err != nil {
		return nil, toolkit.Envelope{}, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}
	envelope, err := runTool(ctx, target.root, "video_trimmer", data)
	if err != nil {
		return nil, toolkit.Envelope{}, err
	}
	if !envelope.OK {
		return nil, envelope, nil
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		return nil, envelope, fmt.Errorf("the slice did not appear: %w", err)
	}
	return &Slice{File: "review/slices/" + name, From: req.From, To: req.To, Duration: req.To - req.From}, envelope, nil
}
