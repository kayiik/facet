package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kayiik/facet/internal/recipes"
	"github.com/kayiik/facet/internal/scene3d"
)

// scene3d_review is the shared CLI/MCP/App route for the 3D player's
// component cache and review workflow (facet#132). Bakes, shot frames,
// overlays and sound are cached separately by their derived keys; the
// same executor offers inspection, preview, warm-vs-clean diff, resumable
// frame-range composition with cross-process cancel, and resume.
//
// Picture rendering uses only the installed scene-player recipe through
// the native canvas-frame route (packaging a tracked .gltf rig into the
// self-contained .glb the recipe requires); overlay and sound are native
// FFmpeg layers over that cached picture, never a second renderer.

type scene3dReviewRequest struct {
	Operation      string            `json:"operation"`
	ScenePath      string            `json:"scene_path,omitempty"`
	ProjectDir     string            `json:"project_dir,omitempty"`
	CacheDir       string            `json:"cache_dir,omitempty"`
	EngineVersion  string            `json:"engine_version,omitempty"`
	Seed           string            `json:"seed,omitempty"`
	Settings       map[string]any    `json:"settings,omitempty"`
	TeamColors     map[string]string `json:"team_colors,omitempty"`
	SoundSettings  map[string]any    `json:"sound_settings,omitempty"`
	ShotID         string            `json:"shot_id,omitempty"`
	OutputPath     string            `json:"output_path,omitempty"`
	FromFrame      *int              `json:"from_frame,omitempty"`
	ToFrame        *int              `json:"to_frame,omitempty"`
	JobID          string            `json:"job_id,omitempty"`
	ChunkSize      int               `json:"chunk_size,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

type reviewCounts struct {
	Hits   int
	Misses int
}

func (c *reviewCounts) add(hit bool) {
	if hit {
		c.Hits++
	} else {
		c.Misses++
	}
}

func doScene3DReviewContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r scene3dReviewRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	operation := strings.ToLower(strings.TrimSpace(r.Operation))
	if operation == "" {
		return nil, nil, failure("invalid_request", "operation is required: inspect, preview, diff, frame_range, cancel or resume", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"scene3d_review_" + operation}), nil, nil
	}
	switch operation {
	case "cancel":
		return reviewCancel(ctx, r)
	case "resume":
		return reviewResume(ctx, r)
	case "inspect":
		return reviewInspect(ctx, r)
	case "preview":
		return reviewPreview(ctx, r)
	case "diff":
		return reviewDiff(ctx, r)
	case "frame_range":
		return reviewFrameRange(ctx, r)
	default:
		return nil, nil, failure("invalid_request", fmt.Sprintf("unknown operation %q; want inspect, preview, diff, frame_range, cancel or resume", r.Operation), nil)
	}
}

func reviewSeed(r scene3dReviewRequest) string {
	if strings.TrimSpace(r.Seed) != "" {
		return r.Seed
	}
	return "scene-player-1"
}

func reviewOptions(r scene3dReviewRequest, engine string) scene3d.ReviewOptions {
	return scene3d.ReviewOptions{
		EngineVersion: engine,
		Seed:          reviewSeed(r),
		Settings:      cloneReviewMap(r.Settings),
		TeamColors:    cloneReviewColors(r.TeamColors),
		SoundSettings: cloneReviewMap(r.SoundSettings),
	}
}

func cloneReviewMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneReviewColors(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// installedScenePlayer locates the installed scene-player pack recipe
// directory and derives its engine identity from both the declared
// version and a digest of every file in the recipe directory. A declared
// version alone is not enough: an implementation edit at the same version
// must still invalidate every cache key, so the identity is
// "scene-player@<version>+sha256:<implementation digest>".
func installedScenePlayer() (recipeDir, version string, err error) {
	root := recipes.Dir()
	if root == "" {
		return "", "", fmt.Errorf("Facet home is not available")
	}
	preferred := []string{"scene-player@0.3.0", "scene-player@0.2.0"}
	candidates := make([]string, 0, 2)
	seen := map[string]bool{}
	for _, name := range preferred {
		base := filepath.Join(root, name)
		if info, statErr := os.Stat(base); statErr == nil && info.IsDir() {
			candidates = append(candidates, base)
			seen[name] = true
		}
	}
	if entries, readErr := os.ReadDir(root); readErr == nil {
		var others []string
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), "scene-player@") && !seen[e.Name()] {
				others = append(others, filepath.Join(root, e.Name()))
			}
		}
		sort.Strings(others)
		candidates = append(candidates, others...)
	}
	for _, base := range candidates {
		dir := filepath.Join(base, "scene-player")
		data, readErr := os.ReadFile(filepath.Join(dir, "recipe.json"))
		if readErr != nil {
			continue
		}
		var manifest struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &manifest) != nil {
			continue
		}
		if manifest.Version == "" {
			manifest.Version = strings.TrimPrefix(filepath.Base(base), "scene-player@")
		}
		if manifest.Version == "" {
			manifest.Version = "0.2.0"
		}
		digest, hashErr := recipeContentDigest(dir)
		if hashErr != nil {
			return "", "", fmt.Errorf("cannot hash installed scene-player recipe %s: %w", dir, hashErr)
		}
		return dir, "scene-player@" + manifest.Version + "+sha256:" + digest, nil
	}
	return "", "", fmt.Errorf("scene-player recipe is not installed (checked %s)", root)
}

// recipeContentDigest hashes the sorted relative path, byte length and
// exact bytes of every regular file in the installed recipe directory.
// The digest is content-addressed and independent of filesystem order.
func recipeContentDigest(dir string) (string, error) {
	var files []string
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular recipe entry %s", path)
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, rel)
		return nil
	}); err != nil {
		return "", err
	}
	sort.Strings(files)
	h := sha256.New()
	for _, rel := range files {
		data, readErr := os.ReadFile(filepath.Join(dir, rel))
		if readErr != nil {
			return "", readErr
		}
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(data))
		if _, err := h.Write(data); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func reviewEngineVersion(requested string) string {
	_, installed, installedErr := installedScenePlayer()
	if v := strings.TrimSpace(requested); v != "" {
		// Naming the installed engine's declared base version still keys
		// against the implementation that will actually run, so callers
		// cannot bypass the content digest by pinning the version string.
		if installedErr == nil && installed != "" && strings.HasPrefix(installed, v+"+") {
			return installed
		}
		return v
	}
	if installedErr == nil && installed != "" {
		return installed
	}
	return scene3d.DefaultEngineVersion
}

func reviewCacheDir(ctx context.Context, r scene3dReviewRequest) string {
	if strings.TrimSpace(r.CacheDir) != "" {
		return r.CacheDir
	}
	return defaultOutput(ctx, filepath.Join(".facet", "scene3d-review"))
}

func reviewPlanFor(ctx context.Context, r scene3dReviewRequest, engine string) (*scene3d.ReviewPlan, error) {
	if strings.TrimSpace(r.ScenePath) == "" {
		return nil, failure("invalid_request", "scene_path is required", nil)
	}
	projectDir := r.ProjectDir
	if strings.TrimSpace(projectDir) == "" {
		if dir := workDirOf(ctx); dir != "" {
			projectDir = dir
		}
	}
	plan, err := scene3d.BuildReviewPlan(r.ScenePath, projectDir, reviewOptions(r, engine))
	if err != nil {
		return nil, failure("invalid_request", err.Error(), nil)
	}
	return plan, nil
}

func reviewShot(plan *scene3d.ReviewPlan, shotID string) (*scene3d.ReviewShot, error) {
	if len(plan.Shots) == 0 {
		return nil, failure("invalid_request", "scene has no shots", nil)
	}
	if strings.TrimSpace(shotID) == "" {
		return &plan.Shots[0], nil
	}
	for i := range plan.Shots {
		if plan.Shots[i].Shot.ID == shotID {
			return &plan.Shots[i], nil
		}
	}
	return nil, failure("invalid_request", fmt.Sprintf("shot_id %q is not in the scene", shotID), nil)
}

// readScenePlayerManifest reads the installed recipe's declared base version
// and props schema. The version is reported as the pack-qualified name
// (scene-player@<version>) so refusals name the recipe the person actually has.
func readScenePlayerManifest(recipeDir string) (version string, props map[string]any, err error) {
	data, err := os.ReadFile(filepath.Join(recipeDir, "recipe.json"))
	if err != nil {
		return "", nil, err
	}
	var manifest struct {
		Version     string `json:"version"`
		PropsSchema struct {
			Properties map[string]any `json:"properties"`
		} `json:"props_schema"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", nil, err
	}
	version = strings.TrimSpace(manifest.Version)
	if version == "" {
		version = "0.2.0"
	}
	return "scene-player@" + version, manifest.PropsSchema.Properties, nil
}

// reviewShotNeedsCameraFraming reports whether the shot's camera states an
// explicit position, focal length or look-at actor. A camera record with none
// of them is the legacy/default camera and renders unchanged on 0.2.0.
func reviewShotNeedsCameraFraming(shot *scene3d.ReviewShot) bool {
	if shot == nil || shot.Camera == nil {
		return false
	}
	cam := shot.Camera
	return cam.Position != nil || cam.FocalLengthMM > 0 || cam.LookAtActorID != ""
}

