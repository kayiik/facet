// Package scene3d is the one versioned 3D scene record CLI, MCP and App
// share (schemas/artifacts/scene3d.schema.json), referenced from a
// scene_plan scene by scene3d_ref. Frame ranges are half-open
// [start_frame, end_frame): [0, 1080) is canvas frames 0-1079.
package scene3d

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Version is the only scene3d record version this build reads. Unknown
// versions are rejected, never guessed.
const Version = "1.0"

type Asset struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Actor struct {
	ID            string   `json:"id"`
	AssetID       string   `json:"asset_id"`
	ParentActorID string   `json:"parent_actor_id,omitempty"`
	MaterialIDs   []string `json:"material_ids,omitempty"`
}

type Clip struct {
	ID      string `json:"id"`
	ActorID string `json:"actor_id"`
	AssetID string `json:"asset_id,omitempty"`
	// Take is the explicitly selected animation (take) inside AssetID
	// that this clip plays. Playback validation checks exactly this
	// take; a take is never guessed from the clip ID. Duration
	// mapping: with SourceStartFrame/SourceEndFrame, that source
	// interval must fit inside the take; without one, the clip plays
	// the take from its start for the clip's canvas span, which must
	// fit inside the take at the delivery fps — no implicit looping
	// or holding.
	Take             string `json:"take,omitempty"`
	StartFrame       int    `json:"start_frame"`
	EndFrame         int    `json:"end_frame"`
	SourceStartFrame *int   `json:"source_start_frame,omitempty"`
	SourceEndFrame   *int   `json:"source_end_frame,omitempty"`
}

type PathPoint struct {
	Frame    int        `json:"frame"`
	Position [3]float64 `json:"position"`
}

type Path struct {
	ID           string      `json:"id"`
	ActorID      string      `json:"actor_id"`
	ParentPathID string      `json:"parent_path_id,omitempty"`
	Points       []PathPoint `json:"points"`
}

type Contact struct {
	ID           string `json:"id"`
	ActorID      string `json:"actor_id"`
	OtherActorID string `json:"other_actor_id,omitempty"`
	Joint        string `json:"joint,omitempty"`
	StartFrame   int    `json:"start_frame"`
	EndFrame     int    `json:"end_frame"`
}

type Camera struct {
	ID            string      `json:"id"`
	FocalLengthMM float64     `json:"focal_length_mm,omitempty"`
	Position      *[3]float64 `json:"position,omitempty"`
	LookAtActorID string      `json:"look_at_actor_id,omitempty"`
}

type Material struct {
	ID        string `json:"id"`
	AssetID   string `json:"asset_id,omitempty"`
	BaseColor string `json:"base_color,omitempty"`
}

type Shot struct {
	ID         string   `json:"id"`
	CameraID   string   `json:"camera_id"`
	ClipIDs    []string `json:"clip_ids,omitempty"`
	StartFrame int      `json:"start_frame"`
	EndFrame   int      `json:"end_frame"`
}

type TimeMap struct {
	ID               string `json:"id"`
	ClipID           string `json:"clip_id,omitempty"`
	SourceStartFrame int    `json:"source_start_frame"`
	SourceEndFrame   int    `json:"source_end_frame"`
	TargetStartFrame int    `json:"target_start_frame"`
	TargetEndFrame   int    `json:"target_end_frame"`
}

type SoundEvent struct {
	ID      string  `json:"id"`
	AssetID string  `json:"asset_id,omitempty"`
	Frame   int     `json:"frame"`
	GainDB  float64 `json:"gain_db,omitempty"`
}

