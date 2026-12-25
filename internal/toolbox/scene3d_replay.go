package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kayiik/facet/internal/scene3d"
)

// scene3d_replay is the portable offline replay route for facet#130.
// It verifies a strict package manifest, the embedded scene3d record and
// every asset byte; replays deterministic poses, the declared contact
// timing and the static prop inspection; then, only after every check
// passes, may stage a copy of the installed native player recipe plus the
// verified asset bytes for canvas_compose renders. A corrupted or missing
// asset is refused with its named field path (assets[<i>].sha256)
// before any directory is staged or any renderer starts.
//
// Verified replay itself is read-only, but the route can stage files when
// stage_dir is given, so it is declared deterministic and external-write.

type scene3dReplayRequest struct {
	PackagePath string `json:"package_path"`
	ProjectDir  string `json:"project_dir,omitempty"`
	RecipeDir   string `json:"recipe_dir,omitempty"`
	StageDir    string `json:"stage_dir,omitempty"`
}

func doScene3DReplayContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r scene3dReplayRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.PackagePath) == "" {
		return nil, nil, failure("invalid_request", "package_path is required", nil)
	}
	if (strings.TrimSpace(r.StageDir) == "") != (strings.TrimSpace(r.RecipeDir) == "") {
		return nil, nil, failure("invalid_request", "stage_dir and recipe_dir must be given together", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{
			"read_package_manifest", "read_scene_record", "verify_asset_digests",
			"verify_attribution_receipts_references", "replay_poses", "measure_contact",
			"inspect_prop", "stage_native_recipe_after_verification",
		}), nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	replay, err := scene3d.ReplayPackage(r.PackagePath, r.ProjectDir)
	if err != nil {
		var named *scene3d.Error
		if errors.As(err, &named) {
			return nil, nil, failure("invalid_request", err.Error(), map[string]any{"field": named.Field})
		}
		return nil, nil, failure("invalid_request", err.Error(), nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	staged := false
	stageDir := ""
	if strings.TrimSpace(r.StageDir) != "" {
		stagedDir, err := stagePortablePackage(replay, r.RecipeDir, r.StageDir)
		if err != nil {
			return nil, nil, err
		}
		staged = true
		stageDir = stagedDir
	}
	return scene3dReplayResult(replay, staged, stageDir), nil, nil
}

// stagePortablePackage copies the installed native player recipe and the
// already-verified asset bytes into a fresh directory. Verification has
// completed before this function is called; a failure here removes the
// staging directory so no half-staged recipe is left for a renderer.
func stagePortablePackage(replay *scene3d.PackageReplay, recipeDir, stageDir string) (string, error) {
	recipeAbs, err := filepath.Abs(recipeDir)
	if err != nil {
		return "", failure("invalid_request", "recipe_dir cannot be resolved", map[string]any{"path": recipeDir})
	}
	recipeInfo, err := os.Stat(recipeAbs)
	if err != nil || !recipeInfo.IsDir() {
		return "", failure("invalid_request", "recipe_dir is not an installed recipe directory", map[string]any{"path": recipeDir})
	}
	recipeRoot, err := os.OpenRoot(recipeAbs)
	if err != nil {
		return "", failure("invalid_request", "recipe_dir cannot be opened: "+bounded(err.Error()), map[string]any{"path": recipeDir})
	}
	defer recipeRoot.Close()
	var recipeManifest struct {
		ID       string `json:"id"`
		Version  string `json:"version"`
		Contract string `json:"contract"`
		Entry    string `json:"entry"`
	}
	manifestBytes, err := recipeRoot.ReadFile("recipe.json")
	if err != nil {
		if rootPathEscapesToolbox(err) {
			return "", failure("invalid_request", "recipe_dir recipe.json escapes recipe_dir", map[string]any{"path": recipeDir})
		}
		return "", failure("invalid_request", "recipe_dir has no readable recipe.json", map[string]any{"path": recipeDir})
	}
	if err := json.Unmarshal(manifestBytes, &recipeManifest); err != nil {
		return "", failure("invalid_request", "recipe_dir recipe.json is invalid: "+err.Error(), map[string]any{"path": recipeDir})
	}
	var player *scene3d.PackageReference
	for i := range replay.Package.References {
		if replay.Package.References[i].Kind == "player" {
			player = &replay.Package.References[i]
			break
		}
	}
	if player == nil {
		return "", failure("invalid_request", "package has no player reference", nil)
	}
	if recipeManifest.ID != player.Ref {
		return "", failure("invalid_request",
			fmt.Sprintf("recipe_dir manifest id %q does not match player reference %q", recipeManifest.ID, player.Ref),
			map[string]any{"field": "references.player.ref"})
	}
	if recipeManifest.Version != player.Version {
		return "", failure("invalid_request",
			fmt.Sprintf("recipe_dir manifest version %q does not match player reference version %q", recipeManifest.Version, player.Version),
			map[string]any{"field": "references.player.version"})
	}
	if recipeManifest.Contract != "canvas-frame" {
		return "", failure("invalid_request",
			fmt.Sprintf("recipe_dir manifest contract %q is not canvas-frame", recipeManifest.Contract),
			map[string]any{"field": "references.player.ref"})
	}
	if recipeManifest.Entry == "" {
		return "", failure("invalid_request", "recipe_dir manifest declares no entry", map[string]any{"field": "references.player.ref"})
	}
	if !fs.ValidPath(recipeManifest.Entry) {
		return "", failure("invalid_request",
			fmt.Sprintf("recipe_dir entry %q is not a clean recipe-relative path", recipeManifest.Entry),
			map[string]any{"field": "references.player.ref"})
	}
	if info, err := recipeRoot.Stat(filepath.FromSlash(recipeManifest.Entry)); err != nil || !info.Mode().IsRegular() {
		if rootPathEscapesToolbox(err) {
			return "", failure("invalid_request",
				fmt.Sprintf("recipe_dir entry %q escapes recipe_dir", recipeManifest.Entry),
				map[string]any{"field": "references.player.ref"})
		}
		return "", failure("invalid_request",
			fmt.Sprintf("recipe_dir entry %q is missing", recipeManifest.Entry),
			map[string]any{"field": "references.player.ref"})
	}
	if player.SHA256 != "" {
		// An installed pack carries Facet's receipt beside the recipe
		// directory. The package pins the archive digest, so an
		// installed player without a matching receipt is not the
		// pinned player and is refused rather than staged.
		parent := filepath.Dir(recipeAbs)
		parentRoot, err := os.OpenRoot(parent)
		if err != nil {
			return "", failure("invalid_request",
				"recipe_dir parent cannot be opened to read its installed pack receipt (.facet-recipe.json)",
				map[string]any{"field": "references.player.sha256"})
		}
		data, err := parentRoot.ReadFile(".facet-recipe.json")
		closeErr := parentRoot.Close()
		if err != nil {
			if rootPathEscapesToolbox(err) {
				return "", failure("invalid_request",
					"installed pack receipt (.facet-recipe.json) escapes the pack directory",
					map[string]any{"field": "references.player.sha256"})
			}
			return "", failure("invalid_request",
				"recipe_dir has no installed pack receipt (.facet-recipe.json) beside it; pass the recipe directory inside an installed pack",
				map[string]any{"field": "references.player.sha256"})
		}
		if closeErr != nil {
			return "", failure("invalid_request",
				"installed pack receipt could not be closed",
				map[string]any{"field": "references.player.sha256"})
		}
		var receipt struct {
			Pack    string   `json:"pack"`
			Version string   `json:"version"`
			SHA256  string   `json:"sha256"`
			Recipes []string `json:"recipes"`
		}
		if err := json.Unmarshal(data, &receipt); err != nil || receipt.Pack == "" {
			return "", failure("invalid_request", "installed pack receipt is unreadable",
				map[string]any{"field": "references.player.sha256"})
		}
		if receipt.Pack != player.Ref || receipt.Version != player.Version || receipt.SHA256 != player.SHA256 {
			return "", failure("invalid_request",
				fmt.Sprintf("installed pack receipt (%s %s %s) does not match player reference (%s %s %s)",
					receipt.Pack, receipt.Version, receipt.SHA256, player.Ref, player.Version, player.SHA256),
				map[string]any{"field": "references.player.sha256"})
		}
		listed := false
		for _, r := range receipt.Recipes {
			if r == recipeManifest.ID {
				listed = true
				break
			}
		}
		if !listed {
			return "", failure("invalid_request",
				fmt.Sprintf("installed pack receipt does not list recipe %q", recipeManifest.ID),
				map[string]any{"field": "references.player.ref"})
		}
	}

	stageAbs, err := filepath.Abs(stageDir)
	if err != nil {
		return "", failure("invalid_request", "stage_dir cannot be resolved", map[string]any{"path": stageDir})
	}
	if _, err := os.Stat(stageAbs); err == nil {
		return "", failure("invalid_request", "stage_dir already exists; refusing to overwrite it", map[string]any{"field": "stage_dir"})
	} else if !os.IsNotExist(err) {
		return "", failure("invalid_request", "stage_dir cannot be checked: "+err.Error(), map[string]any{"field": "stage_dir"})
	}
	parent := filepath.Dir(stageAbs)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", failure("command_failed", "stage_dir parent could not be created: "+bounded(err.Error()), nil)
	}
	temp, err := os.MkdirTemp(parent, "."+filepath.Base(stageAbs)+".staging-*")
	if err != nil {
		return "", failure("command_failed", "stage_dir could not be created: "+bounded(err.Error()), nil)
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(temp)
		}
	}()
	if err := copyRecipeTree(recipeRoot, temp); err != nil {
		return "", failure("command_failed", "recipe could not be staged: "+bounded(err.Error()), nil)
	}
	for _, asset := range replay.Package.Assets {
		body, ok := replay.AssetBytes[asset.ID]
		if !ok {
			return "", failure("invalid_request", "verified asset bytes missing for "+asset.ID, map[string]any{"field": "assets"})
		}
		dst := filepath.Join(temp, filepath.FromSlash(asset.Path))
		if rel, err := filepath.Rel(temp, dst); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", failure("invalid_request", "asset path escapes stage_dir: "+asset.Path, map[string]any{"field": "assets"})
		}
		if _, err := os.Stat(dst); err == nil {
			return "", failure("invalid_request", "asset path collides with a staged recipe file: "+asset.Path, map[string]any{"field": "assets"})
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", failure("command_failed", "asset directory could not be staged: "+bounded(err.Error()), nil)
		}
		if err := os.WriteFile(dst, body, 0o644); err != nil {
			return "", failure("command_failed", "asset could not be staged: "+bounded(err.Error()), nil)
		}
	}
	if err := os.Rename(temp, stageAbs); err != nil {
		return "", failure("command_failed", "stage_dir could not be published: "+bounded(err.Error()), nil)
	}
	keep = true
	return stageAbs, nil
}

