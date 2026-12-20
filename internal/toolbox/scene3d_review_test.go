package toolbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kayiik/facet/internal/scene3d"
)

func reviewTestScene(t *testing.T) (scenePath, projectDir string) {
	t.Helper()
	root := filepath.Join("..", "..")
	scene := filepath.Join(root, "fixtures", "human-motion", "scene3d-review.json")
	if _, err := os.Stat(scene); err != nil {
		t.Fatalf("tracked review fixture missing: %v", err)
	}
	return scene, root
}

// cameraFreeReviewScene copies the tracked review fixture but replaces its
// camera with the legacy/default camera record (id only, no explicit
// position, focal length or look-at actor). Released scene-player@0.2.0
// renders this scene unchanged; candidate 0.3.0 does too.
func cameraFreeReviewScene(t *testing.T) (scenePath, projectDir string) {
	t.Helper()
	scene, root := reviewTestScene(t)
	data, err := os.ReadFile(scene)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["cameras"] = []any{map[string]any{"id": "cam-a"}}
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "scene3d-review-camera-free.json")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return path, root
}

func runReviewRequest(t *testing.T, req map[string]any, timeout time.Duration) Envelope {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	env := RunContext(ctx, "scene3d_review", data)
	if env.OK {
		assertResultConforms(t, "scene3d_review", env.Result)
	}
	return env
}

