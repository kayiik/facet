package scene3d

// Review cache revisions for the 3D player (facet#132).
//
// The picture is split into four independently keyed caches:
//
//   bake        one entry per scene clip: the clip definition, the rig
//               asset's verified digest, the engine version, the seed,
//               the delivery fps and the bake settings. The entry also
//               carries a pose hash sampled from the actual motion bake.
//   shot_frames one entry per shot: the shot and its camera, only the
//               clips the shot uses, their bake keys and pose hashes,
//               the engine version, the seed and the picture settings.
//               A camera edit therefore changes one shot's key and no
//               other; sound settings and team colours are absent.
//   overlay     one entry per shot: the shot pose hash, the team colours,
//               the engine version, the seed and the overlay settings.
//               Team colours change this key while the pose hash and the
//               shot_frames key stay put.
//   sound       one entry for the delivery: the sound events, the audio
//               asset digests, the engine version, the seed, the sound
//               settings and the delivery timing. It names neither a
//               camera nor a shot, so a picture edit keeps the sound.
//
// The cache is content addressed by the derived key. Every entry records
// its inputs and an index records the last key seen for each component,
// so inspection can say *why* a current key missed: engine_version,
// clip_assets, camera, team_colors, sound_events and so on.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const ReviewFormat = "facet.scene3d.review/1"

// DefaultEngineVersion names the scene-player engine the review cache keys
// against when no installed recipe is available to derive one. Facet's
// toolbox reads the installed recipe's version plus a content digest of
// its implementation; this constant keeps the cache package usable on its
// own and makes the fallback explicit in every key.
const DefaultEngineVersion = "scene-player@0.2.0"

// ReviewComponent is one independently cached unit and its derived key.
type ReviewComponent struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Key      string         `json:"key"`
	Inputs   map[string]any `json:"inputs"`
	PoseHash string         `json:"pose_hash,omitempty"`
}

// ReviewClip couples a scene clip with its verified asset digest and pose
// hash, plus the bake component that caches it.
type ReviewClip struct {
	Clip        Clip
	AssetSHA256 string
	PoseHash    string
	Bake        ReviewComponent
}

// ReviewShot couples a shot and its camera with the picture and overlay
// components derived from it.
type ReviewShot struct {
	Shot       Shot
	Camera     *Camera
	Clips      []ReviewClip
	PoseHash   string
	ShotFrames ReviewComponent
	Overlay    ReviewComponent
	Frames     int
}

// ReviewPlan is the full set of keys for one scene revision. Building it
// verifies the scene record against the project's actual bytes and samples
// every declared take, so a plan never names a key for bytes that are not
// there.
type ReviewPlan struct {
	SceneID       string
	ScenePath     string
	ProjectDir    string
	SceneDigest   string
	EngineVersion string
	Seed          string
	Settings      map[string]any
	TeamColors    map[string]string
	SoundSettings map[string]any

	FPS    float64
	Width  int
	Height int

	Delivery Delivery
	Clips    []ReviewClip
	Shots    []ReviewShot
	Sound    ReviewComponent

	AssetSHA256 map[string]string
	AssetPaths  map[string]string // asset id -> project-relative path
	SoundEvents []SoundEvent
	TimeMaps    []TimeMap
	PoseHashes  map[string]string // clip id -> pose hash
}

// ReviewOptions selects the revision inputs a plan is derived from.
type ReviewOptions struct {
	EngineVersion string
	Seed          string
	Settings      map[string]any
	TeamColors    map[string]string
	SoundSettings map[string]any
}