// checkReviewShotDirectorSupport refuses explicit camera framing when the
// installed scene-player recipe has no director props to carry it. Released
// scene-player@0.2.0 ignores cuts/cameraTrack/lookTrack/lens; rendering the
// shot anyway would silently produce an unchanged picture for every camera
// edit. The refusal is named so CLI, MCP and App all report which engine is
// installed and which one is required.
func checkReviewShotDirectorSupport(shot *scene3d.ReviewShot) error {
	if !reviewShotNeedsCameraFraming(shot) {
		return nil
	}
	dir, _, err := installedScenePlayer()
	if err != nil {
		return failure("dependency_missing", err.Error(), map[string]any{
			"feature": "camera_framing", "refusal": "camera_framing_requires_scene_player_0.3.0",
			"required_engine": "scene-player@0.3.0",
		})
	}
	installed, props, err := readScenePlayerManifest(dir)
	if err != nil {
		return failure("dependency_missing", "installed scene-player recipe manifest cannot be read: "+err.Error(), map[string]any{
			"feature": "camera_framing", "refusal": "camera_framing_requires_scene_player_0.3.0",
			"required_engine": "scene-player@0.3.0",
		})
	}
	var missing []string
	if _, ok := props["cuts"]; !ok {
		missing = append(missing, "cuts")
	}
	if _, ok := props["lens"]; !ok {
		missing = append(missing, "lens")
	}
	if len(missing) == 0 {
		return nil
	}
	camID := ""
	if shot.Camera != nil {
		camID = shot.Camera.ID
	}
	return failure("dependency_missing",
		fmt.Sprintf("shot %q asks camera %q for explicit framing (position, focal_length_mm or look_at_actor_id), but the installed %s recipe lacks the cuts/lens director props needed to honor it; camera framing requires scene-player@0.3.0 (candidate recipes PR #18)", shot.Shot.ID, camID, installed),
		map[string]any{
			"feature":          "camera_framing",
			"refusal":          "camera_framing_requires_scene_player_0.3.0",
			"shot_id":          shot.Shot.ID,
			"camera_id":        camID,
			"installed_engine": installed,
			"required_engine":  "scene-player@0.3.0",
			"missing_props":    missing,
			"remedy":           "install scene-player@0.3.0 with cuts/lens director props, or remove explicit camera position, focal_length_mm and look_at_actor_id from the shot camera",
		})
}

func reviewComponents(plan *scene3d.ReviewPlan) []scene3d.ReviewComponent {
	out := make([]scene3d.ReviewComponent, 0, len(plan.Clips)+len(plan.Shots)*2+1)
	for _, c := range plan.Clips {
		out = append(out, c.Bake)
	}
	for _, s := range plan.Shots {
		out = append(out, s.ShotFrames, s.Overlay)
	}
	out = append(out, plan.Sound)
	return out
}

func reviewKeyMap(plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot) map[string]any {
	keys := map[string]any{}
	for _, c := range plan.Clips {
		keys[c.Bake.ID] = c.Bake.Key
	}
	for _, s := range plan.Shots {
		keys[s.ShotFrames.ID] = s.ShotFrames.Key
		keys[s.Overlay.ID] = s.Overlay.Key
	}
	keys[plan.Sound.ID] = plan.Sound.Key
	return keys
}

func reviewComponentMaps(cache *scene3d.ReviewCache, plan *scene3d.ReviewPlan) ([]any, bool, int, int) {
	comps := reviewComponents(plan)
	out := make([]any, 0, len(comps))
	allHit := true
	stale := 0
	for _, comp := range comps {
		state := cache.Inspect(comp)
		if !state.Hit || state.Stale {
			allHit = false
		}
		if state.Stale {
			stale++
		}
		item := map[string]any{
			"component_id": state.ComponentID, "kind": state.Kind, "key": state.Key,
			"hit": state.Hit, "stale": state.Stale, "invalidated_by": nonNilStrings(state.InvalidatedBy),
			"inputs": state.Inputs,
		}
		if state.PreviousKey != "" {
			item["previous_key"] = state.PreviousKey
		}
		if state.Artifact != "" {
			item["artifact"] = state.Artifact
		}
		if state.SHA256 != "" {
			item["sha256"] = state.SHA256
		}
		if state.SizeBytes > 0 {
			item["size_bytes"] = state.SizeBytes
		}
		if state.PoseHash != "" {
			item["pose_hash"] = state.PoseHash
		}
		out = append(out, item)
	}
	return out, allHit, stale, len(comps)
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func reviewPlanFields(result map[string]any, plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot) {
	result["scene_id"] = plan.SceneID
	result["engine_version"] = plan.EngineVersion
	result["seed"] = plan.Seed
	result["keys"] = reviewKeyMap(plan, shot)
	poseHashes := map[string]any{}
	for k, v := range plan.PoseHashes {
		poseHashes[k] = v
	}
	result["pose_hashes"] = poseHashes
	if shot != nil {
		result["shot_id"] = shot.Shot.ID
	}
}

func reviewInspect(ctx context.Context, r scene3dReviewRequest) (any, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	engine := reviewEngineVersion(r.EngineVersion)
	plan, err := reviewPlanFor(ctx, r, engine)
	if err != nil {
		return nil, nil, err
	}
	cache := scene3d.NewReviewCache(reviewCacheDir(ctx, r))
	components, allHit, staleCount, total := reviewComponentMaps(cache, plan)
	hits := 0
	for _, item := range components {
		if m, ok := item.(map[string]any); ok {
			if hit, _ := m["hit"].(bool); hit {
				hits++
			}
		}
	}
	shots := make([]any, 0, len(plan.Shots))
	for _, s := range plan.Shots {
		shots = append(shots, map[string]any{
			"id": s.Shot.ID, "camera_id": s.Shot.CameraID,
			"start_frame": s.Shot.StartFrame, "end_frame": s.Shot.EndFrame,
			"frames": s.Frames, "pose_hash": s.PoseHash,
			"shot_frames_key": s.ShotFrames.Key, "overlay_key": s.Overlay.Key,
			"camera": cameraMap(s.Camera),
		})
	}
	result := map[string]any{
		"operation": "inspect", "status": "completed",
		"scene_id": plan.SceneID,
		"fps":      plan.FPS, "width": plan.Width, "height": plan.Height,
		"components": components, "all_hit": allHit,
		"cache_hits": hits, "cache_misses": total - hits, "stale_components": staleCount,
		"shots": shots, "team_colors": plan.TeamColors,
		"delivery": map[string]any{
			"fps": plan.Delivery.FPS, "width": plan.Delivery.Width, "height": plan.Delivery.Height,
			"start_frame": plan.Delivery.StartFrame, "end_frame": plan.Delivery.EndFrame,
		},
	}
	reviewPlanFields(result, plan, nil)
	return result, nil, nil
}

func cameraMap(cam *scene3d.Camera) any {
	if cam == nil {
		return nil
	}
	return map[string]any{
		"id": cam.ID, "focal_length_mm": cam.FocalLengthMM,
		"position": cam.Position, "look_at_actor_id": cam.LookAtActorID,
	}
}

type reviewRuntime struct {
	recipeDir string
	ffmpeg    string
	browser   string
}

func requireReviewRuntime() (*reviewRuntime, error) {
	dir, _, err := installedScenePlayer()
	if err != nil {
		return nil, failure("dependency_missing", err.Error(), nil)
	}
	if _, err := lookPath("node"); err != nil {
		return nil, failure("dependency_missing", "node is required to render the 3D player", nil)
	}
	browser := findBrowserExecutable()
	if browser == "" {
		return nil, failure("dependency_missing", "a Chromium browser is required to render the 3D player; install Facet's browser component", nil)
	}
	ffmpeg, err := lookPath("ffmpeg")
	if err != nil {
		return nil, failure("dependency_missing", "ffmpeg is required to compose the 3D player", nil)
	}
	return &reviewRuntime{recipeDir: dir, ffmpeg: ffmpeg, browser: browser}, nil
}

func reviewTimeout(r scene3dReviewRequest) (time.Duration, error) {
	return positiveTimeout(r.TimeoutSeconds, 1800)
}

// ensureReviewBake stores the bake component's artifact. The bake key
// covers the clip definition, time maps, asset digest, engine, seed and
// bake settings. For a motion clip the artifact is the self-contained GLB
// carrying only the selected take, which shot rendering consumes instead
// of repacking the source asset; a static clip records its metadata.
func ensureReviewBake(plan *scene3d.ReviewPlan, clip scene3d.ReviewClip, cache *scene3d.ReviewCache) (string, bool, error) {
	entry, hit, _, lookupErr := cache.Lookup(clip.Bake)
	if lookupErr != nil {
		return "", false, failure("command_failed", "cannot read bake cache entry: "+lookupErr.Error(), nil)
	}
	assetID := clip.Clip.AssetID
	artifactName := "bake.glb"
	if assetID == "" {
		artifactName = "bake.json"
	}
	if hit && entry != nil && entry.Artifact == artifactName {
		return filepath.Join(cache.Dir, "components", clip.Bake.Kind, clip.Bake.Key, entry.Artifact), true, nil
	}
	dir, err := os.MkdirTemp("", "facet-review-bake-*")
	if err != nil {
		return "", false, failure("command_failed", "cannot stage bake artifact: "+err.Error(), nil)
	}
	defer os.RemoveAll(dir)
	extra := map[string]any{
		"clip_id": clip.Clip.ID, "actor_id": clip.Clip.ActorID, "asset_id": assetID,
		"frames":         clip.Clip.EndFrame - clip.Clip.StartFrame,
		"engine_version": plan.EngineVersion, "seed": plan.Seed, "fps": plan.FPS,
	}
	var tmp string
	if assetID == "" {
		artifact := map[string]any{
			"component_id": clip.Bake.ID, "kind": clip.Bake.Kind, "key": clip.Bake.Key,
			"clip_id": clip.Clip.ID, "actor_id": clip.Clip.ActorID,
			"start_frame": clip.Clip.StartFrame, "end_frame": clip.Clip.EndFrame,
			"frames":         clip.Clip.EndFrame - clip.Clip.StartFrame,
			"engine_version": plan.EngineVersion, "seed": plan.Seed, "fps": plan.FPS,
			"pose_hash": clip.PoseHash,
		}
		data, marErr := json.MarshalIndent(artifact, "", "  ")
		if marErr != nil {
			return "", false, failure("command_failed", "cannot encode bake artifact: "+marErr.Error(), nil)
		}
		tmp = filepath.Join(dir, artifactName)
		if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
			return "", false, failure("command_failed", "cannot write bake artifact: "+err.Error(), nil)
		}
	} else {
		assetPath := plan.AssetPaths[assetID]
		if assetPath == "" {
			return "", false, failure("invalid_request", fmt.Sprintf("clip %q has no motion asset to bake", clip.Clip.ID), nil)
		}
		assetBytes, readErr := os.ReadFile(filepath.Join(plan.ProjectDir, filepath.FromSlash(assetPath)))
		if readErr != nil {
			return "", false, failure("input_not_found", fmt.Sprintf("clip %q asset cannot be read: %v", clip.Clip.ID, readErr), nil)
		}
		glb, packErr := packSceneGLB(assetBytes, clip.Clip.Take)
		if packErr != nil {
			return "", false, failure("invalid_request", fmt.Sprintf("clip %q asset cannot be packed for scene-player: %v", clip.Clip.ID, packErr), nil)
		}
		tmp = filepath.Join(dir, artifactName)
		if err := os.WriteFile(tmp, glb, 0o644); err != nil {
			return "", false, failure("command_failed", "cannot write bake artifact: "+err.Error(), nil)
		}
		extra["asset_sha256"] = clip.AssetSHA256
		extra["take"] = clip.Clip.Take
	}
	entry, err = cache.Commit(clip.Bake, tmp, artifactName, extra)
	if err != nil {
		return "", false, failure("command_failed", "cannot commit bake cache entry: "+err.Error(), nil)
	}
	return filepath.Join(cache.Dir, "components", clip.Bake.Kind, clip.Bake.Key, entry.Artifact), false, nil
}