func reviewResultMap(t *testing.T, env Envelope) map[string]any {
	t.Helper()
	var out map[string]any
	raw, err := json.Marshal(env.Result)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func requireReviewRenderRuntime(t *testing.T) {
	t.Helper()
	if _, err := requireReviewRuntime(); err != nil {
		t.Skipf("3D player render runtime unavailable: %v", err)
	}
}

func TestScene3DReviewInspectReportsComponentCachesAndStaleReasons(t *testing.T) {
	scene, root := reviewTestScene(t)
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	base := map[string]any{
		"operation": "inspect", "scene_path": scene, "project_dir": root,
		"cache_dir": cacheDir,
		"settings":  map[string]any{"width": 160, "height": 90},
	}
	env := runReviewRequest(t, base, 30*time.Second)
	if !env.OK {
		t.Fatalf("inspect: %+v", env.Error)
	}
	result := reviewResultMap(t, env)
	components, _ := result["components"].([]any)
	// 4 clips: bake x4 + shot_frames + overlay + sound.
	if len(components) != 7 {
		t.Fatalf("components = %d, want 7: %#v", len(components), components)
	}
	if result["cache_hits"].(float64) != 0 || result["cache_misses"].(float64) != 7 || result["all_hit"] != false {
		t.Fatalf("cold inspect counts = hits %v misses %v all_hit %v", result["cache_hits"], result["cache_misses"], result["all_hit"])
	}

	// Put a component artifact in the cache under its current key.
	opts := scene3d.ReviewOptions{
		EngineVersion: result["engine_version"].(string), Seed: result["seed"].(string),
		Settings: map[string]any{"width": 160, "height": 90},
	}
	plan, err := scene3d.BuildReviewPlan(scene, root, opts)
	if err != nil {
		t.Fatal(err)
	}
	cache := scene3d.NewReviewCache(cacheDir)
	artifact := filepath.Join(dir, "shot.bin")
	if err := os.WriteFile(artifact, []byte("picture"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, clip := range plan.Clips {
		if _, err := cache.Commit(clip.Bake, artifact, "bake.json", nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, shot := range plan.Shots {
		if _, err := cache.Commit(shot.ShotFrames, artifact, "frames.mp4", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.Commit(shot.Overlay, artifact, "overlay.filter", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cache.Commit(plan.Sound, artifact, "sound.wav", nil); err != nil {
		t.Fatal(err)
	}
	env = runReviewRequest(t, base, 30*time.Second)
	if !env.OK {
		t.Fatalf("warm inspect: %+v", env.Error)
	}
	result = reviewResultMap(t, env)
	if result["cache_hits"].(float64) != 7 || result["all_hit"] != true {
		t.Fatalf("warm inspect counts = hits %v all_hit %v", result["cache_hits"], result["all_hit"])
	}

	// A stale engine names engine_version on every component and misses.
	changed := cloneReviewMap(base)
	changed["engine_version"] = "scene-player@9.9.9"
	env = runReviewRequest(t, changed, 30*time.Second)
	if !env.OK {
		t.Fatalf("engine inspect: %+v", env.Error)
	}
	result = reviewResultMap(t, env)
	if result["stale_components"].(float64) != 7 {
		t.Fatalf("stale_components = %v, want 7", result["stale_components"])
	}
	for _, raw := range result["components"].([]any) {
		c := raw.(map[string]any)
		if c["hit"] != false || c["stale"] != true {
			t.Fatalf("component after engine change = %#v", c)
		}
		reasons, _ := c["invalidated_by"].([]any)
		found := false
		for _, r := range reasons {
			if r == "engine_version" {
				found = true
			}
		}
		if !found {
			t.Errorf("component %v stale reasons = %v, want engine_version", c["component_id"], reasons)
		}
	}
}

func TestScene3DReviewEngineIdentityIncludesImplementationDigest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FACET_HOME", home)
	writeRecipe := func(version, body string) {
		t.Helper()
		dir := filepath.Join(home, "recipes", "scene-player@"+version, "scene-player")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"id":"scene-player","version":"` + version + `"}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "recipe.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "recipe.mjs"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeRecipe("0.2.0", "export function renderFrame() { return 0; }\n")
	writeRecipe("0.3.0", "export function renderFrame() { return 1; }\n")
	dir, version, err := installedScenePlayer()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.ToSlash(dir), "scene-player@0.3.0/") {
		t.Fatalf("installed recipe = %s, want candidate 0.3.0 preferred over 0.2.0", dir)
	}
	if !strings.HasPrefix(version, "scene-player@0.3.0+sha256:") || len(version) != len("scene-player@0.3.0+sha256:")+64 {
		t.Fatalf("engine identity = %q, want scene-player@0.3.0+sha256:<64 hex>", version)
	}
	if got := reviewEngineVersion(""); got != version {
		t.Fatalf("default engine = %q, want %q", got, version)
	}
	if got := reviewEngineVersion("scene-player@0.3.0"); got != version {
		t.Fatalf("pinned base engine = %q, want content-keyed %q", got, version)
	}

	// An implementation edit at the same declared version changes the
	// engine identity and invalidates every component key.
	writeRecipe("0.3.0", "export function renderFrame() { return 2; }\n")
	_, changed, err := installedScenePlayer()
	if err != nil {
		t.Fatal(err)
	}
	if changed == version || !strings.HasPrefix(changed, "scene-player@0.3.0+sha256:") {
		t.Fatalf("implementation edit did not change engine identity: %q -> %q", version, changed)
	}
	scene, root := reviewTestScene(t)
	opts := scene3d.ReviewOptions{EngineVersion: version, Seed: "seed-1", Settings: map[string]any{"width": 160, "height": 90}}
	before, err := scene3d.BuildReviewPlan(scene, root, opts)
	if err != nil {
		t.Fatal(err)
	}
	cache := scene3d.NewReviewCache(filepath.Join(t.TempDir(), "cache"))
	artifact := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(artifact, []byte("old-implementation"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, comp := range reviewComponents(before) {
		if _, err := cache.Commit(comp, artifact, "artifact.bin", nil); err != nil {
			t.Fatal(err)
		}
	}
	opts.EngineVersion = changed
	after, err := scene3d.BuildReviewPlan(scene, root, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, comp := range reviewComponents(after) {
		state := cache.Inspect(comp)
		if state.Hit || !state.Stale {
			t.Errorf("%s after implementation edit: hit=%v stale=%v", comp.ID, state.Hit, state.Stale)
		}
		found := false
		for _, reason := range state.InvalidatedBy {
			if reason == "engine_version" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s after implementation edit stale reasons = %v, want engine_version", comp.ID, state.InvalidatedBy)
		}
	}
}

func TestScene3DReviewRuntimeCacheReusePreviewDiffAndJobs(t *testing.T) {
	requireReviewRenderRuntime(t)
	// Camera-free scene: released scene-player@0.2.0 renders it without the
	// 0.3.0 director props, while candidate 0.3.0 renders the same default
	// camera. Camera-framed shots are covered by the 0.3.0 candidate test and
	// the 0.2.0 refusal test below.
	scene, root := cameraFreeReviewScene(t)
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	baseReq := func(op string) map[string]any {
		return map[string]any{
			"operation": op, "scene_path": scene, "project_dir": root,
			"cache_dir":       cacheDir,
			"settings":        map[string]any{"width": 160, "height": 90},
			"timeout_seconds": 180,
		}
	}

	// Cold preview warms every component and publishes its output.
	req := baseReq("preview")
	req["output_path"] = filepath.Join(dir, "preview.mp4")
	env := runReviewRequest(t, req, 4*time.Minute)
	if !env.OK {
		t.Fatalf("preview: %+v", env.Error)
	}
	assertArtifacts(t, "scene3d_review", env, 1)
	preview := reviewResultMap(t, env)
	if preview["status"] != "completed" || preview["output_frames"].(float64) != 69 {
		t.Fatalf("preview result = %#v", preview)
	}
	if preview["cache_misses"].(float64) != 7 || preview["cache_hits"].(float64) != 0 {
		t.Fatalf("cold preview counts = hits %v misses %v", preview["cache_hits"], preview["cache_misses"])
	}
	// The bake cache holds the packed GLB each clip render consumes.
	for _, raw := range preview["components"].([]any) {
		c := raw.(map[string]any)
		id, _ := c["component_id"].(string)
		if len(id) > 5 && id[:5] == "bake:" {
			artifact, _ := c["artifact"].(string)
			if filepath.Ext(artifact) != ".glb" {
				t.Errorf("bake component %s artifact = %q, want packed .glb", id, artifact)
			}
			if _, err := os.Stat(artifact); err != nil {
				t.Errorf("bake component %s artifact missing: %v", id, err)
			}
		}
	}
	baseKeys := preview["keys"].(map[string]any)
	basePoses := preview["pose_hashes"].(map[string]any)
	baseSHA := preview["output_sha256"].(string)
	rt, err := requireReviewRuntime()
	if err != nil {
		t.Fatal(err)
	}
	baseFrames := decodeReviewFrames(t, rt, filepath.Join(dir, "preview.mp4"))
	baseAudio := decodeReviewAudioMD5(t, rt, filepath.Join(dir, "preview.mp4"))

	// Warm preview reuses every component.
	req = baseReq("preview")
	req["output_path"] = filepath.Join(dir, "preview-warm.mp4")
	env = runReviewRequest(t, req, 4*time.Minute)
	if !env.OK {
		t.Fatalf("warm preview: %+v", env.Error)
	}
	warm := reviewResultMap(t, env)
	if warm["cache_misses"].(float64) != 0 || warm["cache_hits"].(float64) != 7 || warm["all_hit"] != true {
		t.Fatalf("warm preview counts = hits %v misses %v all_hit %v", warm["cache_hits"], warm["cache_misses"], warm["all_hit"])
	}
	if warm["output_sha256"] != baseSHA {
		t.Errorf("warm preview output sha changed: %v -> %v", baseSHA, warm["output_sha256"])
	}

	// Sound-only change misses only sound; every picture key and pose hash stays.
	req = baseReq("preview")
	req["output_path"] = filepath.Join(dir, "preview-sound.mp4")
	req["sound_settings"] = map[string]any{"gain_db": -6}
	env = runReviewRequest(t, req, 4*time.Minute)
	if !env.OK {
		t.Fatalf("sound-only preview: %+v", env.Error)
	}
	sound := reviewResultMap(t, env)
	if sound["cache_misses"].(float64) != 1 || sound["cache_hits"].(float64) != 6 {
		t.Fatalf("sound-only counts = hits %v misses %v, want 6/1", sound["cache_hits"], sound["cache_misses"])
	}
	soundKeys := sound["keys"].(map[string]any)
	if soundKeys["sound"] == baseKeys["sound"] {
		t.Error("sound-only change did not change sound key")
	}
	for id, key := range baseKeys {
		if id == "sound" {
			continue
		}
		if soundKeys[id] != key {
			t.Errorf("sound-only change changed picture key %s", id)
		}
	}
	assertSamePoseHashes(t, basePoses, sound["pose_hashes"].(map[string]any))
	soundFrames := decodeReviewFrames(t, rt, filepath.Join(dir, "preview-sound.mp4"))
	if !sameStringSlices(baseFrames, soundFrames) {
		t.Error("sound-only change altered the decoded picture")
	}
	if audio := decodeReviewAudioMD5(t, rt, filepath.Join(dir, "preview-sound.mp4")); audio == baseAudio {
		t.Error("sound-only change did not alter decoded audio")
	}

	// Team colour change misses only this shot's overlay; pose hashes hold.
	req = baseReq("preview")
	req["output_path"] = filepath.Join(dir, "preview-color.mp4")
	req["team_colors"] = map[string]string{"hero": "#ff0000"}
	env = runReviewRequest(t, req, 4*time.Minute)
	if !env.OK {
		t.Fatalf("team-colour preview: %+v", env.Error)
	}
	colored := reviewResultMap(t, env)
	if colored["cache_misses"].(float64) != 1 || colored["cache_hits"].(float64) != 6 {
		t.Fatalf("team-colour counts = hits %v misses %v, want 6/1", colored["cache_hits"], colored["cache_misses"])
	}
	coloredKeys := colored["keys"].(map[string]any)
	if coloredKeys["overlay:shot-1"] == baseKeys["overlay:shot-1"] {
		t.Error("team colour change did not change overlay key")
	}
	if coloredKeys["shot_frames:shot-1"] != baseKeys["shot_frames:shot-1"] {
		t.Error("team colour change changed shot frames key")
	}
	assertSamePoseHashes(t, basePoses, colored["pose_hashes"].(map[string]any))
	coloredFrames := decodeReviewFrames(t, rt, filepath.Join(dir, "preview-color.mp4"))
	if sameStringSlices(baseFrames, coloredFrames) {
		t.Error("team colour change did not alter the decoded picture")
	}

	// Warm-versus-clean diff renders the same shot into a fresh cache and
	// compares decoded video frame hashes and audio md5.
	req = baseReq("diff")
	req["shot_id"] = "shot-1"
	env = runReviewRequest(t, req, 6*time.Minute)
	if !env.OK {
		t.Fatalf("diff: %+v", env.Error)
	}
	diff := reviewResultMap(t, env)
	if diff["identical"] != true || diff["frame_hashes_match"] != true || diff["audio_identical"] != true ||
		diff["output_sha256_match"] != true || diff["differing_frames"].(float64) != 0 {
		t.Fatalf("warm-vs-clean diff = %#v", diff)
	}
	if diff["warm_cache_misses"].(float64) != 0 || diff["clean_cache_misses"].(float64) != 7 {
		t.Fatalf("diff cache counts warm=%v/%v clean=%v/%v", diff["warm_cache_hits"], diff["warm_cache_misses"], diff["clean_cache_hits"], diff["clean_cache_misses"])
	}

	// Frame-range jobs are chunked and resumable. A cancelled job leaves
	// the last good output byte-for-byte intact; resume completes and is
	// idempotent once done.
	target := filepath.Join(dir, "range.mp4")
	if err := os.WriteFile(target, []byte("last-good-output"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := scene3d.NewReviewCache(cacheDir)
	if err := cache.RequestCancel("job-review"); err != nil {
		t.Fatal(err)
	}
	req = baseReq("frame_range")
	req["job_id"] = "job-review"
	req["output_path"] = target
	req["from_frame"] = 0
	req["to_frame"] = 5
	req["chunk_size"] = 2
	env = runReviewRequest(t, req, 2*time.Minute)
	if !env.OK {
		t.Fatalf("cancelled frame_range: %+v", env.Error)
	}
	cancelled := reviewResultMap(t, env)
	if cancelled["cancelled"] != true || cancelled["output_preserved"] != true || cancelled["status"] != "cancelled" {
		t.Fatalf("cancelled job result = %#v", cancelled)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "last-good-output" {
		t.Fatalf("last good output changed: %q, %v", b, err)
	}

	// First resume completes all three chunks.
	req = map[string]any{"operation": "resume", "job_id": "job-review", "cache_dir": cacheDir, "timeout_seconds": 120}
	env = runReviewRequest(t, req, 2*time.Minute)
	if !env.OK {
		t.Fatalf("resume cancelled job: %+v", env.Error)
	}
	assertArtifacts(t, "scene3d_review", env, 1)
	resumed := reviewResultMap(t, env)
	if resumed["status"] != "completed" || resumed["resumed"] != true || resumed["chunk_count"].(float64) != 3 {
		t.Fatalf("resumed job = %#v", resumed)
	}
	if chunks, _ := resumed["completed_chunks"].([]any); len(chunks) != 3 {
		t.Fatalf("completed_chunks = %v, want 3", resumed["completed_chunks"])
	}
	if info, err := os.Stat(target); err != nil || info.Size() == 0 {
		t.Fatalf("completed output missing: %v %v", info, err)
	}

	// Simulate a checkpointed job interrupted after chunk 0: removing chunk
	// 1 and marking the job cancelled makes resume reuse chunk 0.
	loaded, err := cache.LoadJob("job-review")
	if err != nil {
		t.Fatal(err)
	}
	loaded.Status = "cancelled"
	loaded.CompletedChunks = []int{0}
	if err := cache.SaveJob(loaded); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cache.JobChunkPath("job-review", 1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cache.JobChunkPath("job-review", 2)); err != nil {
		t.Fatal(err)
	}
	env = runReviewRequest(t, req, 2*time.Minute)
	if !env.OK {
		t.Fatalf("resume partial job: %+v", env.Error)
	}
	partial := reviewResultMap(t, env)
	if partial["status"] != "completed" || len(partial["completed_chunks"].([]any)) != 3 {
		t.Fatalf("partial resume = %#v", partial)
	}

	// Resuming a completed job reports it without re-rendering.
	env = runReviewRequest(t, req, 30*time.Second)
	if !env.OK {
		t.Fatalf("resume completed job: %+v", env.Error)
	}
	done := reviewResultMap(t, env)
	if done["already_completed"] != true || done["status"] != "completed" {
		t.Fatalf("already completed resume = %#v", done)
	}

	// Cancel records the request and keeps the completed output.
	req = map[string]any{"operation": "cancel", "job_id": "job-review", "cache_dir": cacheDir}
	env = runReviewRequest(t, req, 30*time.Second)
	if !env.OK {
		t.Fatalf("cancel: %+v", env.Error)
	}
	cancelResult := reviewResultMap(t, env)
	if cancelResult["cancel_requested"] != true || cancelResult["last_good_output"] != target {
		t.Fatalf("cancel result = %#v", cancelResult)
	}
}

func assertSamePoseHashes(t *testing.T, want, got map[string]any) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("pose hash count = %d, want %d", len(got), len(want))
	}
	for id, hash := range want {
		if got[id] != hash {
			t.Errorf("pose hash for %s changed: %v -> %v", id, hash, got[id])
		}
	}
}

func sameStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func decodeReviewFrames(t *testing.T, rt *reviewRuntime, path string) []string {
	t.Helper()
	hashes, err := ffmpegFramemd5(context.Background(), rt.ffmpeg, path)
	if err != nil {
		t.Fatalf("decode frames of %s: %v", path, err)
	}
	return hashes
}

func decodeReviewAudioMD5(t *testing.T, rt *reviewRuntime, path string) string {
	t.Helper()
	sum, err := ffmpegAudioMD5(context.Background(), rt.ffmpeg, path)
	if err != nil {
		t.Fatalf("decode audio of %s: %v", path, err)
	}
	return sum
}

func findReviewComponent(result map[string]any, id string) map[string]any {
	list, _ := result["components"].([]any)
	for _, raw := range list {
		item, _ := raw.(map[string]any)
		if item != nil && item["component_id"] == id {
			return item
		}
	}
	return nil
}

func containsAnyString(value any, want string) bool {
	switch list := value.(type) {
	case []string:
		for _, s := range list {
			if s == want {
				return true
			}
		}
	case []any:
		for _, raw := range list {
			if s, ok := raw.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}

// requireReviewDirectorRuntime stages the candidate scene-player@0.3.0
// director recipe (recipes PR #18) for tests that need cuts/cameraTrack/
// lookTrack/lens props. When only released 0.2.0 is installed the candidate
// test skips with a message naming the candidate stage; it does not silently
// pass against 0.2.0.
func requireReviewDirectorRuntime(t *testing.T) *reviewRuntime {
	t.Helper()
	rt, err := requireReviewRuntime()
	if err != nil {
		t.Skipf("3D player render runtime unavailable: %v", err)
	}
	version, props, err := readScenePlayerManifest(rt.recipeDir)
	if err != nil {
		t.Fatalf("read installed recipe manifest: %v", err)
	}
	_, hasCuts := props["cuts"]
	_, hasLens := props["lens"]
	if version != "scene-player@0.3.0" || !hasCuts || !hasLens {
		t.Skipf("candidate scene-player@0.3.0 director recipe (recipes PR #18) is not installed; found %s (cuts=%v lens=%v) — stage the candidate FACET_HOME to run this candidate test", version, hasCuts, hasLens)
	}
	return rt
}

// TestScene3DReviewRefusesExplicitCameraFramingOnReleasedRecipe proves that
// released scene-player@0.2.0 cannot silently ignore a camera edit: every
// render operation returns a named dependency_missing refusal naming the
// installed 0.2.0 and required 0.3.0, while inspect still reports keys.
func TestScene3DReviewRefusesExplicitCameraFramingOnReleasedRecipe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FACET_HOME", home)
	recipeDir := filepath.Join(home, "recipes", "scene-player@0.2.0", "scene-player")
	if err := os.MkdirAll(recipeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"scene-player","version":"0.2.0","props_schema":{"type":"object","properties":{"model":{"type":"string"},"clip":{"type":"string"},"look":{"type":"string"},"scale":{"type":"string"}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.mjs"), []byte("export function renderFrame() { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scene, root := reviewTestScene(t)
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	// Inspect does not render, so it still reports the 0.2.0 engine identity.
	inspect := runReviewRequest(t, map[string]any{
		"operation": "inspect", "scene_path": scene, "project_dir": root, "cache_dir": cacheDir,
		"settings": map[string]any{"width": 160, "height": 90},
	}, 30*time.Second)
	if !inspect.OK {
		t.Fatalf("inspect on 0.2.0: %+v", inspect.Error)
	}
	if got := reviewResultMap(t, inspect)["engine_version"].(string); !strings.HasPrefix(got, "scene-player@0.2.0+sha256:") {
		t.Fatalf("inspect engine_version = %q, want scene-player@0.2.0+sha256:<digest>", got)
	}
	// Preview, diff and frame_range all refuse explicit camera framing.
	for _, tc := range []struct {
		op     string
		extra  map[string]any
		output string
	}{
		{"preview", map[string]any{"output_path": filepath.Join(dir, "refused-preview.mp4")}, filepath.Join(dir, "refused-preview.mp4")},
		{"diff", map[string]any{"shot_id": "shot-1"}, ""},
		{"frame_range", map[string]any{"output_path": filepath.Join(dir, "refused-range.mp4"), "job_id": "job-refused", "from_frame": 0, "to_frame": 3}, filepath.Join(dir, "refused-range.mp4")},
	} {
		t.Run(tc.op, func(t *testing.T) {
			req := map[string]any{
				"operation": tc.op, "scene_path": scene, "project_dir": root, "cache_dir": cacheDir,
				"settings": map[string]any{"width": 160, "height": 90},
			}
			for k, v := range tc.extra {
				req[k] = v
			}
			env := runReviewRequest(t, req, 30*time.Second)
			if env.OK || env.Error == nil {
				t.Fatalf("%s unexpectedly rendered: %+v", tc.op, env)
			}
			if env.Error.Code != "dependency_missing" {
				t.Fatalf("%s error code = %q, want dependency_missing", tc.op, env.Error.Code)
			}
			for _, want := range []string{"scene-player@0.2.0", "scene-player@0.3.0", "camera framing"} {
				if !strings.Contains(env.Error.Message, want) {
					t.Errorf("%s refusal message %q does not name %q", tc.op, env.Error.Message, want)
				}
			}
			if env.Error.Details["installed_engine"] != "scene-player@0.2.0" ||
				env.Error.Details["required_engine"] != "scene-player@0.3.0" ||
				env.Error.Details["feature"] != "camera_framing" ||
				env.Error.Details["refusal"] != "camera_framing_requires_scene_player_0.3.0" {
				t.Errorf("%s refusal details = %#v", tc.op, env.Error.Details)
			}
			if !containsAnyString(env.Error.Details["missing_props"], "cuts") || !containsAnyString(env.Error.Details["missing_props"], "lens") {
				t.Errorf("%s missing_props = %v, want cuts and lens", tc.op, env.Error.Details["missing_props"])
			}
			if tc.output != "" {
				if _, err := os.Stat(tc.output); !os.IsNotExist(err) {
					t.Errorf("%s wrote output despite refusal: %v", tc.op, err)
				}
			}
		})
	}
	if entries, err := os.ReadDir(filepath.Join(cacheDir, "jobs")); err == nil && len(entries) != 0 {
		t.Errorf("refused frame_range wrote job state: %v", entries)
	}

	// A legacy/default camera with no explicit framing is not refused by the
	// 0.2.0 director compatibility check; it proceeds to the normal runtime.
	camera := &scene3d.Camera{ID: "cam-a"}
	shot := &scene3d.ReviewShot{Shot: scene3d.Shot{ID: "shot-1", CameraID: "cam-a"}, Camera: camera}
	if reviewShotNeedsCameraFraming(shot) {
		t.Fatal("camera-only shot was treated as explicit framing")
	}
	if err := checkReviewShotDirectorSupport(shot); err != nil {
		t.Fatalf("camera-only shot refused on 0.2.0: %v", err)
	}
	for _, tc := range []struct {
		name string
		cam  scene3d.Camera
	}{
		{"position", scene3d.Camera{ID: "cam-a", Position: &[3]float64{1, 2, 3}}},
		{"focal", scene3d.Camera{ID: "cam-a", FocalLengthMM: 35}},
		{"look-at", scene3d.Camera{ID: "cam-a", LookAtActorID: "hero"}},
	} {
		c := tc.cam
		if err := checkReviewShotDirectorSupport(&scene3d.ReviewShot{Shot: scene3d.Shot{ID: "shot-1", CameraID: "cam-a"}, Camera: &c}); err == nil {
			t.Errorf("%s framing was not refused on 0.2.0", tc.name)
		}
	}
}

// Candidate 0.3.0 (recipes PR #18): explicit camera edits re-render only the
// affected shot and change its decoded picture while pose hashes hold.
func TestScene3DReviewCandidate030CameraChangeRerendersOnlyItsShot(t *testing.T) {
	rt := requireReviewDirectorRuntime(t)
	root := filepath.Join("..", "..")
	sceneData, err := os.ReadFile(filepath.Join(root, "fixtures", "human-motion", "scene3d-review.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(sceneData, &raw); err != nil {
		t.Fatal(err)
	}
	raw["cameras"] = []any{
		map[string]any{"id": "cam-a", "focal_length_mm": 35.0, "position": []any{3.0, 1.8, 4.6}, "look_at_actor_id": "hero"},
		map[string]any{"id": "cam-b", "focal_length_mm": 55.0, "position": []any{2.0, 2.0, 5.0}, "look_at_actor_id": "partner"},
	}
	raw["shots"] = []any{
		map[string]any{"id": "shot-1", "camera_id": "cam-a", "clip_ids": []any{"run-clip"}, "start_frame": 0, "end_frame": 8},
		map[string]any{"id": "shot-2", "camera_id": "cam-b", "clip_ids": []any{"kick-clip"}, "start_frame": 39, "end_frame": 47},
	}
	sceneDir := t.TempDir()
	scenePath := filepath.Join(sceneDir, "scene3d.json")
	writeScene := func() {
		t.Helper()
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(scenePath, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cacheDir := filepath.Join(t.TempDir(), "cache")
	outDir := t.TempDir()
	preview := func(shotID, name string) map[string]any {
		t.Helper()
		req := map[string]any{
			"operation": "preview", "scene_path": scenePath, "project_dir": root,
			"cache_dir": cacheDir, "shot_id": shotID,
			"output_path":     filepath.Join(outDir, name),
			"settings":        map[string]any{"width": 160, "height": 90},
			"timeout_seconds": 180,
		}
		env := runReviewRequest(t, req, 4*time.Minute)
		if !env.OK {
			t.Fatalf("preview %s: %+v", name, env.Error)
		}
		assertArtifacts(t, "scene3d_review", env, 1)
		return reviewResultMap(t, env)
	}
	writeScene()
	baseShot1 := preview("shot-1", "shot1-base.mp4")
	baseShot2 := preview("shot-2", "shot2-base.mp4")
	basePoses := baseShot1["pose_hashes"].(map[string]any)
	assertSamePoseHashes(t, basePoses, baseShot2["pose_hashes"].(map[string]any))
	baseKeys := baseShot1["keys"].(map[string]any)
	baseShot1Frames := decodeReviewFrames(t, rt, filepath.Join(outDir, "shot1-base.mp4"))
	baseShot2Frames := decodeReviewFrames(t, rt, filepath.Join(outDir, "shot2-base.mp4"))
	baseShot2SHA := baseShot2["output_sha256"].(string)

	// Position-only edit on cam-a: shot-1 re-renders its picture; shot-2's
	// camera, key and cached frames stay put.
	camA := raw["cameras"].([]any)[0].(map[string]any)
	camA["position"] = []any{1.2, 1.0, 2.4}
	writeScene()
	// Inspection before re-rendering names the camera as the stale reason
	// for shot-1 while shot-2 stays a clean hit.
	inspectEnv := runReviewRequest(t, map[string]any{
		"operation": "inspect", "scene_path": scenePath, "project_dir": root,
		"cache_dir": cacheDir, "settings": map[string]any{"width": 160, "height": 90},
	}, 30*time.Second)
	if !inspectEnv.OK {
		t.Fatalf("inspect after camera edit: %+v", inspectEnv.Error)
	}
	inspect := reviewResultMap(t, inspectEnv)
	shot1Comp := findReviewComponent(inspect, "shot_frames:shot-1")
	if shot1Comp == nil || shot1Comp["hit"] != false || shot1Comp["stale"] != true {
		t.Fatalf("shot-1 frames after cam-a edit = %#v", shot1Comp)
	}
	if !containsAnyString(shot1Comp["invalidated_by"], "camera") {
		t.Errorf("shot-1 stale reasons = %#v, want camera", shot1Comp["invalidated_by"])
	}
	shot2Comp := findReviewComponent(inspect, "shot_frames:shot-2")
	if shot2Comp == nil || shot2Comp["hit"] != true || shot2Comp["stale"] != false {
		t.Fatalf("shot-2 frames after cam-a edit = %#v", shot2Comp)
	}
	posShot1 := preview("shot-1", "shot1-pos.mp4")
	if posShot1["cache_misses"].(float64) != 1 || posShot1["cache_hits"].(float64) != 6 {
		t.Fatalf("camera position edit counts = hits %v misses %v, want 6/1", posShot1["cache_hits"], posShot1["cache_misses"])
	}
	posKeys := posShot1["keys"].(map[string]any)
	if posKeys["shot_frames:shot-1"] == baseKeys["shot_frames:shot-1"] {
		t.Error("camera position edit did not change shot-1 frames key")
	}
	if posKeys["shot_frames:shot-2"] != baseKeys["shot_frames:shot-2"] {
		t.Error("camera position edit changed shot-2 frames key")
	}
	assertSamePoseHashes(t, basePoses, posShot1["pose_hashes"].(map[string]any))
	posShot1Frames := decodeReviewFrames(t, rt, filepath.Join(outDir, "shot1-pos.mp4"))
	if sameStringSlices(baseShot1Frames, posShot1Frames) {
		t.Error("camera position edit did not change shot-1 decoded picture")
	}

	// Previewing the other shot after cam-a's edit reuses every component
	// and produces the same picture as before.
	shot2Again := preview("shot-2", "shot2-pos.mp4")
	if shot2Again["all_hit"] != true || shot2Again["cache_misses"].(float64) != 0 {
		t.Fatalf("shot-2 after cam-a edit: all_hit=%v hits=%v misses=%v", shot2Again["all_hit"], shot2Again["cache_hits"], shot2Again["cache_misses"])
	}
	if shot2Again["output_sha256"] != baseShot2SHA {
		t.Errorf("shot-2 output sha changed: %v -> %v", baseShot2SHA, shot2Again["output_sha256"])
	}
	shot2AgainFrames := decodeReviewFrames(t, rt, filepath.Join(outDir, "shot2-pos.mp4"))
	if !sameStringSlices(baseShot2Frames, shot2AgainFrames) {
		t.Error("cam-a edit changed shot-2 decoded picture")
	}

	// Focal-only edit on cam-a after restoring its position also changes
	// shot-1's decoded picture while pose hashes stay put.
	camA["position"] = []any{3.0, 1.8, 4.6}
	camA["focal_length_mm"] = 16.0
	writeScene()
	focalShot1 := preview("shot-1", "shot1-focal.mp4")
	focalShot1Frames := decodeReviewFrames(t, rt, filepath.Join(outDir, "shot1-focal.mp4"))
	if sameStringSlices(baseShot1Frames, focalShot1Frames) {
		t.Error("camera focal edit did not change shot-1 decoded picture")
	}
	assertSamePoseHashes(t, basePoses, focalShot1["pose_hashes"].(map[string]any))
}

func TestScene3DReviewRuntimeInFlightCancelResumePreservesLastGoodOutput(t *testing.T) {
	requireReviewRenderRuntime(t)
	// Camera-free scene so the in-flight job test exercises the released
	// 0.2.0 runtime as well as candidate 0.3.0.
	scene, root := cameraFreeReviewScene(t)
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	baseReq := func(op string) map[string]any {
		return map[string]any{
			"operation": op, "scene_path": scene, "project_dir": root,
			"cache_dir":       cacheDir,
			"settings":        map[string]any{"width": 160, "height": 90},
			"timeout_seconds": 180,
		}
	}
	warmReq := baseReq("preview")
	warmReq["output_path"] = filepath.Join(dir, "warm.mp4")
	env := runReviewRequest(t, warmReq, 4*time.Minute)
	if !env.OK {
		t.Fatalf("warm preview: %+v", env.Error)
	}

	target := filepath.Join(dir, "inflight.mp4")
	const lastGood = "last-good-output-before-inflight-cancel"
	if err := os.WriteFile(target, []byte(lastGood), 0o644); err != nil {
		t.Fatal(err)
	}
	const jobID = "job-inflight"
	req := baseReq("frame_range")
	req["job_id"] = jobID
	req["output_path"] = target
	req["from_frame"] = 0
	req["to_frame"] = 23
	req["chunk_size"] = 1
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	type workerResult struct {
		env Envelope
		err error
	}
	done := make(chan workerResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		done <- workerResult{env: RunContext(ctx, "scene3d_review", data)}
	}()
	cache := scene3d.NewReviewCache(cacheDir)
	deadline := time.Now().Add(2 * time.Minute)
	sawProgress := false
	for time.Now().Before(deadline) {
		select {
		case res := <-done:
			t.Fatalf("frame_range finished before cancel could be delivered: %+v %v", res.env, res.err)
		default:
		}
		job, loadErr := cache.LoadJob(jobID)
		if loadErr == nil && job.Status == "running" && len(job.CompletedChunks) >= 1 {
			sawProgress = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !sawProgress {
		t.Fatal("frame_range never reached a running checkpoint to cancel in flight")
	}
	cancelEnv := runReviewRequest(t, map[string]any{
		"operation": "cancel", "job_id": jobID, "cache_dir": cacheDir,
	}, 30*time.Second)
	if !cancelEnv.OK {
		t.Fatalf("in-flight cancel: %+v", cancelEnv.Error)
	}
	if cancelResult := reviewResultMap(t, cancelEnv); cancelResult["cancel_requested"] != true {
		t.Fatalf("cancel result = %#v", cancelResult)
	}
	var res workerResult
	select {
	case res = <-done:
	case <-time.After(2 * time.Minute):
		t.Fatal("cancelled frame_range did not return")
	}
	if res.err != nil {
		t.Fatal(res.err)
	}
	if !res.env.OK {
		t.Fatalf("cancelled frame_range: %+v", res.env.Error)
	}
	assertResultConforms(t, "scene3d_review", res.env.Result)
	cancelled := reviewResultMap(t, res.env)
	if cancelled["status"] != "cancelled" || cancelled["cancelled"] != true || cancelled["output_preserved"] != true {
		t.Fatalf("in-flight cancelled result = %#v", cancelled)
	}
	chunksAny, _ := cancelled["completed_chunks"].([]any)
	if len(chunksAny) < 1 || len(chunksAny) >= 24 {
		t.Fatalf("in-flight cancel completed_chunks = %v, want a partial job", cancelled["completed_chunks"])
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != lastGood {
		t.Fatalf("in-flight cancel changed last good output: %q, %v", b, err)
	}
	if loaded, err := cache.LoadJob(jobID); err != nil || loaded.Status != "cancelled" {
		t.Fatalf("persisted cancelled job = %+v, %v", loaded, err)
	}

	// Resume from the in-flight checkpoint, finish all chunks and publish a
	// valid 24-frame output over the old file.
	resumeEnv := runReviewRequest(t, map[string]any{
		"operation": "resume", "job_id": jobID, "cache_dir": cacheDir, "timeout_seconds": 180,
	}, 4*time.Minute)
	if !resumeEnv.OK {
		t.Fatalf("resume after in-flight cancel: %+v", resumeEnv.Error)
	}
	assertArtifacts(t, "scene3d_review", resumeEnv, 1)
	resumed := reviewResultMap(t, resumeEnv)
	if resumed["status"] != "completed" || resumed["resumed"] != true || resumed["chunk_count"].(float64) != 24 {
		t.Fatalf("resumed result = %#v", resumed)
	}
	if chunks, _ := resumed["completed_chunks"].([]any); len(chunks) != 24 {
		t.Fatalf("resumed completed_chunks = %v, want 24", resumed["completed_chunks"])
	}
	rt, err := requireReviewRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if frames := decodeReviewFrames(t, rt, target); len(frames) != 24 {
		t.Fatalf("resumed output frames = %d, want 24", len(frames))
	}
}

func TestPackSceneGLBValidatesEmbeddedBuffers(t *testing.T) {
	root := filepath.Join("..", "..")
	asset, err := os.ReadFile(filepath.Join(root, "fixtures", "human-motion", "hero.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	glb, err := packSceneGLB(asset, "run")
	if err != nil {
		t.Fatalf("pack hero.gltf: %v", err)
	}
	// Repacking an existing GLB must preserve it.
	if _, err := packSceneGLB(glb, "run"); err != nil {
		t.Fatalf("repack packed GLB: %v", err)
	}
	if _, err := packSceneGLB(glb, "missing-take"); err == nil {
		t.Fatal("unknown take was accepted")
	}
	var doc map[string]any
	if err := json.Unmarshal(asset, &doc); err != nil {
		t.Fatal(err)
	}
	// An external buffer URI is refused in both glTF and GLB form.
	doc["buffers"].([]any)[0].(map[string]any)["uri"] = "hero.bin"
	external, _ := json.Marshal(doc)
	if _, err := packSceneGLB(external, "run"); err == nil {
		t.Fatal("external glTF buffer was accepted")
	}
	// A truncated GLB header/chunk is refused.
	if _, err := packSceneGLB(glb[:len(glb)-1], "run"); err == nil {
		t.Fatal("truncated GLB was accepted")
	}
}