func rootPathEscapesToolbox(err error) bool {
	return err != nil && strings.Contains(err.Error(), "path escapes from parent")
}

// copyRecipeTree copies an installed recipe through an os.Root opened on
// recipe_dir. Files are read from that confined root, so a symlink in
// the recipe tree cannot point at outside bytes that would be staged.
func copyRecipeTree(root *os.Root, dst string) error {
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.FromSlash(name)
		if d.IsDir() {
			if name != "." && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() && d.Type()&fs.ModeSymlink == 0 {
			return fmt.Errorf("recipe entry %q is not a regular file", name)
		}
		local := filepath.FromSlash(name)
		info, err := root.Stat(local)
		if err != nil {
			if rootPathEscapesToolbox(err) {
				return fmt.Errorf("recipe path %q escapes recipe_dir", name)
			}
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("recipe entry %q is not a regular file", name)
		}
		data, err := root.ReadFile(local)
		if err != nil {
			if rootPathEscapesToolbox(err) {
				return fmt.Errorf("recipe path %q escapes recipe_dir", name)
			}
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

func scene3dReplayResult(replay *scene3d.PackageReplay, staged bool, stageDir string) map[string]any {
	pkg := replay.Package
	assets := make([]any, 0, len(pkg.Assets))
	for _, a := range pkg.Assets {
		assets = append(assets, map[string]any{
			"id": a.ID, "kind": a.Kind, "path": a.Path, "sha256": a.SHA256,
			"size_bytes": a.SizeBytes, "license": a.License, "attribution": a.Attribution,
		})
	}
	sources := make([]any, 0, len(pkg.Attribution.Sources))
	for _, s := range pkg.Attribution.Sources {
		sources = append(sources, map[string]any{
			"asset_id": s.AssetID, "work": s.Work, "origin": s.Origin, "license": s.License,
		})
	}
	receipts := make([]any, 0, len(pkg.ToolReceipts))
	for _, r := range pkg.ToolReceipts {
		fileList := func(items []scene3d.PackageFileDigest) []any {
			out := make([]any, 0, len(items))
			for _, item := range items {
				out = append(out, map[string]any{"path": item.Path, "sha256": item.SHA256})
			}
			return out
		}
		receipts = append(receipts, map[string]any{
			"tool": r.Tool, "version": r.Version, "operation": r.Operation,
			"inputs": fileList(r.Inputs), "outputs": fileList(r.Outputs),
		})
	}
	references := make([]any, 0, len(pkg.References))
	for _, ref := range pkg.References {
		references = append(references, map[string]any{
			"id": ref.ID, "kind": ref.Kind, "ref": ref.Ref,
			"version": ref.Version, "sha256": ref.SHA256,
		})
	}
	poses := make([]any, 0, len(replay.Poses))
	for _, p := range replay.Poses {
		poses = append(poses, map[string]any{
			"asset_id": p.AssetID, "take": p.Take, "fps": p.FPS, "frame": p.Frame,
			"joint": p.Joint, "position": []float64{p.Position[0], p.Position[1], p.Position[2]},
			"expected_position": []float64{p.Expected[0], p.Expected[1], p.Expected[2]},
			"error_m":           p.ErrorM, "deterministic": p.Deterministic,
		})
	}
	props := make([]any, 0, len(replay.Props))
	for _, p := range replay.Props {
		r := p.Report
		props = append(props, map[string]any{
			"asset_id": p.AssetID, "deterministic": p.Deterministic,
			"name": r.Name, "skinned": r.Skinned, "deforming": r.Deforming,
			"vertices": r.Vertices, "topology_vertices": r.TopologyVertices,
			"render_vertices": r.RenderVertices, "corners": r.Corners,
			"triangles": r.Triangles, "boundary_edges": r.BoundaryEdges,
			"seam_corners": r.SeamCorners, "volume": r.Volume,
		})
	}

	assetByID := map[string]scene3d.PackageAsset{}
	for _, a := range pkg.Assets {
		assetByID[a.ID] = a
	}
	clipByID := map[string]scene3d.ClipReport{}
	for _, c := range replay.Scene.Clips {
		clipByID[c.ID] = c
	}
	fps := replay.Scene.Delivery.FPS
	width := replay.Scene.Delivery.Width
	height := replay.Scene.Delivery.Height
	renders := make([]any, 0)
	for _, ref := range pkg.References {
		switch ref.Kind {
		case "clip":
			clip, ok := clipByID[ref.Ref]
			if !ok {
				continue
			}
			asset, ok := assetByID[clip.AssetID]
			if !ok {
				continue
			}
			duration := clip.MotionDurationSeconds
			if duration <= 0 && fps > 0 {
				duration = float64(clip.EndFrame-clip.StartFrame) / fps
			}
			renders = append(renders, map[string]any{
				"reference_id": ref.ID, "kind": "clip", "asset_id": asset.ID, "model": asset.Path,
				"props": map[string]any{
					"model": asset.Path, "clip": clip.Take, "scale": "preserve", "look": "cyan-grid",
				},
				"width": width, "height": height, "fps": fps, "duration": duration,
			})
		case "prop":
			asset, ok := assetByID[ref.Ref]
			if !ok {
				continue
			}
			renders = append(renders, map[string]any{
				"reference_id": ref.ID, "kind": "prop", "asset_id": asset.ID, "model": asset.Path,
				"props": map[string]any{
					"model": asset.Path, "scale": "preserve", "look": "neutral",
				},
				"width": width, "height": height, "fps": fps, "duration": 1.0,
			})
		}
	}

	clips := make([]any, 0, len(replay.Scene.Clips))
	for _, c := range replay.Scene.Clips {
		motionClips := c.MotionClips
		if motionClips == nil {
			motionClips = []string{}
		}
		motionJoints := c.MotionJoints
		if motionJoints == nil {
			motionJoints = []string{}
		}
		clips = append(clips, map[string]any{
			"id": c.ID, "actor_id": c.ActorID, "asset_id": c.AssetID, "take": c.Take,
			"start_frame": c.StartFrame, "end_frame": c.EndFrame,
			"motion_clips": motionClips, "motion_joints": motionJoints,
			"motion_duration_seconds": c.MotionDurationSeconds, "playback_ready": c.PlaybackReady,
		})
	}

	result := map[string]any{
		"package_id": pkg.ID, "version": pkg.Version,
		"manifest_path": replay.ManifestPath, "scene_path": replay.ScenePath,
		"scene_sha256": pkg.SceneSHA256,
		"scene_id":     replay.Scene.SceneID, "scene_version": replay.Scene.Version,
		"scene_units": replay.Scene.Units, "scene_axes": replay.Scene.Axes,
		"verified": true, "playback_ready": replay.Scene.PlaybackReady,
		"replay_deterministic": true,
		"assets":               assets, "attribution": map[string]any{
			"license": pkg.Attribution.License, "creator": pkg.Attribution.Creator, "sources": sources,
		},
		"tool_receipts": receipts, "references": references,
		"clips": clips,
		"delivery": map[string]any{
			"fps": replay.Scene.Delivery.FPS, "width": replay.Scene.Delivery.Width, "height": replay.Scene.Delivery.Height,
			"start_frame": replay.Scene.Delivery.StartFrame, "end_frame": replay.Scene.Delivery.EndFrame,
		},
		"poses": poses, "props": props,
		"staged": staged, "stage_dir": stageDir, "recipe_dir": stageDir, "renders": renders,
	}
	if replay.Contact != nil {
		c := replay.Contact.Report
		problems := c.Problems
		if problems == nil {
			problems = []string{}
		}
		result["contact"] = map[string]any{
			"asset_id": replay.Contact.AssetID, "deterministic": replay.Contact.Deterministic,
			"take": c.Take, "fps": c.FPS,
			"support_joint": c.SupportJoint, "support_start_frame": c.SupportStartFrame,
			"support_end_frame": c.SupportEndFrame, "support_samples": c.SupportSamples,
			"support_max_drift_m": c.SupportMaxDrift,
			"foot_joint":          c.FootJoint, "ball_joint": c.BallJoint,
			"foot_radius_m": c.FootRadius, "ball_radius_m": c.BallRadius,
			"impact_frame": c.ImpactFrame, "centre_distance_m": c.CentreDistance,
			"surface_gap_m": c.SurfaceGap, "tolerance_m": c.Tolerance,
			"clean": c.Clean(), "problems": problems,
		}
	}
	return result
}