// reviewDirectorProps maps one scene3d camera onto the scene-player 0.3.0
// director props. The render covers one packed take over a single-cut
// timeline, and the static scene camera becomes constant camera/look tracks
// plus a fixed lens. A camera edit changes these props, so the shot frames
// re-render while shots using other cameras keep their cache keys.
func reviewDirectorProps(cam *scene3d.Camera, take string, sourceDuration float64) map[string]any {
	cut := map[string]any{
		"clip": take, "from": 0.0, "to": sourceDuration, "clipIn": 0.0,
	}
	if cam != nil {
		if cam.Position != nil {
			cut["cameraTrack"] = []any{
				map[string]any{"t": 0.0, "v": []any{cam.Position[0], cam.Position[1], cam.Position[2]}},
			}
		}
		if cam.LookAtActorID != "" {
			// The selected take is staged alone, centred on x/z and resting
			// on y=0, so its middle is the look target for a static camera.
			cut["lookTrack"] = []any{
				map[string]any{"t": 0.0, "v": []any{0.0, 1.0, 0.0}},
			}
		}
	}
	props := map[string]any{
		"cuts":           []any{cut},
		"sourceDuration": sourceDuration,
	}
	if cam != nil && cam.FocalLengthMM > 0 {
		props["lens"] = map[string]any{"focal": cam.FocalLengthMM}
	}
	return props
}

// ensureShotFrames renders the shot picture through the installed
// scene-player recipe, segment by segment for sequential clips, and
// caches the concatenated picture under the shot's key. The candidate
// 0.3.0 director props carry the shot camera's position, look target and
// focal length; the older 0.2.0 recipe ignores the extra props and still
// plays the declared take.
func ensureShotFrames(ctx context.Context, plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot, cache *scene3d.ReviewCache, rt *reviewRuntime, timeout time.Duration) (string, bool, error) {
	if err := checkReviewShotDirectorSupport(shot); err != nil {
		return "", false, err
	}
	entry, hit, _, lookupErr := cache.Lookup(shot.ShotFrames)
	if lookupErr != nil {
		return "", false, failure("command_failed", "cannot read shot frames cache entry: "+lookupErr.Error(), nil)
	}
	if hit && entry != nil {
		return filepath.Join(cache.Dir, "components", shot.ShotFrames.Kind, shot.ShotFrames.Key, entry.Artifact), true, nil
	}
	if shot.Shot.StartFrame < plan.Delivery.StartFrame || shot.Shot.EndFrame > plan.Delivery.EndFrame {
		return "", false, failure("invalid_request", fmt.Sprintf("shot %q [%d, %d) lies outside the delivery range [%d, %d)", shot.Shot.ID, shot.Shot.StartFrame, shot.Shot.EndFrame, plan.Delivery.StartFrame, plan.Delivery.EndFrame), nil)
	}
	work, err := os.MkdirTemp("", "facet-review-shot-*")
	if err != nil {
		return "", false, failure("command_failed", "cannot stage scene-player render: "+err.Error(), nil)
	}
	defer os.RemoveAll(work)
	staged := filepath.Join(work, "recipe")
	if err := copyTree(rt.recipeDir, staged); err != nil {
		return "", false, failure("command_failed", "cannot stage installed scene-player recipe: "+err.Error(), nil)
	}
	assetsDir := filepath.Join(staged, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return "", false, failure("command_failed", "cannot stage scene-player assets: "+err.Error(), nil)
	}
	bakeModels := map[string]string{}
	for _, clip := range shot.Clips {
		bakePath, _, err := ensureReviewBake(plan, clip, cache)
		if err != nil {
			return "", false, err
		}
		if clip.Clip.AssetID != "" {
			bakeModels[clip.Clip.ID] = bakePath
		}
		for _, tm := range plan.TimeMaps {
			if tm.ClipID == "" || tm.ClipID == clip.Clip.ID {
				return "", false, failure("invalid_request", fmt.Sprintf("shot %q clip %q has time_map %q; the installed scene-player does not apply time maps, so retimed playback cannot be previewed", shot.Shot.ID, clip.Clip.ID, tm.ID), nil)
			}
		}
	}
	type segment struct {
		start, end int
		clip       *scene3d.ReviewClip
	}
	var segments []segment
	for i := range shot.Clips {
		c := shot.Clips[i]
		start := maxInt(c.Clip.StartFrame, shot.Shot.StartFrame)
		end := minInt(c.Clip.EndFrame, shot.Shot.EndFrame)
		if end > start {
			cc := c
			segments = append(segments, segment{start: start, end: end, clip: &cc})
		}
	}
	sort.SliceStable(segments, func(i, j int) bool { return segments[i].start < segments[j].start })
	for i := 1; i < len(segments); i++ {
		if segments[i].start < segments[i-1].end {
			return "", false, failure("invalid_request", fmt.Sprintf("shot %q has overlapping clips %q and %q; the installed scene-player renders one model per segment", shot.Shot.ID, segments[i-1].clip.Clip.ID, segments[i].clip.Clip.ID), nil)
		}
	}
	var segPaths []string
	cursor := shot.Shot.StartFrame
	look := stringSettingValue(plan.Settings, "look", "cyan-grid")
	scale := stringSettingValue(plan.Settings, "scale", "normalize")
	appendSegment := func(from, to int, clip *scene3d.ReviewClip) error {
		frames := to - from
		if frames <= 0 {
			return nil
		}
		out := filepath.Join(work, fmt.Sprintf("segment-%03d.mp4", len(segPaths)))
		if clip == nil {
			args := []string{"-v", "error", "-y", "-f", "lavfi", "-i",
				fmt.Sprintf("color=c=black:s=%dx%d:r=%s", plan.Width, plan.Height, strconv.FormatFloat(plan.FPS, 'f', -1, 64)),
				"-frames:v", strconv.Itoa(frames), "-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-movflags", "+faststart", out}
			if _, err := runCommandContext(ctx, rt.ffmpeg, args...); err != nil {
				return err
			}
			segPaths = append(segPaths, out)
			return nil
		}
		if clip.Clip.AssetID == "" {
			return failure("invalid_request", fmt.Sprintf("clip %q has no motion asset to render", clip.Clip.ID), nil)
		}
		bakeModel := bakeModels[clip.Clip.ID]
		if bakeModel == "" {
			return failure("invalid_request", fmt.Sprintf("clip %q has no baked model to render", clip.Clip.ID), nil)
		}
		glb, err := os.ReadFile(bakeModel)
		if err != nil {
			return failure("command_failed", fmt.Sprintf("baked model for clip %q cannot be read: %v", clip.Clip.ID, err), nil)
		}
		modelName := fmt.Sprintf("clip-%03d-%s.glb", len(segPaths), safeAssetName(clip.Clip.ID))
		if err := os.WriteFile(filepath.Join(assetsDir, modelName), glb, 0o644); err != nil {
			return failure("command_failed", "cannot stage packed model: "+err.Error(), nil)
		}
		srcStart := 0
		if clip.Clip.SourceStartFrame != nil {
			srcStart = *clip.Clip.SourceStartFrame
		}
		srcEnd := clip.Clip.EndFrame - clip.Clip.StartFrame
		if clip.Clip.SourceEndFrame != nil {
			srcEnd = *clip.Clip.SourceEndFrame
		}
		clipSpan := clip.Clip.EndFrame - clip.Clip.StartFrame
		if srcEnd-srcStart != clipSpan {
			return failure("invalid_request", fmt.Sprintf("clip %q source interval [%d, %d) is retimed against its %d-frame span; scene-player plays takes at delivery time and retimed clips are not supported", clip.Clip.ID, srcStart, srcEnd, clipSpan), nil)
		}
		localStart := from - clip.Clip.StartFrame
		localEnd := to - clip.Clip.StartFrame
		fromFrame := srcStart + localStart
		toFrame := srcStart + localEnd - 1
		metaDuration := float64(srcStart+clipSpan) / plan.FPS
		props := reviewDirectorProps(shot.Camera, clip.Clip.Take, metaDuration)
		props["model"] = "assets/" + modelName
		props["clip"] = clip.Clip.Take
		props["look"] = look
		props["scale"] = scale
		payload := map[string]any{
			"operation":   "render",
			"recipe_dir":  staged,
			"entry":       "recipe.mjs",
			"output_path": out,
			"width":       plan.Width, "height": plan.Height, "fps": plan.FPS,
			"duration":        metaDuration,
			"seed":            plan.Seed,
			"props":           props,
			"from_frame":      fromFrame,
			"to_frame":        toFrame,
			"timeout_seconds": int(timeout / time.Second),
		}
		raw, _ := json.Marshal(payload)
		if _, _, err := doCanvasComposeContext(ctx, "run", raw); err != nil {
			return err
		}
		if !fileExists(out) {
			return failure("output_validation_failed", fmt.Sprintf("scene-player wrote no segment for clip %q", clip.Clip.ID), nil)
		}
		segPaths = append(segPaths, out)
		return nil
	}
	for _, seg := range segments {
		if seg.start > cursor {
			if err := appendSegment(cursor, seg.start, nil); err != nil {
				return "", false, err
			}
		}
		if err := appendSegment(seg.start, seg.end, seg.clip); err != nil {
			return "", false, err
		}
		cursor = seg.end
	}
	if cursor < shot.Shot.EndFrame {
		if err := appendSegment(cursor, shot.Shot.EndFrame, nil); err != nil {
			return "", false, err
		}
	}
	if len(segPaths) == 0 {
		return "", false, failure("invalid_request", fmt.Sprintf("shot %q has no renderable frames", shot.Shot.ID), nil)
	}
	concatOut := filepath.Join(work, "frames.mp4")
	if len(segPaths) == 1 {
		if err := copyFile(segPaths[0], concatOut); err != nil {
			return "", false, failure("command_failed", "cannot collect rendered shot: "+err.Error(), nil)
		}
	} else {
		args := []string{"-v", "error", "-y"}
		for _, p := range segPaths {
			args = append(args, "-i", p)
		}
		var graph strings.Builder
		for i := range segPaths {
			fmt.Fprintf(&graph, "[%d:v]", i)
		}
		fmt.Fprintf(&graph, "concat=n=%d:v=1:a=0[v]", len(segPaths))
		args = append(args, "-filter_complex", graph.String(), "-map", "[v]",
			"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-movflags", "+faststart", concatOut)
		if _, err := runCommandContext(ctx, rt.ffmpeg, args...); err != nil {
			return "", false, err
		}
	}
	entry, err = cache.Commit(shot.ShotFrames, concatOut, "frames.mp4", map[string]any{
		"shot_id": shot.Shot.ID, "frames": shot.Frames, "fps": plan.FPS,
		"width": plan.Width, "height": plan.Height, "pose_hash": shot.PoseHash,
	})
	if err != nil {
		return "", false, failure("command_failed", "cannot commit shot frames cache entry: "+err.Error(), nil)
	}
	return filepath.Join(cache.Dir, "components", shot.ShotFrames.Kind, shot.ShotFrames.Key, entry.Artifact), false, nil
}

func reviewNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func stringSettingValue(m map[string]any, key, fallback string) string {
	if m != nil {
		if v, ok := m[key].(string); ok && v != "" {
			return v
		}
	}
	return fallback
}

func safeAssetName(id string) string {
	var b strings.Builder
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "clip"
	}
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var reviewColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func ffmpegHexColor(value string) (string, error) {
	if !reviewColorRe.MatchString(value) {
		return "", fmt.Errorf("team color %q must be #rrggbb", value)
	}
	return "0x" + strings.ToLower(value[1:]), nil
}

// overlayFilter derives the overlay from team colours and the shot's
// pose hash. The camera is absent, so a camera edit keeps this filter;
// a team-colour change or a pose change replaces it.
func overlayFilter(shot *scene3d.ReviewShot, teamColors map[string]string, width, height int) (string, error) {
	keys := make([]string, 0, len(teamColors))
	for k := range teamColors {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var filters []string
	for i, k := range keys {
		col, err := ffmpegHexColor(teamColors[k])
		if err != nil {
			return "", err
		}
		boxH := height / 12
		if boxH < 2 {
			boxH = 2
		}
		boxW := width / 4
		if boxW < 4 {
			boxW = 4
		}
		y := (boxH / 2) + i*boxH
		if y+boxH > height {
			y = height - boxH
		}
		filters = append(filters, fmt.Sprintf("drawbox=x=4:y=%d:w=%d:h=%d:color=%s@0.85:t=fill", y, boxW, boxH, col))
	}
	// Pose-derived marker: the marker moves with the pose hash, so an
	// overlay is keyed to the actual pose and not only to colour.
	hash := shot.PoseHash
	if len(hash) < 12 {
		hash = (hash + "000000000000")[:12]
	}
	col := "0x" + hash[6:12]
	xVal, _ := strconv.ParseUint(hash[0:4], 16, 64)
	yVal, _ := strconv.ParseUint(hash[4:6], 16, 64)
	marker := maxInt(minInt(width/20, height/20), 4)
	x := int(xVal) % maxInt(width-marker, 1)
	y := int(yVal) % maxInt(height-marker, 1)
	filters = append(filters, fmt.Sprintf("drawbox=x=%d:y=%d:w=%d:h=%d:color=%s@0.9:t=fill", x, y, marker, marker, col))
	if len(filters) == 0 {
		filters = append(filters, "null")
	}
	return strings.Join(filters, ","), nil
}

func ensureReviewOverlay(plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot, cache *scene3d.ReviewCache) (string, string, bool, error) {
	entry, hit, _, lookupErr := cache.Lookup(shot.Overlay)
	if lookupErr != nil {
		return "", "", false, failure("command_failed", "cannot read overlay cache entry: "+lookupErr.Error(), nil)
	}
	if hit && entry != nil {
		path := filepath.Join(cache.Dir, "components", shot.Overlay.Kind, shot.Overlay.Key, entry.Artifact)
		data, err := os.ReadFile(path)
		if err != nil {
			return "", "", false, failure("command_failed", "cached overlay cannot be read: "+err.Error(), nil)
		}
		return path, strings.TrimSpace(string(data)), true, nil
	}
	filter, err := overlayFilter(shot, plan.TeamColors, plan.Width, plan.Height)
	if err != nil {
		return "", "", false, failure("invalid_request", err.Error(), nil)
	}
	dir, err := os.MkdirTemp("", "facet-review-overlay-*")
	if err != nil {
		return "", "", false, failure("command_failed", "cannot stage overlay artifact: "+err.Error(), nil)
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "overlay.filter")
	if err := os.WriteFile(tmp, []byte(filter+"\n"), 0o644); err != nil {
		return "", "", false, failure("command_failed", "cannot write overlay artifact: "+err.Error(), nil)
	}
	entry, err = cache.Commit(shot.Overlay, tmp, "overlay.filter", map[string]any{"shot_id": shot.Shot.ID, "pose_hash": shot.PoseHash})
	if err != nil {
		return "", "", false, failure("command_failed", "cannot commit overlay cache entry: "+err.Error(), nil)
	}
	return filepath.Join(cache.Dir, "components", shot.Overlay.Kind, shot.Overlay.Key, entry.Artifact), filter, false, nil
}

// ensureReviewSound builds the delivery soundtrack once, cached separately
// from every picture component.
func ensureReviewSound(ctx context.Context, plan *scene3d.ReviewPlan, cache *scene3d.ReviewCache, rt *reviewRuntime) (string, bool, error) {
	entry, hit, _, lookupErr := cache.Lookup(plan.Sound)
	if lookupErr != nil {
		return "", false, failure("command_failed", "cannot read sound cache entry: "+lookupErr.Error(), nil)
	}
	if hit && entry != nil {
		return filepath.Join(cache.Dir, "components", plan.Sound.Kind, plan.Sound.Key, entry.Artifact), true, nil
	}
	duration := float64(plan.Delivery.EndFrame-plan.Delivery.StartFrame) / plan.FPS
	if !(duration > 0) {
		return "", false, failure("invalid_request", "delivery range has no positive duration for sound", nil)
	}
	dir, err := os.MkdirTemp("", "facet-review-sound-*")
	if err != nil {
		return "", false, failure("command_failed", "cannot stage sound artifact: "+err.Error(), nil)
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "sound.wav")
	durText := strconv.FormatFloat(duration, 'f', 9, 64)
	var args []string
	var filter string
	events := append([]scene3d.SoundEvent(nil), plan.SoundEvents...)
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Frame != events[j].Frame {
			return events[i].Frame < events[j].Frame
		}
		return events[i].ID < events[j].ID
	})
	var audible []scene3d.SoundEvent
	for _, ev := range events {
		if ev.AssetID == "" {
			continue
		}
		if plan.AssetPaths[ev.AssetID] == "" {
			return "", false, failure("invalid_request", fmt.Sprintf("sound event %q references unknown asset %q", ev.ID, ev.AssetID), nil)
		}
		at := (float64(ev.Frame - plan.Delivery.StartFrame)) / plan.FPS
		if at < 0 || at >= duration {
			continue
		}
		audible = append(audible, ev)
	}
	masterGain := 0.0
	if raw, ok := plan.SoundSettings["gain_db"]; ok {
		v, ok := reviewNumber(raw)
		if !ok {
			return "", false, failure("invalid_request", fmt.Sprintf("sound_settings.gain_db must be a number, got %v", raw), nil)
		}
		masterGain = v
	}
	gainSuffix := ""
	if masterGain != 0 {
		gainSuffix = ",volume=" + strconv.FormatFloat(masterGain, 'f', -1, 64) + "dB"
	}
	if len(audible) == 0 {
		args = []string{"-v", "error", "-y", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", durText}
		if gainSuffix != "" {
			args = append(args, "-af", strings.TrimPrefix(gainSuffix, ","))
		}
		args = append(args, "-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2", out)
	} else {
		args = []string{"-v", "error", "-y", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo"}
		for _, ev := range audible {
			full := filepath.Join(plan.ProjectDir, filepath.FromSlash(plan.AssetPaths[ev.AssetID]))
			args = append(args, "-i", full)
		}
		var parts []string
		parts = append(parts, fmt.Sprintf("[0:a]atrim=0:%s,asetpts=PTS-STARTPTS[base]", durText))
		mixLabels := []string{"[base]"}
		for i, ev := range audible {
			at := (float64(ev.Frame - plan.Delivery.StartFrame)) / plan.FPS
			delay := int(math.Round(at * 1000))
			if delay < 0 {
				delay = 0
			}
			gain := strconv.FormatFloat(ev.GainDB, 'f', -1, 64)
			label := fmt.Sprintf("s%d", i)
			parts = append(parts, fmt.Sprintf("[%d:a]atrim=0:%s,asetpts=PTS-STARTPTS,aresample=48000,aformat=sample_rates=48000:channel_layouts=stereo,volume=%sdB,adelay=%d:all=1[%s]", i+1, durText, gain, delay, label))
			mixLabels = append(mixLabels, "["+label+"]")
		}
		parts = append(parts, fmt.Sprintf("%samix=inputs=%d:duration=first:dropout_transition=0:normalize=0,atrim=0:%s,apad%s[a]", strings.Join(mixLabels, ""), len(mixLabels), durText, gainSuffix))
		filter = strings.Join(parts, ";")
		args = append(args, "-filter_complex", filter, "-map", "[a]", "-t", durText, "-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2", out)
	}
	if _, err := runCommandContext(ctx, rt.ffmpeg, args...); err != nil {
		return "", false, err
	}
	if !fileExists(out) {
		return "", false, failure("output_validation_failed", "ffmpeg wrote no sound cache artifact", nil)
	}
	entry, err = cache.Commit(plan.Sound, out, "sound.wav", map[string]any{"duration_seconds": duration, "fps": plan.FPS})
	if err != nil {
		return "", false, failure("command_failed", "cannot commit sound cache entry: "+err.Error(), nil)
	}
	return filepath.Join(cache.Dir, "components", plan.Sound.Kind, plan.Sound.Key, entry.Artifact), false, nil
}

// composeReviewRange renders [fromRel, toRel] of the cached shot picture
// with the cached overlay and cached sound to target. It is native FFmpeg
// over cached components; no renderer runs here.
func composeReviewRange(ctx context.Context, rt *reviewRuntime, plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot, framesPath, overlayFilter, soundPath string, fromRel, toRel int, target string) error {
	if toRel < fromRel {
		return failure("invalid_request", "frame range is empty", nil)
	}
	count := toRel - fromRel + 1
	dur := float64(count) / plan.FPS
	durText := strconv.FormatFloat(dur, 'f', 9, 64)
	audioOffset := float64(shot.Shot.StartFrame+fromRel-plan.Delivery.StartFrame) / plan.FPS
	if audioOffset < 0 {
		audioOffset = 0
	}
	audioStart := strconv.FormatFloat(audioOffset, 'f', 9, 64)
	audioEnd := strconv.FormatFloat(audioOffset+dur, 'f', 9, 64)
	graph := fmt.Sprintf("[0:v]trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,%s[v];[1:a]atrim=start=%s:end=%s,asetpts=PTS-STARTPTS,apad[a]",
		fromRel, toRel+1, overlayFilter, audioStart, audioEnd)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return failure("command_failed", "cannot create compose output directory: "+err.Error(), nil)
	}
	args := []string{
		"-v", "error", "-y", "-i", framesPath, "-i", soundPath,
		"-filter_complex", graph, "-map", "[v]", "-map", "[a]",
		"-frames:v", strconv.Itoa(count), "-t", durText,
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p",
		"-r", strconv.FormatFloat(plan.FPS, 'f', -1, 64),
		"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2",
		"-movflags", "+faststart", target,
	}
	if _, err := runCommandContext(ctx, rt.ffmpeg, args...); err != nil {
		return err
	}
	if !fileExists(target) {
		return failure("output_validation_failed", "ffmpeg wrote no composed output", nil)
	}
	return nil
}

