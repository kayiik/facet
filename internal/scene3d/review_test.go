package scene3d

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewFixtureRoot() string {
	return filepath.Join("..", "..")
}

func reviewFixtureScene() string {
	return filepath.Join(reviewFixtureRoot(), "fixtures", "human-motion", "scene3d.json")
}

func reviewPlan(t *testing.T, scenePath, projectDir string, opts ReviewOptions) *ReviewPlan {
	t.Helper()
	plan, err := BuildReviewPlan(scenePath, projectDir, opts)
	if err != nil {
		t.Fatalf("BuildReviewPlan: %v", err)
	}
	return plan
}

func componentsById(plan *ReviewPlan) map[string]ReviewComponent {
	out := map[string]ReviewComponent{}
	for _, c := range plan.Clips {
		out[c.Bake.ID] = c.Bake
	}
	for _, s := range plan.Shots {
		out[s.ShotFrames.ID] = s.ShotFrames
		out[s.Overlay.ID] = s.Overlay
	}
	out[plan.Sound.ID] = plan.Sound
	return out
}

func commitPlan(t *testing.T, cache *ReviewCache, plan *ReviewPlan) {
	t.Helper()
	tmp := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(tmp, []byte("artifact:"+plan.SceneID), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, comp := range componentsById(plan) {
		if _, err := cache.Commit(comp, tmp, "artifact.bin", nil); err != nil {
			t.Fatalf("commit %s: %v", comp.ID, err)
		}
	}
}

func TestReviewPlanSeparatesPictureSoundTeamColoursAndPoseHashes(t *testing.T) {
	root := reviewFixtureRoot()
	scenePath := reviewFixtureScene()
	baseOpts := ReviewOptions{
		EngineVersion: DefaultEngineVersion,
		Seed:          "seed-1",
		Settings:      map[string]any{"width": 320, "height": 180, "fps": 30},
		TeamColors:    map[string]string{"home": "#ff0000", "away": "#00ff00"},
		SoundSettings: map[string]any{"gain_db": 0},
	}
	base := reviewPlan(t, scenePath, root, baseOpts)
	if len(base.Shots) != 1 || len(base.Clips) != 4 {
		t.Fatalf("fixture plan = %d shots %d clips, want 1/4", len(base.Shots), len(base.Clips))
	}
	baseComps := componentsById(base)

	// Team colours change only the overlay key; pose hashes, bake, shot
	// frames and sound stay exactly as they were.
	colourOpts := baseOpts
	colourOpts.TeamColors = map[string]string{"home": "#0000ff", "away": "#00ff00"}
	coloured := reviewPlan(t, scenePath, root, colourOpts)
	for id, hash := range base.PoseHashes {
		if coloured.PoseHashes[id] != hash {
			t.Errorf("team colours changed pose hash for %s: %s -> %s", id, hash, coloured.PoseHashes[id])
		}
	}
	colourComps := componentsById(coloured)
	for id, before := range baseComps {
		after := colourComps[id]
		if strings.HasPrefix(id, "overlay:") {
			if after.Key == before.Key {
				t.Errorf("team colours did not invalidate %s", id)
			}
			continue
		}
		if after.Key != before.Key {
			t.Errorf("team colours changed unrelated component %s", id)
		}
	}

	// Sound-only changes invalidate sound and reuse every picture.
	soundOpts := baseOpts
	soundOpts.SoundSettings = map[string]any{"gain_db": -6}
	soundChanged := reviewPlan(t, scenePath, root, soundOpts)
	soundComps := componentsById(soundChanged)
	for id, before := range baseComps {
		after := soundComps[id]
		if id == "sound" {
			if after.Key == before.Key {
				t.Error("sound-only change did not invalidate sound")
			}
			continue
		}
		if after.Key != before.Key {
			t.Errorf("sound-only change invalidated picture component %s", id)
		}
	}
}

func TestReviewPlanCameraEditInvalidatesOnlyItsShot(t *testing.T) {
	root := reviewFixtureRoot()
	data, err := os.ReadFile(reviewFixtureScene())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	// Add a second camera on-thread and a second shot using it, while the
	// original shot keeps cam-a.
	raw["cameras"] = []any{
		map[string]any{"id": "cam-a", "focal_length_mm": 35, "look_at_actor_id": "hero"},
		map[string]any{"id": "cam-b", "focal_length_mm": 50, "look_at_actor_id": "hero"},
	}
	raw["shots"] = []any{
		map[string]any{"id": "shot-1", "camera_id": "cam-a", "clip_ids": []any{"run-clip", "plant-clip", "kick-clip"}, "start_frame": 0, "end_frame": 69},
		map[string]any{"id": "shot-2", "camera_id": "cam-b", "clip_ids": []any{"run-clip", "plant-clip", "kick-clip"}, "start_frame": 0, "end_frame": 69},
	}
	writeScene := func(t *testing.T, m map[string]any) string {
		t.Helper()
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "scene3d.json")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	opts := ReviewOptions{EngineVersion: DefaultEngineVersion, Seed: "seed-1", Settings: map[string]any{"width": 320, "height": 180}}
	beforePath := writeScene(t, raw)
	before := reviewPlan(t, beforePath, root, opts)
	beforeComps := componentsById(before)

	cams := raw["cameras"].([]any)
	cams[1].(map[string]any)["focal_length_mm"] = 85
	afterPath := writeScene(t, raw)
	after := reviewPlan(t, afterPath, root, opts)
	afterComps := componentsById(after)

	if afterComps["shot_frames:shot-2"].Key == beforeComps["shot_frames:shot-2"].Key {
		t.Fatal("camera edit did not invalidate its shot")
	}
	for id, old := range beforeComps {
		if id == "shot_frames:shot-2" {
			continue
		}
		if afterComps[id].Key != old.Key {
			t.Errorf("camera edit invalidated unrelated component %s", id)
		}
	}

	// The stale report names the camera as the reason for the changed shot.
	cache := NewReviewCache(filepath.Join(t.TempDir(), "cache"))
	commitPlan(t, cache, before)
	state := cache.Inspect(afterComps["shot_frames:shot-2"])
	if !state.Stale || !strings.Contains(strings.Join(state.InvalidatedBy, ","), "camera") {
		t.Fatalf("camera stale state = %+v, want stale invalidated_by camera", state)
	}
	if state.Hit {
		t.Fatal("changed camera reported a cache hit")
	}
}

func TestReviewCacheReasonsAndCorruption(t *testing.T) {
	root := reviewFixtureRoot()
	scenePath := reviewFixtureScene()
	opts := ReviewOptions{EngineVersion: DefaultEngineVersion, Seed: "seed-1", Settings: map[string]any{"width": 320, "height": 180}}
	old := reviewPlan(t, scenePath, root, opts)
	cache := NewReviewCache(filepath.Join(t.TempDir(), "cache"))
	commitPlan(t, cache, old)
	for _, comp := range componentsById(old) {
		if state := cache.Inspect(comp); !state.Hit || state.Stale {
			t.Fatalf("%s after commit = %+v, want clean hit", comp.ID, state)
		}
	}

	// Engine change invalidates every component and names engine_version.
	nextOpts := opts
	nextOpts.EngineVersion = "scene-player@0.3.0"
	next := reviewPlan(t, scenePath, root, nextOpts)
	for _, comp := range componentsById(next) {
		state := cache.Inspect(comp)
		if !state.Stale || !containsString(state.InvalidatedBy, "engine_version") {
			t.Errorf("%s after engine change = %+v, want stale engine_version", comp.ID, state)
		}
	}

	// Corrupt, missing and unreadable artifacts are stale with a reason.
	comp := old.Shots[0].ShotFrames
	entry, hit, _, err := cache.Lookup(comp)
	if err != nil || !hit || entry == nil {
		t.Fatalf("lookup committed shot frames: hit=%v err=%v", hit, err)
	}
	artifact := filepath.Join(cache.componentDir(comp.Kind, comp.Key), entry.Artifact)
	if err := os.WriteFile(artifact, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if state := cache.Inspect(comp); state.Hit || !state.Stale || !containsString(state.InvalidatedBy, "artifact_corrupt") {
		t.Fatalf("corrupt artifact state = %+v", state)
	}
	if err := os.Remove(artifact); err != nil {
		t.Fatal(err)
	}
	if state := cache.Inspect(comp); state.Hit || !state.Stale || !containsString(state.InvalidatedBy, "artifact_missing") {
		t.Fatalf("missing artifact state = %+v", state)
	}
	if err := os.WriteFile(cache.metaPath(comp.Kind, comp.Key), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if state := cache.Inspect(comp); state.Hit || !state.Stale || !containsString(state.InvalidatedBy, "meta_corrupt") {
		t.Fatalf("corrupt meta state = %+v", state)
	}
	if err := os.Remove(cache.metaPath(comp.Kind, comp.Key)); err != nil {
		t.Fatal(err)
	}
	if state := cache.Inspect(comp); state.Hit || !state.Stale || !containsString(state.InvalidatedBy, "component_missing") {
		t.Fatalf("missing component state = %+v", state)
	}

	// Invalid team colours and sound settings are refused by every plan.
	badColour := opts
	badColour.TeamColors = map[string]string{"home": "red"}
	if _, err := BuildReviewPlan(scenePath, root, badColour); err == nil {
		t.Fatal("invalid team colour was accepted")
	}
	badSound := opts
	badSound.SoundSettings = map[string]any{"gain_db": "loud"}
	if _, err := BuildReviewPlan(scenePath, root, badSound); err == nil {
		t.Fatal("invalid sound gain was accepted")
	}

	// A sound event must reference an audio asset.
	var soundScene map[string]any
	if err := json.Unmarshal(mustReadFile(t, reviewFixtureScene()), &soundScene); err != nil {
		t.Fatal(err)
	}
	soundScene["sound_events"] = []any{map[string]any{"id": "bad", "asset_id": "hero", "frame": 0}}
	badData, _ := json.Marshal(soundScene)
	badScene := filepath.Join(t.TempDir(), "scene3d.json")
	if err := os.WriteFile(badScene, badData, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildReviewPlan(badScene, root, opts); err == nil {
		t.Fatal("sound event referencing a non-audio asset was accepted")
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReviewPlanAssetTimeMapAndPathInputs(t *testing.T) {
	root := reviewFixtureRoot()
	data, err := os.ReadFile(reviewFixtureScene())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	writeScene := func(t *testing.T, m map[string]any) string {
		t.Helper()
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "scene3d.json")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	opts := ReviewOptions{EngineVersion: DefaultEngineVersion, Seed: "seed-1", Settings: map[string]any{"width": 320, "height": 180}}
	base := reviewPlan(t, writeScene(t, raw), root, opts)
	baseComps := componentsById(base)

	// A clip time map belongs to that clip's bake only.
	raw["time_maps"] = []any{
		map[string]any{"id": "retime", "clip_id": "run-clip", "source_start_frame": 0, "source_end_frame": 24, "target_start_frame": 0, "target_end_frame": 24},
	}
	timed := reviewPlan(t, writeScene(t, raw), root, opts)
	timedComps := componentsById(timed)
	if timedComps["bake:run-clip"].Key == baseComps["bake:run-clip"].Key {
		t.Error("clip time map did not invalidate its bake")
	}
	if timedComps["bake:plant-clip"].Key != baseComps["bake:plant-clip"].Key {
		t.Error("clip time map invalidated another clip's bake")
	}
	if timedComps["shot_frames:shot-1"].Key == baseComps["shot_frames:shot-1"].Key {
		t.Error("clip bake invalidation did not reach the shot's picture")
	}

	// A shot-relevant path belongs to the shot frames key, not sound or overlay.
	delete(raw, "time_maps")
	raw["paths"] = []any{
		map[string]any{"id": "hero-path", "actor_id": "hero", "points": []any{
			map[string]any{"frame": 0, "position": []any{0, 0, 0}},
		}},
	}
	withPath := reviewPlan(t, writeScene(t, raw), root, opts)
	withPathComps := componentsById(withPath)
	if withPathComps["shot_frames:shot-1"].Key == baseComps["shot_frames:shot-1"].Key {
		t.Error("shot path did not invalidate shot frames")
	}
	if withPathComps["sound"].Key != baseComps["sound"].Key || withPathComps["overlay:shot-1"].Key != baseComps["overlay:shot-1"].Key {
		t.Error("shot path invalidated sound or overlay")
	}

	// Changing an asset's bytes and declared digest invalidates its bake and
	// the shot picture, naming asset_sha256 / clip_assets, while sound stays.
	projectRoot := t.TempDir()
	dstFixtures := filepath.Join(projectRoot, "fixtures", "human-motion")
	if err := os.MkdirAll(dstFixtures, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hero.gltf", "partner.gltf", "ball.gltf", "scene3d.json"} {
		b, err := os.ReadFile(filepath.Join(root, "fixtures", "human-motion", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstFixtures, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assetScene := filepath.Join(dstFixtures, "scene3d.json")
	beforeAsset := reviewPlan(t, assetScene, projectRoot, opts)
	cache := NewReviewCache(filepath.Join(t.TempDir(), "cache"))
	commitPlan(t, cache, beforeAsset)

	// Append a harmless JSON space to hero.gltf and update its digest so the
	// record stays valid while the asset revision changes.
	heroPath := filepath.Join(dstFixtures, "hero.gltf")
	hero, err := os.ReadFile(heroPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := append(hero, ' ', '\n')
	if err := os.WriteFile(heroPath, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	var sceneRaw map[string]any
	if err := json.Unmarshal(data, &sceneRaw); err != nil {
		t.Fatal(err)
	}
	// Reuse prepare's digest derivation to keep the record valid.
	sceneRaw["assets"].([]any)[0].(map[string]any)["sha256"] = ""
	draftData, _ := json.Marshal(sceneRaw)
	if err := os.WriteFile(assetScene, draftData, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareProject(assetScene, projectRoot, assetScene); err != nil {
		t.Fatalf("re-prepare changed asset: %v", err)
	}
	afterAsset := reviewPlan(t, assetScene, projectRoot, opts)
	afterComps := componentsById(afterAsset)
	state := cache.Inspect(afterComps["bake:run-clip"])
	if !state.Stale || !containsString(state.InvalidatedBy, "asset_sha256") {
		t.Fatalf("asset change bake state = %+v", state)
	}
	shotState := cache.Inspect(afterComps["shot_frames:shot-1"])
	if !shotState.Stale || !containsString(shotState.InvalidatedBy, "clip_assets") {
		t.Fatalf("asset change shot state = %+v", shotState)
	}
	soundState := cache.Inspect(afterComps["sound"])
	if soundState.Stale || !soundState.Hit {
		t.Fatalf("unrelated asset change invalidated sound: %+v", soundState)
	}
}

func TestReviewJobStateAndCancelMarker(t *testing.T) {
	cache := NewReviewCache(filepath.Join(t.TempDir(), "cache"))
	if err := cache.RequestCancel("job-1"); err != nil {
		t.Fatal(err)
	}
	if !cache.CancelRequested("job-1") {
		t.Fatal("cancel marker not observed")
	}
	if err := cache.ClearCancel("job-1"); err != nil {
		t.Fatal(err)
	}
	if cache.CancelRequested("job-1") {
		t.Fatal("cleared cancel marker still observed")
	}
	if _, err := cache.LoadJob("job-1"); err == nil {
		t.Fatal("missing job loaded")
	}
	job := &ReviewJob{JobID: "job-1", ShotID: "shot-1", FromFrame: 0, ToFrame: 3, TotalFrames: 4, ChunkSize: 2, Status: "running"}
	if err := cache.SaveJob(job); err != nil {
		t.Fatal(err)
	}
	loaded, err := cache.LoadJob("job-1")
	if err != nil || loaded.Status != "running" {
		t.Fatalf("LoadJob = %+v, %v", loaded, err)
	}
	if cache.JobChunkPath("job-1", 3) != filepath.Join(cache.Dir, "jobs", "job-1", "chunk-000003.mp4") {
		t.Fatalf("chunk path = %s", cache.JobChunkPath("job-1", 3))
	}
	if ValidReviewJobID("../escape") || !ValidReviewJobID("job-1_ok") {
		t.Fatal("job id validation wrong")
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