// BuildReviewPlan loads the scene at scenePath, verifies every asset digest
// against the project bytes, samples every clip's selected take at the
// delivery fps, and derives the component keys. projectDir defaults to the
// current directory.
func BuildReviewPlan(scenePath, projectDir string, opts ReviewOptions) (*ReviewPlan, error) {
	if strings.TrimSpace(scenePath) == "" {
		return nil, fail("scene_path", "is required")
	}
	// InspectProject is the byte-aware proof scene3d_inspect publishes:
	// digests verified against the project, selected takes present and
	// fitting. Reusing it keeps review from accepting a revision the
	// player would refuse.
	if _, err := InspectProject(scenePath, projectDir); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(scenePath)
	if err != nil {
		return nil, fail("scene_path", "cannot read scene record: %v", err)
	}
	scene, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if projectDir == "" {
		projectDir = "."
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, fail("project_dir", "cannot resolve project dir: %v", err)
	}
	absScene, err := filepath.Abs(scenePath)
	if err != nil {
		absScene = scenePath
	}

	assetBytes := make(map[string][]byte, len(scene.Assets))
	assetSHA := make(map[string]string, len(scene.Assets))
	assetPaths := make(map[string]string, len(scene.Assets))
	assetKinds := make(map[string]string, len(scene.Assets))
	for i, a := range scene.Assets {
		full := filepath.Join(root, filepath.FromSlash(a.Path))
		if rel, err := filepath.Rel(root, full); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fail(fmt.Sprintf("assets[%d].path", i), "path %q escapes the project", a.Path)
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, fail(fmt.Sprintf("assets[%d].path", i), "cannot read asset %q bytes: %v", a.ID, err)
		}
		assetBytes[a.ID] = b
		assetPaths[a.ID] = a.Path
		assetKinds[a.ID] = a.Kind
		sum := sha256.Sum256(b)
		assetSHA[a.ID] = hex.EncodeToString(sum[:])
	}
	sceneSum := sha256.Sum256(data)

	engineVersion := strings.TrimSpace(opts.EngineVersion)
	if engineVersion == "" {
		engineVersion = DefaultEngineVersion
	}
	settings := cloneMap(opts.Settings)
	if settings == nil {
		settings = map[string]any{}
	}
	teamColors := cloneStringMap(opts.TeamColors)
	if teamColors == nil {
		teamColors = map[string]string{}
	}
	soundSettings := cloneMap(opts.SoundSettings)
	if soundSettings == nil {
		soundSettings = map[string]any{}
	}
	teamNames := make([]string, 0, len(teamColors))
	for name := range teamColors {
		teamNames = append(teamNames, name)
	}
	sort.Strings(teamNames)
	for _, name := range teamNames {
		if strings.TrimSpace(name) == "" {
			return nil, fail("team_colors", "team colour names must be non-empty")
		}
		if !colorRe.MatchString(teamColors[name]) {
			return nil, fail("team_colors."+name, "must be #rrggbb, got %q", teamColors[name])
		}
	}
	if raw, present := soundSettings["gain_db"]; present {
		v, ok := numberValue(raw)
		if !ok || !finiteFloat(v) {
			return nil, fail("sound_settings.gain_db", "must be a finite number, got %v", raw)
		}
	}

	fps := scene.Delivery.FPS
	if raw, present := settings["fps"]; present {
		v, ok := numberValue(raw)
		if !ok || !(v > 0) || v > 240 {
			return nil, fail("settings.fps", "must be a number in (0, 240], got %v", raw)
		}
		fps = v
	}
	width := scene.Delivery.Width
	if raw, present := settings["width"]; present {
		v, ok := numberValue(raw)
		if !ok || v < 1 || v > 7680 || v != float64(int(v)) {
			return nil, fail("settings.width", "must be an integer in 1..7680, got %v", raw)
		}
		width = int(v)
	}
	height := scene.Delivery.Height
	if raw, present := settings["height"]; present {
		v, ok := numberValue(raw)
		if !ok || v < 1 || v > 4320 || v != float64(int(v)) {
			return nil, fail("settings.height", "must be an integer in 1..4320, got %v", raw)
		}
		height = int(v)
	}
	if !(fps > 0) || !finiteFloat(fps) {
		return nil, fail("delivery.fps", "must be positive to sample poses")
	}
	if width <= 0 || height <= 0 {
		return nil, fail("delivery", "width and height must be positive")
	}
	if look := stringSetting(settings, "look", "cyan-grid"); look != "cyan-grid" && look != "cyan-body" && look != "neutral" {
		return nil, fail("settings.look", "unknown look %q (cyan-grid | cyan-body | neutral)", look)
	}
	if scale := stringSetting(settings, "scale", "normalize"); scale != "normalize" && scale != "preserve" {
		return nil, fail("settings.scale", "unknown scale %q (normalize | preserve)", scale)
	}

	plan := &ReviewPlan{
		SceneID: scene.ID, ScenePath: absScene, ProjectDir: root,
		SceneDigest:   hex.EncodeToString(sceneSum[:]),
		EngineVersion: engineVersion, Seed: opts.Seed, Settings: settings,
		TeamColors: teamColors, SoundSettings: soundSettings,
		FPS: fps, Width: width, Height: height, Delivery: scene.Delivery,
		AssetSHA256: assetSHA, AssetPaths: assetPaths,
		SoundEvents: append([]SoundEvent(nil), scene.SoundEvents...),
		TimeMaps:    append([]TimeMap(nil), scene.TimeMaps...),
		PoseHashes:  map[string]string{},
	}

	motions := map[string]*Motion{}
	poseCache := map[string]string{}
	for _, clip := range scene.Clips {
		rc := ReviewClip{Clip: clip, AssetSHA256: assetSHA[clip.AssetID]}
		if clip.AssetID != "" {
			m, ok := motions[clip.AssetID]
			if !ok {
				m, err = ParseMotion(assetBytes[clip.AssetID])
				if err != nil {
					return nil, fail("clips", "clip %q asset %q is not a parseable motion bake: %v", clip.ID, clip.AssetID, err)
				}
				motions[clip.AssetID] = m
			}
			key := clip.ID + "|" + clip.Take + "|" + strconv.FormatFloat(fps, 'f', -1, 64) + "|" + assetSHA[clip.AssetID]
			pose, ok := poseCache[key]
			if !ok {
				pose, err = clipPoseHash(m, clip, fps)
				if err != nil {
					return nil, fail("clips", "clip %q pose hash: %v", clip.ID, err)
				}
				poseCache[key] = pose
			}
			rc.PoseHash = pose
		} else {
			rc.PoseHash, err = hashCanonical(map[string]any{"static_clip": clip.ID, "start": clip.StartFrame, "end": clip.EndFrame})
			if err != nil {
				return nil, fail("clips", "clip %q pose hash: %v", clip.ID, err)
			}
		}
		clipTimeMaps := make([]TimeMap, 0)
		for _, tm := range scene.TimeMaps {
			// A time map with no clip_id applies across the scene, so it is
			// relevant to every clip's bake; a clip-scoped map belongs only
			// to that clip.
			if tm.ClipID == clip.ID || tm.ClipID == "" {
				clipTimeMaps = append(clipTimeMaps, tm)
			}
		}
		bakeInputs := map[string]any{
			"engine_version": engineVersion, "seed": opts.Seed, "scene_id": scene.ID,
			"fps": fps, "clip_id": clip.ID, "actor_id": clip.ActorID,
			"asset_id": clip.AssetID, "asset_sha256": rc.AssetSHA256, "take": clip.Take,
			"start_frame": clip.StartFrame, "end_frame": clip.EndFrame,
			"source_start_frame": clip.SourceStartFrame, "source_end_frame": clip.SourceEndFrame,
			"time_maps": clipTimeMaps, "bake_settings": settings["bake"],
		}
		bakeKey, err := hashCanonical(bakeInputs)
		if err != nil {
			return nil, fail("clips", "clip %q bake key: %v", clip.ID, err)
		}
		rc.Bake = ReviewComponent{ID: "bake:" + clip.ID, Kind: "bake", Key: bakeKey, Inputs: bakeInputs, PoseHash: rc.PoseHash}
		plan.Clips = append(plan.Clips, rc)
		plan.PoseHashes[clip.ID] = rc.PoseHash
	}
	clipByID := map[string]ReviewClip{}
	for _, c := range plan.Clips {
		clipByID[c.Clip.ID] = c
	}
	cameraByID := map[string]*Camera{}
	for i := range scene.Cameras {
		cameraByID[scene.Cameras[i].ID] = &scene.Cameras[i]
	}
	pictureSettings := cloneMap(settings)
	for _, key := range []string{"sound", "overlay", "bake", "team_colors"} {
		delete(pictureSettings, key)
	}
	pictureSettings["width"] = width
	pictureSettings["height"] = height
	pictureSettings["fps"] = fps
	pictureSettings["look"] = stringSetting(settings, "look", "cyan-grid")
	pictureSettings["scale"] = stringSetting(settings, "scale", "normalize")
	overlaySettings := map[string]any{
		"width": width, "height": height, "fps": fps,
		"overlay": settings["overlay"],
	}
	for _, shot := range scene.Shots {
		rs := ReviewShot{Shot: shot, Camera: cameraByID[shot.CameraID], Frames: shot.EndFrame - shot.StartFrame}
		if rs.Frames <= 0 {
			return nil, fail("shots", "shot %q has an empty range", shot.ID)
		}
		shotPose := make([]string, 0, len(shot.ClipIDs))
		clipAssets := map[string]string{}
		clipKeys := make([]map[string]any, 0, len(shot.ClipIDs))
		for _, id := range shot.ClipIDs {
			rc, ok := clipByID[id]
			if !ok {
				return nil, fail("shots", "shot %q names unknown clip %q", shot.ID, id)
			}
			rs.Clips = append(rs.Clips, rc)
			shotPose = append(shotPose, id+"="+rc.PoseHash)
			if rc.Clip.AssetID != "" {
				clipAssets[id] = rc.AssetSHA256
			}
			clipKeys = append(clipKeys, map[string]any{
				"id": id, "asset_id": rc.Clip.AssetID, "asset_sha256": rc.AssetSHA256,
				"take": rc.Clip.Take, "start_frame": rc.Clip.StartFrame, "end_frame": rc.Clip.EndFrame,
				"bake_key": rc.Bake.Key, "pose_hash": rc.PoseHash,
			})
		}
		sort.Strings(shotPose)
		rs.PoseHash, err = hashCanonical(map[string]any{"shot": shot.ID, "clips": shotPose})
		if err != nil {
			return nil, fail("shots", "shot %q pose hash: %v", shot.ID, err)
		}
		shotActors := map[string]Actor{}
		actorIDs := map[string]bool{}
		for _, c := range rs.Clips {
			actorIDs[c.Clip.ActorID] = true
		}
		for _, a := range scene.Actors {
			if actorIDs[a.ID] {
				shotActors[a.ID] = a
			}
		}
		shotPaths := make([]Path, 0)
		for _, p := range scene.Paths {
			if actorIDs[p.ActorID] {
				shotPaths = append(shotPaths, p)
			}
		}
		shotMaterials := make([]Material, 0)
		for _, m := range scene.Materials {
			used := m.AssetID != "" && clipAssets[m.AssetID] != ""
			if !used {
				for _, a := range shotActors {
					for _, id := range a.MaterialIDs {
						if id == m.ID {
							used = true
						}
					}
				}
			}
			if used {
				shotMaterials = append(shotMaterials, m)
			}
		}
		shotInputs := map[string]any{
			"engine_version": engineVersion, "seed": opts.Seed, "scene_id": scene.ID,
			"shot": shot, "camera": rs.Camera, "clips": clipKeys, "clip_assets": clipAssets,
			"actors": shotActors, "paths": shotPaths, "materials": shotMaterials,
			"pose_hash": rs.PoseHash, "picture_settings": pictureSettings,
		}
		shotKey, err := hashCanonical(shotInputs)
		if err != nil {
			return nil, fail("shots", "shot %q frame key: %v", shot.ID, err)
		}
		rs.ShotFrames = ReviewComponent{ID: "shot_frames:" + shot.ID, Kind: "shot_frames", Key: shotKey, Inputs: shotInputs, PoseHash: rs.PoseHash}
		overlayInputs := map[string]any{
			"engine_version": engineVersion, "seed": opts.Seed, "scene_id": scene.ID,
			"shot_id": shot.ID, "pose_hash": rs.PoseHash,
			"team_colors": teamColors, "overlay_settings": overlaySettings,
		}
		overlayKey, err := hashCanonical(overlayInputs)
		if err != nil {
			return nil, fail("shots", "shot %q overlay key: %v", shot.ID, err)
		}
		rs.Overlay = ReviewComponent{ID: "overlay:" + shot.ID, Kind: "overlay", Key: overlayKey, Inputs: overlayInputs, PoseHash: rs.PoseHash}
		plan.Shots = append(plan.Shots, rs)
	}

	for _, ev := range scene.SoundEvents {
		if ev.AssetID == "" {
			continue
		}
		if kind := assetKinds[ev.AssetID]; kind != "audio" {
			return nil, fail("sound_events", "sound event %q references asset %q of kind %q, want audio", ev.ID, ev.AssetID, kind)
		}
		if _, ok := assetSHA[ev.AssetID]; !ok {
			return nil, fail("sound_events", "sound event %q references unknown asset %q", ev.ID, ev.AssetID)
		}
	}
	events := append([]SoundEvent(nil), scene.SoundEvents...)
	sort.Slice(events, func(i, j int) bool {
		if events[i].ID != events[j].ID {
			return events[i].ID < events[j].ID
		}
		return events[i].Frame < events[j].Frame
	})
	soundAssets := map[string]string{}
	for _, e := range events {
		if e.AssetID != "" {
			soundAssets[e.AssetID] = assetSHA[e.AssetID]
		}
	}
	soundInputs := map[string]any{
		"engine_version": engineVersion, "seed": opts.Seed, "scene_id": scene.ID,
		"sound_events": events, "audio_assets": soundAssets, "sound_settings": soundSettings,
		"fps": fps, "delivery_start_frame": scene.Delivery.StartFrame,
		"delivery_end_frame": scene.Delivery.EndFrame,
	}
	soundKey, err := hashCanonical(soundInputs)
	if err != nil {
		return nil, fail("sound_events", "sound key: %v", err)
	}
	plan.Sound = ReviewComponent{ID: "sound", Kind: "sound", Key: soundKey, Inputs: soundInputs}
	return plan, nil
}