type reviewPrepared struct {
	framesPath string
	overlay    string
	soundPath  string
	counts     reviewCounts
}

func prepareReviewShot(ctx context.Context, plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot, cache *scene3d.ReviewCache, rt *reviewRuntime, timeout time.Duration) (*reviewPrepared, error) {
	prep := &reviewPrepared{}
	// Bakes are per-clip metadata, cheap to derive and shared across shots,
	// so warming a shot records every clip bake the plan names and leaves
	// inspection with a complete picture of the cache.
	for _, clip := range plan.Clips {
		_, hit, err := ensureReviewBake(plan, clip, cache)
		if err != nil {
			return nil, err
		}
		prep.counts.add(hit)
	}
	framesPath, hit, err := ensureShotFrames(ctx, plan, shot, cache, rt, timeout)
	if err != nil {
		return nil, err
	}
	prep.counts.add(hit)
	prep.framesPath = framesPath
	_, filter, overlayHit, err := ensureReviewOverlay(plan, shot, cache)
	if err != nil {
		return nil, err
	}
	prep.counts.add(overlayHit)
	prep.overlay = filter
	soundPath, soundHit, err := ensureReviewSound(ctx, plan, cache, rt)
	if err != nil {
		return nil, err
	}
	prep.counts.add(soundHit)
	prep.soundPath = soundPath
	return prep, nil
}

func reviewPreview(ctx context.Context, r scene3dReviewRequest) (any, []string, error) {
	engine := reviewEngineVersion(r.EngineVersion)
	plan, err := reviewPlanFor(ctx, r, engine)
	if err != nil {
		return nil, nil, err
	}
	shot, err := reviewShot(plan, r.ShotID)
	if err != nil {
		return nil, nil, err
	}
	if err := checkReviewShotDirectorSupport(shot); err != nil {
		return nil, nil, err
	}
	rt, err := requireReviewRuntime()
	if err != nil {
		return nil, nil, err
	}
	timeout, err := reviewTimeout(r)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cache := scene3d.NewReviewCache(reviewCacheDir(ctx, r))
	prep, err := prepareReviewShot(ctx, plan, shot, cache, rt, timeout)
	if err != nil {
		return nil, nil, err
	}
	outPath := r.OutputPath
	if outPath == "" {
		outPath = defaultOutput(ctx, "scene3d_review.mp4")
	}
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
	}
	if info, statErr := os.Stat(absOut); statErr == nil && !info.Mode().IsRegular() {
		return nil, nil, failure("invalid_request", "output_path must name a file", map[string]any{"path": outPath})
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return nil, nil, failure("command_failed", "output directory could not be created", map[string]any{"error": bounded(err.Error())})
	}
	temp, cleanup, err := temporaryOutput(absOut)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	if err := composeReviewRange(ctx, rt, plan, shot, prep.framesPath, prep.overlay, prep.soundPath, 0, shot.Frames-1, temp); err != nil {
		return nil, nil, err
	}
	if err := finalizeOutput(temp, absOut, true); err != nil {
		return nil, nil, err
	}
	sha, size, err := fileSHA256(absOut)
	if err != nil {
		return nil, nil, failure("command_failed", "cannot hash composed output: "+err.Error(), nil)
	}
	components, _, stale, _ := reviewComponentMaps(cache, plan)
	result := map[string]any{
		"operation": "preview", "status": "completed",
		"components": components, "all_hit": prep.counts.Misses == 0, "stale_components": stale,
		"cache_hits": prep.counts.Hits, "cache_misses": prep.counts.Misses,
		"output": absOut, "output_path": outPath, "output_sha256": sha, "output_size_bytes": size,
		"output_frames": shot.Frames, "width": plan.Width, "height": plan.Height, "fps": plan.FPS,
		"shot_frames_key": shot.ShotFrames.Key, "overlay_key": shot.Overlay.Key, "sound_key": plan.Sound.Key,
	}
	reviewPlanFields(result, plan, shot)
	return result, nil, nil
}

