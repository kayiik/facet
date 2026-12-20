package toolbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestScene3DReviewRuntimeCacheReusePreviewDiffAndJobs(t *testing.T) {
	requireReviewRenderRuntime(t)
	scene, root := reviewTestScene(t)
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
