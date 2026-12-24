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
// assets[<i>].sha256, before any encoding. Byte verification
// (verified) is reported separately from playback readiness
// (playback_ready): a clip whose asset has no animations, whose
// explicitly selected take is missing, or whose source interval
// overruns that take is refused here, before any rendering.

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
	return scene3dReportResult(report), nil, nil
}