func reviewDiff(ctx context.Context, r scene3dReviewRequest) (any, []string, error) {
	engine := reviewEngineVersion(r.EngineVersion)
	plan, err := reviewPlanFor(ctx, r, engine)
	if err != nil {
		return nil, nil, err
	}
	shot, err := reviewShot(plan, r.ShotID)
	if err != nil {
		return nil, nil, err
	}
	if err := checkReviewShotDirectorSupport(shot); err != nil {
		return nil, nil, err
	}
	rt, err := requireReviewRuntime()
	if err != nil {
		return nil, nil, err
	}
	timeout, err := reviewTimeout(r)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	work, err := os.MkdirTemp("", "facet-review-diff-*")
	if err != nil {
		return nil, nil, failure("command_failed", "cannot stage diff: "+err.Error(), nil)
	}
	defer os.RemoveAll(work)
	warmCache := scene3d.NewReviewCache(reviewCacheDir(ctx, r))
	warmPrep, err := prepareReviewShot(ctx, plan, shot, warmCache, rt, timeout)
	if err != nil {
		return nil, nil, err
	}
	warmOut := filepath.Join(work, "warm.mp4")
	if err := composeReviewRange(ctx, rt, plan, shot, warmPrep.framesPath, warmPrep.overlay, warmPrep.soundPath, 0, shot.Frames-1, warmOut); err != nil {
		return nil, nil, err
	}
	cleanCache := scene3d.NewReviewCache(filepath.Join(work, "clean-cache"))
	cleanPrep, err := prepareReviewShot(ctx, plan, shot, cleanCache, rt, timeout)
	if err != nil {
		return nil, nil, err
	}
	cleanOut := filepath.Join(work, "clean.mp4")
	if err := composeReviewRange(ctx, rt, plan, shot, cleanPrep.framesPath, cleanPrep.overlay, cleanPrep.soundPath, 0, shot.Frames-1, cleanOut); err != nil {
		return nil, nil, err
	}
	warmFrames, err := ffmpegFramemd5(ctx, rt.ffmpeg, warmOut)
	if err != nil {
		return nil, nil, err
	}
	cleanFrames, err := ffmpegFramemd5(ctx, rt.ffmpeg, cleanOut)
	if err != nil {
		return nil, nil, err
	}
	diffFrames := 0
	firstDiff := -1
	maxLen := len(warmFrames)
	if len(cleanFrames) > maxLen {
		maxLen = len(cleanFrames)
	}
	for i := 0; i < maxLen; i++ {
		var a, b string
		if i < len(warmFrames) {
			a = warmFrames[i]
		}
		if i < len(cleanFrames) {
			b = cleanFrames[i]
		}
		if a != b {
			diffFrames++
			if firstDiff < 0 {
				firstDiff = i
			}
		}
	}
	warmAudio, err := ffmpegAudioMD5(ctx, rt.ffmpeg, warmOut)
	if err != nil {
		return nil, nil, err
	}
	cleanAudio, err := ffmpegAudioMD5(ctx, rt.ffmpeg, cleanOut)
	if err != nil {
		return nil, nil, err
	}
	warmSHA, _, _ := fileSHA256(warmOut)
	cleanSHA, _, _ := fileSHA256(cleanOut)
	audioSame := warmAudio == cleanAudio && warmAudio != ""
	frameSame := len(warmFrames) > 0 && len(warmFrames) == len(cleanFrames) && diffFrames == 0
	components, _, stale, _ := reviewComponentMaps(warmCache, plan)
	result := map[string]any{
		"operation": "diff", "status": "completed",
		"components": components, "all_hit": warmPrep.counts.Misses == 0, "stale_components": stale,
		"warm_cache_hits": warmPrep.counts.Hits, "warm_cache_misses": warmPrep.counts.Misses,
		"clean_cache_hits": cleanPrep.counts.Hits, "clean_cache_misses": cleanPrep.counts.Misses,
		"identical":    frameSame && audioSame,
		"video_frames": len(warmFrames), "clean_video_frames": len(cleanFrames),
		"differing_frames": diffFrames, "frame_hashes_match": frameSame,
		"audio_identical": audioSame, "audio_md5": warmAudio, "clean_audio_md5": cleanAudio,
		"warm_output_sha256": warmSHA, "clean_output_sha256": cleanSHA,
		"output_sha256_match": warmSHA == cleanSHA,
		"width":               plan.Width, "height": plan.Height, "fps": plan.FPS,
	}
	if firstDiff >= 0 {
		result["first_differing_frame"] = firstDiff
	}
	reviewPlanFields(result, plan, shot)
	return result, nil, nil
}

func ffmpegFramemd5(ctx context.Context, ffmpeg, path string) ([]string, error) {
	facts, _, err := probeContext(ctx, path)
	if err != nil || !hasVideo(facts) {
		return nil, failure("output_validation_failed", "rendered output has no video stream to compare", map[string]any{"path": path})
	}
	out, err := runCommandContext(ctx, ffmpeg, "-v", "error", "-i", path, "-map", "0:v:0", "-f", "framemd5", "-")
	if err != nil {
		return nil, err
	}
	var hashes []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) == 0 {
			continue
		}
		hashes = append(hashes, strings.TrimSpace(parts[len(parts)-1]))
	}
	return hashes, nil
}

func ffmpegAudioMD5(ctx context.Context, ffmpeg, path string) (string, error) {
	out, err := runCommandContext(ctx, ffmpeg, "-v", "error", "-i", path, "-map", "0:a:0", "-f", "md5", "-")
	if err != nil {
		return "", failure("output_validation_failed", "rendered output has no audio stream to compare", map[string]any{"path": path})
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "MD5=") {
			return strings.TrimPrefix(line, "MD5="), nil
		}
	}
	return "", failure("output_validation_failed", "ffmpeg reported no audio md5", map[string]any{"path": path})
}

func hasVideo(facts map[string]any) bool {
	switch list := facts["video_streams"].(type) {
	case []any:
		return len(list) > 0
	case []map[string]any:
		return len(list) > 0
	}
	return false
}

func reviewCancel(ctx context.Context, r scene3dReviewRequest) (any, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !scene3d.ValidReviewJobID(r.JobID) {
		return nil, nil, failure("invalid_request", "job_id is required and must be a safe identifier", nil)
	}
	cache := scene3d.NewReviewCache(reviewCacheDir(ctx, r))
	if err := cache.RequestCancel(r.JobID); err != nil {
		return nil, nil, failure("command_failed", "cannot write cancel marker: "+err.Error(), nil)
	}
	result := map[string]any{
		"operation": "cancel", "job_id": r.JobID, "cancel_requested": true,
		"status": "cancel_requested", "completed_chunks": []int{},
	}
	if job, err := cache.LoadJob(r.JobID); err == nil {
		if job.Status == "running" {
			job.Status = "cancelled"
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			_ = cache.SaveJob(job)
		}
		result["status"] = job.Status
		result["completed_chunks"] = nonNilInts(job.CompletedChunks)
		if job.OutputPath != "" {
			result["target_output"] = job.OutputPath
			if fileExists(job.OutputPath) {
				result["last_good_output"] = job.OutputPath
			}
		}
		if job.OutputSHA256 != "" {
			result["output_sha256"] = job.OutputSHA256
		}
	}
	return result, nil, nil
}

func nonNilInts(in []int) []int {
	if in == nil {
		return []int{}
	}
	return in
}

func reviewFrameRange(ctx context.Context, r scene3dReviewRequest) (any, []string, error) {
	return runReviewJob(ctx, r, false)
}

func reviewResume(ctx context.Context, r scene3dReviewRequest) (any, []string, error) {
	return runReviewJob(ctx, r, true)
}

func generateReviewJobID() string {
	return fmt.Sprintf("job-%d", time.Now().UTC().UnixNano())
}

