package toolbox

import (
	"context"

	"github.com/kayiik/facet/internal/scene3d"
)

// scene3d_prepare is the installed scene-preparation route for the
// versioned 3D scene record (facet#127): it closes the preparation
// gap the issue kept visible — until now a valid record could only be
// hand-written (with every asset SHA-256 computed by hand) or produced
// by a fixture-specific generator. Both installed surfaces (CLI
// `facet tools run scene3d_prepare` and the MCP tool of the same name)
// share this executor.
//
// The draft is a scene record whose asset digests may be empty or
// stale; preparation derives every digest from the actual project
// bytes (a declared digest is never trusted), runs the full byte-aware
// validation, and proves the written record through the same
// inspection scene3d_inspect performs — a clip whose selected take is
// missing, whose asset has no animations, or whose source interval
// overruns the take refuses preparation and leaves no output behind.
// Takes are never guessed, and no choreography is authored: the
// draft's declarations are the author's, preparation completes and
// proves them. The result is the inspection report on the written
// record, plus scene_path (where it was written) and prepared.

type scene3dPrepareRequest struct {
	DraftPath  string `json:"draft_path"`
	ProjectDir string `json:"project_dir,omitempty"`
	OutPath    string `json:"out_path,omitempty"`
}

func doScene3DPrepareContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r scene3dPrepareRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if r.DraftPath == "" {
		return nil, nil, failure("invalid_request", "draft_path is required", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"read_scene_draft", "read_asset_bytes", "derive_digests", "validate_scene", "inspect_prepared_scene", "write_prepared_scene"}), nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	report, written, err := scene3d.PrepareProject(r.DraftPath, r.ProjectDir, r.OutPath)
	if err != nil {
		return nil, nil, failure("invalid_request", err.Error(), nil)
	}
	result := scene3dReportResult(report)
	result["scene_path"] = written
	result["prepared"] = true
	return result, nil, nil
}

// scene3dReportResult renders an inspection Report as the shared
// result shape of scene3d_inspect and scene3d_prepare.
func scene3dReportResult(report *scene3d.Report) map[string]any {
	assets := make([]any, 0, len(report.Assets))
	for _, a := range report.Assets {
		assets = append(assets, map[string]any{
			"id": a.ID, "kind": a.Kind, "path": a.Path, "sha256": a.SHA256,
			"size_bytes": a.SizeBytes, "verified": a.Verified,
		})
	}
	clips := make([]any, 0, len(report.Clips))
	for _, c := range report.Clips {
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
			"motion_duration_seconds": c.MotionDurationSeconds,
			"playback_ready":          c.PlaybackReady,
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
		// verified is byte verification only; playback_ready is the
		// separate playback claim (selected takes exist and fit).
		"verified": report.Verified, "playback_ready": report.PlaybackReady,
	}
}