func clipPoseHash(m *Motion, clip Clip, fps float64) (string, error) {
	if clip.Take == "" {
		return "", fmt.Errorf("clip %q selects no take", clip.ID)
	}
	if _, err := m.Duration(clip.Take); err != nil {
		return "", err
	}
	start := 0
	if clip.SourceStartFrame != nil {
		start = *clip.SourceStartFrame
	}
	span := clip.EndFrame - clip.StartFrame
	if span <= 0 {
		return "", fmt.Errorf("clip %q has an empty range", clip.ID)
	}
	h := sha256.New()
	for f := 0; f < span; f++ {
		t := float64(start+f) / fps
		pose, err := m.Sample(clip.Take, t)
		if err != nil {
			return "", err
		}
		names := make([]string, 0, len(pose))
		for name := range pose {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintf(h, "frame=%d;t=%.6f\n", f, t)
		for _, name := range names {
			p := pose[name]
			fmt.Fprintf(h, "%s|%.6f,%.6f,%.6f|%.6f,%.6f,%.6f,%.6f\n",
				name,
				round6(p.Position[0]), round6(p.Position[1]), round6(p.Position[2]),
				round6(p.Rotation[0]), round6(p.Rotation[1]), round6(p.Rotation[2]), round6(p.Rotation[3]))
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func round6(v float64) float64 {
	if v == 0 {
		return 0
	}
	return float64(int64(v*1e6+sign(v)*0.5)) / 1e6
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func hashCanonical(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("canonical JSON: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func finiteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func stringSetting(m map[string]any, key, fallback string) string {
	if v, ok := m[key].(string); ok && v != "" {
		return v
	}
	return fallback
}

// ReviewEntry is the durable metadata of one cached component.
type ReviewEntry struct {
	ComponentID string         `json:"component_id"`
	Kind        string         `json:"kind"`
	Key         string         `json:"key"`
	Inputs      map[string]any `json:"inputs"`
	Artifact    string         `json:"artifact"`
	SHA256      string         `json:"sha256"`
	SizeBytes   int64          `json:"size_bytes"`
	PoseHash    string         `json:"pose_hash,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
	UpdatedAt   string         `json:"updated_at"`
}

// ReviewComponentState is inspection's view of one component.
type ReviewComponentState struct {
	ComponentID   string         `json:"component_id"`
	Kind          string         `json:"kind"`
	Key           string         `json:"key"`
	Hit           bool           `json:"hit"`
	Stale         bool           `json:"stale"`
	PreviousKey   string         `json:"previous_key,omitempty"`
	InvalidatedBy []string       `json:"invalidated_by"`
	Artifact      string         `json:"artifact,omitempty"`
	SHA256        string         `json:"sha256,omitempty"`
	SizeBytes     int64          `json:"size_bytes,omitempty"`
	PoseHash      string         `json:"pose_hash,omitempty"`
	Inputs        map[string]any `json:"inputs"`
}

type reviewIndex struct {
	ComponentID string         `json:"component_id"`
	Kind        string         `json:"kind"`
	Key         string         `json:"key"`
	Inputs      map[string]any `json:"inputs"`
	Artifact    string         `json:"artifact"`
	SHA256      string         `json:"sha256"`
	UpdatedAt   string         `json:"updated_at"`
}

// ReviewCache is a directory of independently keyed component entries and
// resumable render jobs.
type ReviewCache struct{ Dir string }

func NewReviewCache(dir string) *ReviewCache {
	if dir == "" {
		dir = filepath.Join(".facet", "scene3d-review")
	}
	return &ReviewCache{Dir: dir}
}

func (c *ReviewCache) componentDir(kind, key string) string {
	return filepath.Join(c.Dir, "components", kind, key)
}

func (c *ReviewCache) metaPath(kind, key string) string {
	return filepath.Join(c.componentDir(kind, key), "meta.json")
}

func (c *ReviewCache) indexPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(c.Dir, "index", hex.EncodeToString(sum[:])[:24]+".json")
}

// Lookup returns a cache hit only when the entry's artifact exists and its
// bytes still match the recorded digest. A corrupt or missing artifact is a
// miss and names the reason, never a silent hit.
func (c *ReviewCache) Lookup(comp ReviewComponent) (*ReviewEntry, bool, string, error) {
	data, err := os.ReadFile(c.metaPath(comp.Kind, comp.Key))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, "", nil
		}
		return nil, false, "", err
	}
	var e ReviewEntry
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, false, "meta_corrupt", nil
	}
	if e.Key != comp.Key || e.Kind != comp.Kind || e.Artifact == "" {
		return &e, false, "meta_corrupt", nil
	}
	full := filepath.Join(c.componentDir(comp.Kind, comp.Key), e.Artifact)
	sum, size, err := fileSHA256(full)
	if err != nil {
		if os.IsNotExist(err) {
			return &e, false, "artifact_missing", nil
		}
		return &e, false, "artifact_corrupt", nil
	}
	if sum != e.SHA256 || size != e.SizeBytes {
		return &e, false, "artifact_corrupt", nil
	}
	return &e, true, "", nil
}

// Commit copies artifactPath into the component entry, publishes it
// atomically and records the entry and its index.
func (c *ReviewCache) Commit(comp ReviewComponent, artifactPath, artifactName string, extra map[string]any) (*ReviewEntry, error) {
	if artifactName == "" || filepath.Base(artifactName) != artifactName || strings.ContainsAny(artifactName, `/\`) {
		return nil, fmt.Errorf("review cache: unsafe artifact name %q", artifactName)
	}
	dir := c.componentDir(comp.Kind, comp.Key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(dir, ".artifact-*")
	if err != nil {
		return nil, err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	src, err := os.Open(artifactPath)
	if err != nil {
		temp.Close()
		return nil, err
	}
	_, copyErr := io.Copy(temp, src)
	src.Close()
	if copyErr != nil {
		temp.Close()
		return nil, copyErr
	}
	if err := temp.Close(); err != nil {
		return nil, err
	}
	dest := filepath.Join(dir, artifactName)
	if err := replaceFileAtomic(tempName, dest); err != nil {
		return nil, err
	}
	sum, size, err := fileSHA256(dest)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	e := &ReviewEntry{
		ComponentID: comp.ID, Kind: comp.Kind, Key: comp.Key, Inputs: comp.Inputs,
		Artifact: artifactName, SHA256: sum, SizeBytes: size, PoseHash: comp.PoseHash,
		Extra: extra, UpdatedAt: now,
	}
	if err := writeJSONAtomic(c.metaPath(comp.Kind, comp.Key), e); err != nil {
		return nil, err
	}
	idx := reviewIndex{ComponentID: comp.ID, Kind: comp.Kind, Key: comp.Key, Inputs: comp.Inputs, Artifact: artifactName, SHA256: sum, UpdatedAt: now}
	if err := writeJSONAtomic(c.indexPath(comp.ID), idx); err != nil {
		return nil, err
	}
	return e, nil
}

// Inspect reports whether a component's current key is present and, when it
// is not, why it changed from the last key this cache saw for that component.
func (c *ReviewCache) Inspect(comp ReviewComponent) ReviewComponentState {
	state := ReviewComponentState{
		ComponentID: comp.ID, Kind: comp.Kind, Key: comp.Key,
		InvalidatedBy: []string{}, PoseHash: comp.PoseHash, Inputs: comp.Inputs,
	}
	e, hit, corrupt, lookupErr := c.Lookup(comp)
	if lookupErr != nil && corrupt == "" {
		corrupt = "meta_unreadable"
	}
	if hit {
		state.Hit = true
		state.Artifact = filepath.Join(c.componentDir(comp.Kind, comp.Key), e.Artifact)
		state.SHA256 = e.SHA256
		state.SizeBytes = e.SizeBytes
		if e.PoseHash != "" {
			state.PoseHash = e.PoseHash
		}
	} else {
		if e != nil && e.Artifact != "" {
			state.Artifact = filepath.Join(c.componentDir(comp.Kind, comp.Key), e.Artifact)
			state.SHA256 = e.SHA256
			state.SizeBytes = e.SizeBytes
		}
		if corrupt != "" {
			state.Stale = true
			state.InvalidatedBy = []string{corrupt}
		}
	}
	data, err := os.ReadFile(c.indexPath(comp.ID))
	if err != nil {
		return state
	}
	var idx reviewIndex
	if json.Unmarshal(data, &idx) != nil || idx.Key == "" {
		return state
	}
	state.PreviousKey = idx.Key
	if idx.Key != comp.Key {
		state.Stale = true
		reasons := changedInputKeys(idx.Inputs, comp.Inputs)
		if corrupt != "" {
			reasons = append(reasons, corrupt)
		}
		state.InvalidatedBy = reasons
	} else if !state.Hit && corrupt == "" {
		// The index recorded this exact key, so the component entry itself
		// disappeared rather than never having been cached.
		state.Stale = true
		state.InvalidatedBy = []string{"component_missing"}
	}
	return state
}

func changedInputKeys(previous, current map[string]any) []string {
	seen := map[string]bool{}
	for k := range previous {
		seen[k] = true
	}
	for k := range current {
		seen[k] = true
	}
	changed := make([]string, 0, len(seen))
	for k := range seen {
		prev, prevOK := previous[k]
		cur, curOK := current[k]
		if prevOK != curOK {
			changed = append(changed, k)
			continue
		}
		a, _ := json.Marshal(prev)
		b, _ := json.Marshal(cur)
		if string(a) != string(b) {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed
}

var reviewJobIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidReviewJobID reports whether id is safe to use as a cache filename.
func ValidReviewJobID(id string) bool { return reviewJobIDRe.MatchString(id) }

// ReviewJob is a resumable frame-range composition. CompletedChunks are
// chunk indexes whose video chunk exists and may be reused on resume.
type ReviewJob struct {
	JobID           string            `json:"job_id"`
	RequestID       string            `json:"request_id"`
	OutputPath      string            `json:"output_path"`
	ScenePath       string            `json:"scene_path,omitempty"`
	ProjectDir      string            `json:"project_dir,omitempty"`
	CacheDir        string            `json:"cache_dir,omitempty"`
	EngineVersion   string            `json:"engine_version,omitempty"`
	Seed            string            `json:"seed,omitempty"`
	Settings        map[string]any    `json:"settings,omitempty"`
	TeamColors      map[string]string `json:"team_colors,omitempty"`
	SoundSettings   map[string]any    `json:"sound_settings,omitempty"`
	ShotID          string            `json:"shot_id"`
	FromFrame       int               `json:"from_frame"`
	ToFrame         int               `json:"to_frame"`
	TotalFrames     int               `json:"total_frames"`
	ChunkSize       int               `json:"chunk_size"`
	CompletedChunks []int             `json:"completed_chunks"`
	Status          string            `json:"status"` // running, cancelled, completed, failed
	Error           string            `json:"error,omitempty"`
	OutputSHA256    string            `json:"output_sha256,omitempty"`
	Keys            map[string]string `json:"keys,omitempty"`
	UpdatedAt       string            `json:"updated_at"`
}

func (c *ReviewCache) jobsDir() string               { return filepath.Join(c.Dir, "jobs") }
func (c *ReviewCache) JobDir(id string) string       { return filepath.Join(c.jobsDir(), id) }
func (c *ReviewCache) JobStatePath(id string) string { return filepath.Join(c.jobsDir(), id+".json") }
func (c *ReviewCache) JobCancelPath(id string) string {
	return filepath.Join(c.jobsDir(), id+".cancel")
}
func (c *ReviewCache) JobChunkPath(id string, index int) string {
	return filepath.Join(c.JobDir(id), fmt.Sprintf("chunk-%06d.mp4", index))
}

func (c *ReviewCache) LoadJob(id string) (*ReviewJob, error) {
	if !ValidReviewJobID(id) {
		return nil, fmt.Errorf("invalid review job id %q", id)
	}
	data, err := os.ReadFile(c.JobStatePath(id))
	if err != nil {
		return nil, err
	}
	var j ReviewJob
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, err
	}
	return &j, nil
}

func (c *ReviewCache) SaveJob(j *ReviewJob) error {
	if !ValidReviewJobID(j.JobID) {
		return fmt.Errorf("invalid review job id %q", j.JobID)
	}
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := os.MkdirAll(c.jobsDir(), 0o755); err != nil {
		return err
	}
	return writeJSONAtomic(c.JobStatePath(j.JobID), j)
}

// RequestCancel writes the cross-process cancel marker for a job.
func (c *ReviewCache) RequestCancel(id string) error {
	if !ValidReviewJobID(id) {
		return fmt.Errorf("invalid review job id %q", id)
	}
	if err := os.MkdirAll(c.jobsDir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.JobCancelPath(id), []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
}

func (c *ReviewCache) CancelRequested(id string) bool {
	if !ValidReviewJobID(id) {
		return false
	}
	_, err := os.Stat(c.JobCancelPath(id))
	return err == nil
}

func (c *ReviewCache) ClearCancel(id string) error {
	if !ValidReviewJobID(id) {
		return fmt.Errorf("invalid review job id %q", id)
	}
	err := os.Remove(c.JobCancelPath(id))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	f, err := os.CreateTemp(filepath.Dir(path), ".json-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return replaceFileAtomic(temp, path)
}

// replaceFileAtomic publishes temp at path, preserving the old file if the
// replacement fails. On Windows os.Rename cannot overwrite an existing file,
// so the existing file is first moved aside to a same-directory backup and
// restored when the new file cannot be moved in.
func replaceFileAtomic(temp, path string) error {
	if err := os.Rename(temp, path); err == nil {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return os.Rename(temp, path)
		}
		return err
	}
	backup, err := os.CreateTemp(filepath.Dir(path), ".backup-*")
	if err != nil {
		return err
	}
	backupName := backup.Name()
	if err := backup.Close(); err != nil {
		_ = os.Remove(backupName)
		return err
	}
	if err := os.Remove(backupName); err != nil {
		return err
	}
	if err := os.Rename(path, backupName); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		if rollbackErr := os.Rename(backupName, path); rollbackErr != nil {
			return fmt.Errorf("%v (restoring the previous file also failed: %v)", err, rollbackErr)
		}
		return err
	}
	_ = os.Remove(backupName)
	return nil
}