func runReviewJob(ctx context.Context, r scene3dReviewRequest, resume bool) (any, []string, error) {
	timeout, err := reviewTimeout(r)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cache := scene3d.NewReviewCache(reviewCacheDir(ctx, r))
	var job *scene3d.ReviewJob
	var plan *scene3d.ReviewPlan
	var shot *scene3d.ReviewShot
	var engine string
	if resume {
		if !scene3d.ValidReviewJobID(r.JobID) {
			return nil, nil, failure("invalid_request", "job_id is required to resume a frame_range job", nil)
		}
		loaded, err := cache.LoadJob(r.JobID)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil, failure("input_not_found", fmt.Sprintf("review job %q was not found", r.JobID), map[string]any{"job_id": r.JobID})
			}
			return nil, nil, failure("invalid_request", "review job cannot be read: "+err.Error(), nil)
		}
		job = loaded
		if job.ChunkSize <= 0 || job.FromFrame > job.ToFrame {
			return nil, nil, failure("invalid_request", fmt.Sprintf("review job %q has an invalid frame range or chunk size", r.JobID), map[string]any{"job_id": r.JobID})
		}
		if job.Status == "completed" {
			// A completed job is idempotent to resume: report its output
			// without re-rendering or touching any bytes.
			result := jobResultMap("resume", job, nil, nil)
			result["already_completed"] = true
			return result, nil, nil
		}
		resumeReq := scene3dReviewRequest{
			ScenePath: job.ScenePath, ProjectDir: job.ProjectDir, CacheDir: cache.Dir,
			EngineVersion: job.EngineVersion, Seed: job.Seed, Settings: job.Settings,
			TeamColors: job.TeamColors, SoundSettings: job.SoundSettings,
			ShotID: job.ShotID, OutputPath: job.OutputPath, JobID: job.JobID, ChunkSize: job.ChunkSize,
			TimeoutSeconds: r.TimeoutSeconds,
		}
		engine = reviewEngineVersion(resumeReq.EngineVersion)
		plan, err = reviewPlanFor(ctx, resumeReq, engine)
		if err != nil {
			return nil, nil, err
		}
		shot, err = reviewShot(plan, job.ShotID)
		if err != nil {
			return nil, nil, err
		}
		if err := checkReviewShotDirectorSupport(shot); err != nil {
			return nil, nil, err
		}
		if err := verifyJobKeys(job, plan, shot); err != nil {
			return nil, nil, err
		}
		if job.OutputPath == "" || job.FromFrame < shot.Shot.StartFrame || job.ToFrame >= shot.Shot.EndFrame || job.TotalFrames != job.ToFrame-job.FromFrame+1 {
			return nil, nil, failure("invalid_request", fmt.Sprintf("review job %q has an invalid output or frame range for shot %q [%d, %d]", job.JobID, shot.Shot.ID, shot.Shot.StartFrame, shot.Shot.EndFrame-1), map[string]any{"job_id": job.JobID})
		}
		if err := cache.ClearCancel(job.JobID); err != nil {
			return nil, nil, failure("command_failed", "cannot clear cancel marker: "+err.Error(), nil)
		}
		job.Status = "running"
		job.Error = ""
		if job.CompletedChunks == nil {
			job.CompletedChunks = []int{}
		}
		if err := cache.SaveJob(job); err != nil {
			return nil, nil, failure("command_failed", "cannot save resumed job: "+err.Error(), nil)
		}
	} else {
		engine = reviewEngineVersion(r.EngineVersion)
		plan, err = reviewPlanFor(ctx, r, engine)
		if err != nil {
			return nil, nil, err
		}
		shot, err = reviewShot(plan, r.ShotID)
		if err != nil {
			return nil, nil, err
		}
		if err := checkReviewShotDirectorSupport(shot); err != nil {
			return nil, nil, err
		}
		jobID := r.JobID
		if jobID == "" {
			jobID = generateReviewJobID()
		}
		if !scene3d.ValidReviewJobID(jobID) {
			return nil, nil, failure("invalid_request", "job_id must be a safe identifier", nil)
		}
		if _, statErr := os.Stat(cache.JobStatePath(jobID)); statErr == nil {
			return nil, nil, failure("output_conflict", fmt.Sprintf("review job %q already exists; use resume with its job_id or choose another", jobID), map[string]any{"job_id": jobID})
		}
		from := shot.Shot.StartFrame
		to := shot.Shot.EndFrame - 1
		if r.FromFrame != nil {
			from = *r.FromFrame
		}
		if r.ToFrame != nil {
			to = *r.ToFrame
		}
		if from < shot.Shot.StartFrame || to >= shot.Shot.EndFrame || from > to {
			return nil, nil, failure("invalid_request", fmt.Sprintf("frame range [%d, %d] lies outside shot %q [%d, %d]", from, to, shot.Shot.ID, shot.Shot.StartFrame, shot.Shot.EndFrame-1), nil)
		}
		if r.ChunkSize < 0 {
			return nil, nil, failure("invalid_request", "chunk_size must be a positive integer", nil)
		}
		chunk := r.ChunkSize
		if chunk == 0 {
			chunk = 30
		}
		outPath := r.OutputPath
		if outPath == "" {
			outPath = defaultOutput(ctx, "scene3d_review.mp4")
		}
		absOut, err := filepath.Abs(outPath)
		if err != nil {
			return nil, nil, failure("invalid_request", "output path cannot be resolved", map[string]any{"path": outPath})
		}
		if info, statErr := os.Stat(absOut); statErr == nil && !info.Mode().IsRegular() {
			return nil, nil, failure("invalid_request", "output_path must name a file", map[string]any{"path": outPath})
		}
		keys := map[string]string{
			"shot_frames": shot.ShotFrames.Key,
			"overlay":     shot.Overlay.Key,
			"sound":       plan.Sound.Key,
		}
		for _, c := range shot.Clips {
			keys[c.Bake.ID] = c.Bake.Key
		}
		job = &scene3d.ReviewJob{
			JobID: jobID, OutputPath: absOut,
			ScenePath: plan.ScenePath, ProjectDir: plan.ProjectDir, CacheDir: cache.Dir,
			EngineVersion: plan.EngineVersion, Seed: plan.Seed,
			Settings: cloneReviewMap(r.Settings), TeamColors: cloneReviewColors(r.TeamColors),
			SoundSettings: cloneReviewMap(r.SoundSettings),
			ShotID:        shot.Shot.ID, FromFrame: from, ToFrame: to,
			TotalFrames: to - from + 1, ChunkSize: chunk,
			CompletedChunks: []int{}, Status: "running", Keys: keys,
		}
		if err := cache.SaveJob(job); err != nil {
			return nil, nil, failure("command_failed", "cannot save review job: "+err.Error(), nil)
		}
	}
	opName := "frame_range"
	if resume {
		opName = "resume"
	}
	// A cancellation requested before any heavy render still stops the
	// job, leaving any previous output file untouched.
	if cache.CancelRequested(job.JobID) {
		return finishCancelledJob(cache, job, opName)
	}
	rt, err := requireReviewRuntime()
	if err != nil {
		job.Status = "failed"
		job.Error = bounded(err.Error())
		_ = cache.SaveJob(job)
		return nil, nil, err
	}
	prep, err := prepareReviewShot(ctx, plan, shot, cache, rt, timeout)
	if err != nil {
		job.Status = "failed"
		job.Error = bounded(err.Error())
		_ = cache.SaveJob(job)
		return nil, nil, err
	}
	completed := map[int]bool{}
	for _, idx := range job.CompletedChunks {
		if fileExists(cache.JobChunkPath(job.JobID, idx)) {
			completed[idx] = true
		}
	}
	jobDir := cache.JobDir(job.JobID)
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		return nil, nil, failure("command_failed", "cannot create job directory: "+err.Error(), nil)
	}
	var chunks []int
	start := job.FromFrame
	for start <= job.ToFrame {
		end := minInt(start+job.ChunkSize-1, job.ToFrame)
		chunks = append(chunks, start)
		start = end + 1
	}
	for index, chunkStart := range chunks {
		chunkEnd := minInt(chunkStart+job.ChunkSize-1, job.ToFrame)
		if completed[index] {
			continue
		}
		if err := ctx.Err(); err != nil {
			job.Status = "cancelled"
			job.Error = bounded(err.Error())
			_ = cache.SaveJob(job)
			return finishCancelledJob(cache, job, opName)
		}
		if cache.CancelRequested(job.JobID) {
			return finishCancelledJob(cache, job, opName)
		}
		fromRel := chunkStart - shot.Shot.StartFrame
		toRel := chunkEnd - shot.Shot.StartFrame
		chunkPath := cache.JobChunkPath(job.JobID, index)
		temp := filepath.Join(jobDir, fmt.Sprintf(".chunk-%06d.tmp.mp4", index))
		_ = os.Remove(temp)
		if err := composeReviewRange(ctx, rt, plan, shot, prep.framesPath, prep.overlay, prep.soundPath, fromRel, toRel, temp); err != nil {
			_ = os.Remove(temp)
			if cache.CancelRequested(job.JobID) || errors.Is(ctx.Err(), context.Canceled) {
				job.Status = "cancelled"
				job.Error = bounded(err.Error())
				_ = cache.SaveJob(job)
				return finishCancelledJob(cache, job, opName)
			}
			job.Status = "failed"
			job.Error = bounded(err.Error())
			_ = cache.SaveJob(job)
			return nil, nil, err
		}
		if err := os.Rename(temp, chunkPath); err != nil {
			_ = os.Remove(temp)
			job.Status = "failed"
			job.Error = bounded(err.Error())
			_ = cache.SaveJob(job)
			return nil, nil, failure("command_failed", "cannot store completed chunk: "+err.Error(), nil)
		}
		job.CompletedChunks = appendUniqueInt(job.CompletedChunks, index)
		if err := cache.SaveJob(job); err != nil {
			return nil, nil, failure("command_failed", "cannot save job progress: "+err.Error(), nil)
		}
	}
	if cache.CancelRequested(job.JobID) {
		return finishCancelledJob(cache, job, opName)
	}
	// Assemble only after every chunk succeeded; the previous output
	// remains untouched until finalizeOutput publishes atomically.
	if err := os.MkdirAll(filepath.Dir(job.OutputPath), 0o755); err != nil {
		return nil, nil, failure("command_failed", "cannot create output directory: "+err.Error(), nil)
	}
	tempOut, cleanup, err := temporaryOutput(job.OutputPath)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	if len(chunks) == 1 {
		if err := copyFile(cache.JobChunkPath(job.JobID, 0), tempOut); err != nil {
			job.Status = "failed"
			job.Error = bounded(err.Error())
			_ = cache.SaveJob(job)
			return nil, nil, failure("command_failed", "cannot assemble output: "+err.Error(), nil)
		}
	} else {
		listPath := filepath.Join(jobDir, "chunks.txt")
		var listText strings.Builder
		for i := range chunks {
			fmt.Fprintf(&listText, "file '%s'\n", strings.ReplaceAll(cache.JobChunkPath(job.JobID, i), "'", `'\''`))
		}
		if err := os.WriteFile(listPath, []byte(listText.String()), 0o644); err != nil {
			return nil, nil, failure("command_failed", "cannot write chunk list: "+err.Error(), nil)
		}
		args := []string{"-v", "error", "-y", "-f", "concat", "-safe", "0", "-i", listPath,
			"-c", "copy", "-movflags", "+faststart", tempOut}
		if _, err := runCommandContext(ctx, rt.ffmpeg, args...); err != nil {
			job.Status = "failed"
			job.Error = bounded(err.Error())
			_ = cache.SaveJob(job)
			return nil, nil, err
		}
	}
	if cache.CancelRequested(job.JobID) {
		return finishCancelledJob(cache, job, opName)
	}
	if err := finalizeOutput(tempOut, job.OutputPath, true); err != nil {
		job.Status = "failed"
		job.Error = bounded(err.Error())
		_ = cache.SaveJob(job)
		return nil, nil, err
	}
	sha, size, err := fileSHA256(job.OutputPath)
	if err != nil {
		return nil, nil, failure("command_failed", "cannot hash composed output: "+err.Error(), nil)
	}
	job.Status = "completed"
	job.Error = ""
	job.OutputSHA256 = sha
	if err := cache.SaveJob(job); err != nil {
		return nil, nil, failure("command_failed", "cannot save completed job: "+err.Error(), nil)
	}
	components, _, stale, _ := reviewComponentMaps(cache, plan)
	result := jobResultMap(opName, job, plan, shot)
	result["operation"] = opName
	result["resumed"] = resume
	result["components"] = components
	result["all_hit"] = prep.counts.Misses == 0
	result["stale_components"] = stale
	result["cache_hits"] = prep.counts.Hits
	result["cache_misses"] = prep.counts.Misses
	result["output_size_bytes"] = size
	result["chunk_count"] = len(chunks)
	result["width"] = plan.Width
	result["height"] = plan.Height
	result["fps"] = plan.FPS
	reviewPlanFields(result, plan, shot)
	return result, nil, nil
}

