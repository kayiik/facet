package toolbox

import (
	"context"
	"os"

	"github.com/kayiik/facet/internal/scene3d"
)

// scene3d_contact is the installed route for the #127 contact
// measurement (internal/scene3d.MeasureContact, authored with
// provenance as the tracked measurement for prepared shots): the CLI
// (`facet tools run scene3d_contact`) and the stdio MCP tool share
// this executor. It reads one self-contained motion bake (GLB or text
// glTF with an embedded buffer), samples the declared support frames
// and the impact frame at exactly frame/FPS, and reports the signed
// surface gap with the declared radii restated — a measurement that
// runs but misses its tolerance returns its problems in the result,
// while a query that cannot be measured at all is a refusal.
// Read-only, deterministic, local, no charge.

type scene3dContactRequest struct {
	InputPath         string  `json:"input_path"`
	Take              string  `json:"take"`
	FPS               float64 `json:"fps"`
	SupportJoint      string  `json:"support_joint"`
	SupportStartFrame int     `json:"support_start_frame"`
	SupportEndFrame   int     `json:"support_end_frame"`
	FootJoint         string  `json:"foot_joint"`
	BallJoint         string  `json:"ball_joint"`
	FootRadius        float64 `json:"foot_radius"`
	BallRadius        float64 `json:"ball_radius"`
	ImpactFrame       int     `json:"impact_frame"`
	Tolerance         float64 `json:"tolerance"`
}

func doScene3DContactContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r scene3dContactRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if r.InputPath == "" || r.Take == "" || r.SupportJoint == "" || r.FootJoint == "" || r.BallJoint == "" {
		return nil, nil, failure("invalid_request", "input_path, take, support_joint, foot_joint and ball_joint are required", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"read_motion_bake", "sample_support_frames", "sample_impact_frame", "measure_contact"}), nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	body, err := os.ReadFile(r.InputPath)
	if err != nil {
		return nil, nil, failure("input_not_found", "input_path cannot be read: "+bounded(err.Error()), nil)
	}
	if err := scene3d.CheckRigidBake(body); err != nil {
		return nil, nil, failure("invalid_request", err.Error(), nil)
	}
	motion, err := scene3d.ParseMotion(body)
	if err != nil {
		return nil, nil, failure("invalid_request", "input is not a parseable motion bake: "+err.Error(), nil)
	}
	report, err := scene3d.MeasureContact(motion, scene3d.ContactQuery{
		Take: r.Take, FPS: r.FPS,
		SupportJoint: r.SupportJoint, SupportStartFrame: r.SupportStartFrame, SupportEndFrame: r.SupportEndFrame,
		FootJoint: r.FootJoint, BallJoint: r.BallJoint,
		FootRadius: r.FootRadius, BallRadius: r.BallRadius,
		ImpactFrame: r.ImpactFrame, Tolerance: r.Tolerance,
	})
	if err != nil {
		return nil, nil, failure("invalid_request", err.Error(), nil)
	}
	problems := report.Problems
	if problems == nil {
		problems = []string{}
	}
	return map[string]any{
		"take": report.Take, "fps": report.FPS,
		"support_joint": report.SupportJoint, "support_start_frame": report.SupportStartFrame,
		"support_end_frame": report.SupportEndFrame, "support_samples": report.SupportSamples,
		"support_max_drift_m": report.SupportMaxDrift,
		"foot_joint":          report.FootJoint, "ball_joint": report.BallJoint,
		"foot_radius_m": report.FootRadius, "ball_radius_m": report.BallRadius,
		"impact_frame": report.ImpactFrame, "centre_distance_m": report.CentreDistance,
		"surface_gap_m": report.SurfaceGap, "tolerance_m": report.Tolerance,
		"clean": report.Clean(), "problems": problems,
	}, nil, nil
}