type Delivery struct {
	FPS        float64 `json:"fps"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	StartFrame int     `json:"start_frame"`
	EndFrame   int     `json:"end_frame"`
}

// Frames returns every canvas frame in the half-open delivery range:
// [0, 1080) yields 0..1079.
func (d Delivery) Frames() []int {
	if d.EndFrame <= d.StartFrame {
		return nil
	}
	frames := make([]int, 0, d.EndFrame-d.StartFrame)
	for f := d.StartFrame; f < d.EndFrame; f++ {
		frames = append(frames, f)
	}
	return frames
}

type Scene struct {
	Version     string       `json:"version"`
	ID          string       `json:"id"`
	Units       string       `json:"units"`
	Axes        string       `json:"axes"`
	Assets      []Asset      `json:"assets"`
	Actors      []Actor      `json:"actors"`
	Clips       []Clip       `json:"clips"`
	Paths       []Path       `json:"paths,omitempty"`
	Contacts    []Contact    `json:"contacts,omitempty"`
	Cameras     []Camera     `json:"cameras,omitempty"`
	Materials   []Material   `json:"materials,omitempty"`
	Shots       []Shot       `json:"shots"`
	TimeMaps    []TimeMap    `json:"time_maps,omitempty"`
	SoundEvents []SoundEvent `json:"sound_events,omitempty"`
	Delivery    Delivery     `json:"delivery"`
}

// Error is a validation failure naming the exact field path.
type Error struct {
	Field string
	Msg   string
}

func (e *Error) Error() string { return e.Field + ": " + e.Msg }

func fail(field, format string, args ...any) error {
	return &Error{Field: field, Msg: fmt.Sprintf(format, args...)}
}

var digestRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

var (
	units = map[string]bool{"meters": true, "centimeters": true, "millimeters": true}
	axes  = map[string]bool{"right_handed_y_up": true, "right_handed_z_up": true, "left_handed_y_up": true}
	kinds = map[string]bool{"mesh": true, "rig": true, "animation": true, "texture": true, "material": true, "audio": true, "environment": true}
)

// Parse decodes and validates one scene3d record. Unknown fields and
// unknown versions are rejected.
func Parse(data []byte) (*Scene, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var s Scene
	if err := dec.Decode(&s); err != nil {
		return nil, fail("$", "invalid scene3d record: %v", err)
	}
	if err := s.Validate(nil); err != nil {
		return nil, err
	}
	return &s, nil
}

// Marshal renders the record; Parse(Marshal(s)) round-trips.
func (s *Scene) Marshal() ([]byte, error) { return json.Marshal(s) }

func checkRange(field string, start, end int) error {
	if start < 0 {
		return fail(field+".start_frame", "must be >= 0, got %d", start)
	}
	if end <= start {
		return fail(field+".end_frame", "half-open range [%d, %d) is empty or inverted", start, end)
	}
	return nil
}

func checkPath(field, p string) error {
	if p == "" {
		return fail(field, "path is required")
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || path.Clean(p) != p ||
		p == ".." || strings.HasPrefix(p, "../") {
		return fail(field, "path %q escapes the project or is not clean project-relative", p)
	}
	return nil
}

// Validate checks the record. assetBytes, when non-nil, maps asset id to
// the asset's bytes so digests are verified, not just well-formed; a
// missing entry or mismatched digest is a broken digest at that field.
func (s *Scene) Validate(assetBytes map[string][]byte) error {
	if s.Version != Version {
		return fail("version", "unknown scene3d version %q, want %q", s.Version, Version)
	}
	if s.ID == "" {
		return fail("id", "is required")
	}
	if !units[s.Units] {
		return fail("units", "unknown units %q", s.Units)
	}
	if !axes[s.Axes] {
		return fail("axes", "unknown axes %q", s.Axes)
	}
	assets := map[string]int{}
	for i, a := range s.Assets {
		f := fmt.Sprintf("assets[%d]", i)
		if a.ID == "" {
			return fail(f+".id", "is required")
		}
		if _, dup := assets[a.ID]; dup {
			return fail(f+".id", "duplicate asset id %q", a.ID)
		}
		assets[a.ID] = i
		if !kinds[a.Kind] {
			return fail(f+".kind", "unknown asset kind %q", a.Kind)
		}
		if err := checkPath(f+".path", a.Path); err != nil {
			return err
		}
		if !digestRe.MatchString(a.SHA256) {
			return fail(f+".sha256", "broken digest %q, want 64 lowercase hex", a.SHA256)
		}
		if assetBytes != nil {
			b, ok := assetBytes[a.ID]
			if !ok {
				return fail(f+".sha256", "no bytes supplied to verify digest of asset %q", a.ID)
			}
			sum := sha256.Sum256(b)
			if hex.EncodeToString(sum[:]) != a.SHA256 {
				return fail(f+".sha256", "digest mismatch for asset %q", a.ID)
			}
		}
	}
	materials := map[string]bool{}
	for i, m := range s.Materials {
		f := fmt.Sprintf("materials[%d]", i)
		if m.ID == "" || materials[m.ID] {
			return fail(f+".id", "missing or duplicate material id %q", m.ID)
		}
		materials[m.ID] = true
		if m.AssetID != "" {
			if _, ok := assets[m.AssetID]; !ok {
				return fail(f+".asset_id", "missing asset %q", m.AssetID)
			}
		}
		if m.BaseColor != "" && !colorRe.MatchString(m.BaseColor) {
			return fail(f+".base_color", "want #rrggbb, got %q", m.BaseColor)
		}
	}
	actors := map[string]int{}
	for i, a := range s.Actors {
		f := fmt.Sprintf("actors[%d]", i)
		if a.ID == "" {
			return fail(f+".id", "is required")
		}
		if _, dup := actors[a.ID]; dup {
			return fail(f+".id", "duplicate actor id %q", a.ID)
		}
		actors[a.ID] = i
		if _, ok := assets[a.AssetID]; !ok {
			return fail(f+".asset_id", "missing asset %q", a.AssetID)
		}
		for j, mid := range a.MaterialIDs {
			if !materials[mid] {
				return fail(fmt.Sprintf("%s.material_ids[%d]", f, j), "missing material %q", mid)
			}
		}
	}
	for i, a := range s.Actors {
		if a.ParentActorID == "" {
			continue
		}
		if _, ok := actors[a.ParentActorID]; !ok {
			return fail(fmt.Sprintf("actors[%d].parent_actor_id", i), "missing actor %q", a.ParentActorID)
		}
		seen := map[string]bool{a.ID: true}
		for cur := a; cur.ParentActorID != ""; cur = s.Actors[actors[cur.ParentActorID]] {
			if seen[cur.ParentActorID] {
				return fail(fmt.Sprintf("actors[%d].parent_actor_id", i), "actor parent cycle through %q", cur.ParentActorID)
			}
			seen[cur.ParentActorID] = true
		}
	}
	clips := map[string]bool{}
	for i, c := range s.Clips {
		f := fmt.Sprintf("clips[%d]", i)
		if c.ID == "" || clips[c.ID] {
			return fail(f+".id", "missing or duplicate clip id %q", c.ID)
		}
		clips[c.ID] = true
		if _, ok := actors[c.ActorID]; !ok {
			return fail(f+".actor_id", "missing actor %q", c.ActorID)
		}
		if c.AssetID != "" {
			if _, ok := assets[c.AssetID]; !ok {
				return fail(f+".asset_id", "missing asset %q", c.AssetID)
			}
		}
		if err := checkRange(f, c.StartFrame, c.EndFrame); err != nil {
			return err
		}
		if (c.SourceStartFrame == nil) != (c.SourceEndFrame == nil) {
			return fail(f+".source_start_frame", "source range needs both start and end")
		}
		if c.SourceStartFrame != nil {
			if err := checkRange(f+".source", *c.SourceStartFrame, *c.SourceEndFrame); err != nil {
				// Report under the real field names.
				return fail(f+".source_end_frame", "half-open source range [%d, %d) is empty or inverted", *c.SourceStartFrame, *c.SourceEndFrame)
			}
		}
	}
	paths := map[string]int{}
	for i, p := range s.Paths {
		f := fmt.Sprintf("paths[%d]", i)
		if p.ID == "" {
			return fail(f+".id", "is required")
		}
		if _, dup := paths[p.ID]; dup {
			return fail(f+".id", "duplicate path id %q", p.ID)
		}
		paths[p.ID] = i
		if _, ok := actors[p.ActorID]; !ok {
			return fail(f+".actor_id", "missing actor %q", p.ActorID)
		}
		if len(p.Points) == 0 {
			return fail(f+".points", "at least one point is required")
		}
		for j, pt := range p.Points {
			if pt.Frame < 0 {
				return fail(fmt.Sprintf("%s.points[%d].frame", f, j), "must be >= 0, got %d", pt.Frame)
			}
			if j > 0 && pt.Frame <= p.Points[j-1].Frame {
				return fail(fmt.Sprintf("%s.points[%d].frame", f, j), "points must increase in frame")
			}
		}
	}
	for i, p := range s.Paths {
		if p.ParentPathID == "" {
			continue
		}
		if _, ok := paths[p.ParentPathID]; !ok {
			return fail(fmt.Sprintf("paths[%d].parent_path_id", i), "missing path %q", p.ParentPathID)
		}
		seen := map[string]bool{p.ID: true}
		for cur := p; cur.ParentPathID != ""; cur = s.Paths[paths[cur.ParentPathID]] {
			if seen[cur.ParentPathID] {
				return fail(fmt.Sprintf("paths[%d].parent_path_id", i), "path parent cycle through %q", cur.ParentPathID)
			}
			seen[cur.ParentPathID] = true
		}
	}
	for i, c := range s.Contacts {
		f := fmt.Sprintf("contacts[%d]", i)
		if _, ok := actors[c.ActorID]; !ok {
			return fail(f+".actor_id", "missing actor %q", c.ActorID)
		}
		if c.OtherActorID != "" {
			if _, ok := actors[c.OtherActorID]; !ok {
				return fail(f+".other_actor_id", "missing actor %q", c.OtherActorID)
			}
		}
		if err := checkRange(f, c.StartFrame, c.EndFrame); err != nil {
			return err
		}
	}
	cameras := map[string]bool{}
	for i, c := range s.Cameras {
		f := fmt.Sprintf("cameras[%d]", i)
		if c.ID == "" || cameras[c.ID] {
			return fail(f+".id", "missing or duplicate camera id %q", c.ID)
		}
		cameras[c.ID] = true
		if c.FocalLengthMM < 0 {
			return fail(f+".focal_length_mm", "must be > 0 when present")
		}
		if c.LookAtActorID != "" {
			if _, ok := actors[c.LookAtActorID]; !ok {
				return fail(f+".look_at_actor_id", "missing actor %q", c.LookAtActorID)
			}
		}
	}
	if len(s.Shots) == 0 {
		return fail("shots", "at least one shot is required")
	}
	for i, sh := range s.Shots {
		f := fmt.Sprintf("shots[%d]", i)
		if !cameras[sh.CameraID] {
			return fail(f+".camera_id", "missing camera %q", sh.CameraID)
		}
		for j, cid := range sh.ClipIDs {
			if !clips[cid] {
				return fail(fmt.Sprintf("%s.clip_ids[%d]", f, j), "missing clip %q", cid)
			}
		}
		if err := checkRange(f, sh.StartFrame, sh.EndFrame); err != nil {
			return err
		}
	}
	for i, tm := range s.TimeMaps {
		f := fmt.Sprintf("time_maps[%d]", i)
		if tm.ClipID != "" && !clips[tm.ClipID] {
			return fail(f+".clip_id", "missing clip %q", tm.ClipID)
		}
		if tm.SourceEndFrame <= tm.SourceStartFrame || tm.SourceStartFrame < 0 {
			return fail(f+".source_end_frame", "half-open source range [%d, %d) is empty or inverted", tm.SourceStartFrame, tm.SourceEndFrame)
		}
		if tm.TargetEndFrame <= tm.TargetStartFrame || tm.TargetStartFrame < 0 {
			return fail(f+".target_end_frame", "half-open target range [%d, %d) is empty or inverted", tm.TargetStartFrame, tm.TargetEndFrame)
		}
	}
	for i, ev := range s.SoundEvents {
		f := fmt.Sprintf("sound_events[%d]", i)
		if ev.Frame < 0 {
			return fail(f+".frame", "must be >= 0, got %d", ev.Frame)
		}
		if ev.AssetID != "" {
			if _, ok := assets[ev.AssetID]; !ok {
				return fail(f+".asset_id", "missing asset %q", ev.AssetID)
			}
		}
	}
	d := s.Delivery
	if d.FPS <= 0 {
		return fail("delivery.fps", "must be > 0, got %v", d.FPS)
	}
	if d.Width < 1 || d.Height < 1 {
		return fail("delivery.width", "width/height must be >= 1, got %dx%d", d.Width, d.Height)
	}
	return checkRange("delivery", d.StartFrame, d.EndFrame)
}