func finishCancelledJob(cache *scene3d.ReviewCache, job *scene3d.ReviewJob, opName string) (any, []string, error) {
	job.Status = "cancelled"
	if err := cache.SaveJob(job); err != nil {
		return nil, nil, failure("command_failed", "cannot save cancelled job: "+err.Error(), nil)
	}
	result := jobResultMap(opName, job, nil, nil)
	delete(result, "output")
	result["operation"] = opName
	result["cancelled"] = true
	if job.OutputPath != "" {
		result["target_output"] = job.OutputPath
	}
	preserved := job.OutputPath != "" && fileExists(job.OutputPath)
	result["output_preserved"] = preserved
	if preserved {
		result["last_good_output"] = job.OutputPath
	}
	return result, nil, nil
}

func jobResultMap(op string, job *scene3d.ReviewJob, plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot) map[string]any {
	result := map[string]any{
		"operation": op, "job_id": job.JobID, "status": job.Status,
		"shot_id": job.ShotID, "from_frame": job.FromFrame, "to_frame": job.ToFrame,
		"total_frames": job.TotalFrames, "chunk_size": job.ChunkSize,
		"completed_chunks": nonNilInts(job.CompletedChunks),
		"output":           job.OutputPath,
		"keys":             stringKeyMap(job.Keys),
	}
	if job.OutputSHA256 != "" {
		result["output_sha256"] = job.OutputSHA256
	}
	if job.Error != "" {
		result["error"] = job.Error
	}
	if plan != nil {
		result["scene_id"] = plan.SceneID
		result["engine_version"] = plan.EngineVersion
		result["seed"] = plan.Seed
		poseHashes := map[string]any{}
		for k, v := range plan.PoseHashes {
			poseHashes[k] = v
		}
		result["pose_hashes"] = poseHashes
	}
	return result
}

func stringKeyMap(in map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

func appendUniqueInt(list []int, value int) []int {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
}

func verifyJobKeys(job *scene3d.ReviewJob, plan *scene3d.ReviewPlan, shot *scene3d.ReviewShot) error {
	current := map[string]string{
		"shot_frames": shot.ShotFrames.Key,
		"overlay":     shot.Overlay.Key,
		"sound":       plan.Sound.Key,
	}
	for _, c := range shot.Clips {
		current[c.Bake.ID] = c.Bake.Key
	}
	for k, v := range current {
		old, ok := job.Keys[k]
		if !ok || old != v {
			return failure("invalid_request", fmt.Sprintf("review job %q inputs changed (%s key); start a new frame_range job", job.JobID, k), map[string]any{"component": k, "old_key": old, "new_key": v})
		}
	}
	if len(job.Keys) != len(current) {
		return failure("invalid_request", fmt.Sprintf("review job %q component set changed; start a new frame_range job", job.JobID), map[string]any{"old_components": len(job.Keys), "new_components": len(current)})
	}
	return nil
}

// packSceneGLB converts a self-contained text .gltf (or an existing GLB)
// into a self-contained GLB carrying only the selected take. The installed
// scene-player requires a .glb model under its recipe directory; this is
// asset packaging, not rendering.
func validateEmbeddedResources(doc map[string]any) error {
	for _, key := range []string{"buffers", "images", "shaders"} {
		list, _ := doc[key].([]any)
		for i, raw := range list {
			entry, _ := raw.(map[string]any)
			if entry == nil {
				continue
			}
			uri, _ := entry["uri"].(string)
			if uri == "" || strings.HasPrefix(uri, "data:") {
				continue
			}
			return fmt.Errorf("%s[%d] references external uri %q; only embedded assets are supported", key, i, uri)
		}
	}
	return nil
}

func validateGLBBuffer(doc map[string]any, bin []byte) error {
	if len(bin) == 0 {
		return fmt.Errorf("asset has no binary buffer")
	}
	buffers, _ := doc["buffers"].([]any)
	if len(buffers) != 1 {
		return fmt.Errorf("expected one embedded buffer, got %d", len(buffers))
	}
	buf, ok := buffers[0].(map[string]any)
	if !ok {
		return fmt.Errorf("GLB buffer entry is malformed")
	}
	if uri, _ := buf["uri"].(string); uri != "" {
		return fmt.Errorf("GLB buffer must not carry a uri")
	}
	if raw, present := buf["byteLength"]; present {
		v, ok := numberValue(raw)
		if !ok || v < 1 || v != float64(int64(v)) || int64(v) > int64(len(bin)) {
			return fmt.Errorf("GLB buffer byteLength %v does not fit its %d-byte chunk", raw, len(bin))
		}
	} else {
		buf["byteLength"] = len(bin)
	}
	return nil
}

func packSceneGLB(asset []byte, take string) ([]byte, error) {
	var doc map[string]any
	var bin []byte
	isGLB := len(asset) >= 4 && string(asset[:4]) == "glTF"
	if isGLB {
		if len(asset) < 12 || binary.LittleEndian.Uint32(asset[4:8]) != 2 {
			return nil, fmt.Errorf("unsupported GLB header")
		}
		total := int(binary.LittleEndian.Uint32(asset[8:12]))
		if total != len(asset) {
			return nil, fmt.Errorf("GLB length %d does not match asset size %d", total, len(asset))
		}
		var jsonDoc []byte
		off := 12
		for off < len(asset) {
			if off+8 > len(asset) {
				return nil, fmt.Errorf("truncated GLB chunk header")
			}
			length := int(binary.LittleEndian.Uint32(asset[off : off+4]))
			kind := string(asset[off+4 : off+8])
			if length < 0 || off+8+length > len(asset) {
				return nil, fmt.Errorf("truncated GLB chunk %q", kind)
			}
			chunk := asset[off+8 : off+8+length]
			switch kind {
			case "JSON":
				if jsonDoc != nil {
					return nil, fmt.Errorf("GLB has multiple JSON chunks")
				}
				jsonDoc = chunk
			case "BIN\x00":
				if bin != nil {
					return nil, fmt.Errorf("GLB has multiple BIN chunks")
				}
				bin = chunk
			}
			off += 8 + length
		}
		if len(jsonDoc) == 0 {
			return nil, fmt.Errorf("GLB has no JSON chunk")
		}
		if err := json.Unmarshal(jsonDoc, &doc); err != nil {
			return nil, fmt.Errorf("invalid GLB JSON: %w", err)
		}
		if err := validateEmbeddedResources(doc); err != nil {
			return nil, err
		}
		if err := validateGLBBuffer(doc, bin); err != nil {
			return nil, err
		}
	} else {
		if err := json.Unmarshal(asset, &doc); err != nil {
			return nil, fmt.Errorf("invalid glTF JSON: %w", err)
		}
		if err := validateEmbeddedResources(doc); err != nil {
			return nil, err
		}
		buffers, _ := doc["buffers"].([]any)
		if len(buffers) != 1 {
			return nil, fmt.Errorf("expected one embedded buffer, got %d", len(buffers))
		}
		buf, ok := buffers[0].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("glTF buffer entry is malformed")
		}
		uri, _ := buf["uri"].(string)
		if !strings.HasPrefix(uri, "data:") {
			return nil, fmt.Errorf("glTF buffer is not embedded as a data URI")
		}
		comma := strings.IndexByte(uri, ',')
		if comma < 0 {
			return nil, fmt.Errorf("invalid data URI buffer")
		}
		if !strings.Contains(uri[:comma], ";base64") {
			return nil, fmt.Errorf("glTF buffer data URI is not base64 encoded")
		}
		var err error
		bin, err = base64.StdEncoding.DecodeString(uri[comma+1:])
		if err != nil {
			return nil, fmt.Errorf("invalid base64 buffer: %w", err)
		}
		if len(bin) == 0 {
			return nil, fmt.Errorf("asset has no binary buffer")
		}
		buf["byteLength"] = len(bin)
		delete(buf, "uri")
	}
	if take != "" {
		anims, _ := doc["animations"].([]any)
		kept := make([]any, 0, len(anims))
		for _, a := range anims {
			m, _ := a.(map[string]any)
			if name, _ := m["name"].(string); name == take {
				kept = append(kept, a)
			}
		}
		if len(kept) == 0 {
			return nil, fmt.Errorf("take %q not found in asset", take)
		}
		doc["animations"] = kept
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	binPad := append([]byte(nil), bin...)
	for len(binPad)%4 != 0 {
		binPad = append(binPad, 0)
	}
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	total := 12 + 8 + len(jsonBytes) + 8 + len(binPad)
	_ = binary.Write(&out, binary.LittleEndian, uint32(total))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jsonBytes)))
	out.WriteString("JSON")
	out.Write(jsonBytes)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(binPad)))
	out.WriteString("BIN\x00")
	out.Write(binPad)
	return out.Bytes(), nil
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := copyHash(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func copyHash(h interface{ Write([]byte) (int, error) }, r interface{ Read([]byte) (int, error) }) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := h.Write(buf[:n]); werr != nil {
				return total, werr
			}
			total += int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return total, nil
			}
			return total, err
		}
	}
}
