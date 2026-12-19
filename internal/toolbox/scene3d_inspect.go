package toolbox

import (
	"context"

	"github.com/kayiik/facet/internal/scene3d"
)

// scene3d_inspect is the installed inspection route for the versioned
// 3D scene record (facet#127). It carries the byte-aware check through
// both installed surfaces (CLI `facet tools run scene3d_inspect` and
// the MCP tool of the same name, which share this executor): the scene
// record is validated against the actual project asset bytes keyed by
// asset ID, and each clip's asset is parsed with ParseMotion. A
// correctly formatted but wrong digest — which scene3d.Parse accepts,
// because it validates with no bytes — is refused here at
// assets[<i>].sha256, before any encoding.

type scene3dInspectRequest struct {
	ScenePath  string `json:"scene_path"`
	ProjectDir string `json:"project_dir,omitempty"`
}

func doScene3DInspectContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r scene3dInspectRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if r.ScenePath == "" {
		return nil, nil, failure("invalid_request", "scene_path is required", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"read_scene_record", "read_asset_bytes", "validate_digests", "parse_motion_clips"}), nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	report, err := scene3d.InspectProject(r.ScenePath, r.ProjectDir)
	if err != nil {
		return nil, nil, failure("invalid_request", err.Error(), nil)
	}
	assets := make([]any, 0, len(report.Assets))
	for _, a := range report.Assets {
		assets = append(assets, map[string]any{
			"id": a.ID, "kind": a.Kind, "path": a.Path, "sha256": a.SHA256,
			"size_bytes": a.SizeBytes, "verified": a.Verified,
		})
	}
	clips := make([]any, 0, len(report.Clips))
	for _, c := range report.Clips {
		if c.MotionClips == nil {
			c.MotionClips = []string{}
		}
		if c.MotionJoints == nil {
			c.MotionJoints = []string{}
		}
		clips = append(clips, map[string]any{
			"id": c.ID, "actor_id": c.ActorID, "asset_id": c.AssetID,
			"start_frame": c.StartFrame, "end_frame": c.EndFrame,
			"motion_clips": c.MotionClips, "motion_joints": c.MotionJoints,
			"motion_duration_seconds": c.MotionDurationSeconds,
		})
	}
	return map[string]any{
		"scene_id": report.SceneID, "version": report.Version,
		"units": report.Units, "axes": report.Axes,
		"assets": assets, "clips": clips,
		"delivery": map[string]any{
			"fps": report.Delivery.FPS, "width": report.Delivery.Width, "height": report.Delivery.Height,
			"start_frame": report.Delivery.StartFrame, "end_frame": report.Delivery.EndFrame,
		},
		"verified": report.Verified,
	}, nil, nil
}
