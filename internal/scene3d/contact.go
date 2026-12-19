package scene3d

import (
	"fmt"
	"math"
)

// Contact measurement for a prepared shot (facet #127), authored as
// the tracked replacement for a measurement whose provenance could
// not be established; nothing here is imported from that work.
//
// A shot declares, in its own terms: a support joint that stays
// planted over a frame range, and a foot joint that meets a ball
// joint at an impact frame. MeasureContact samples the take at
// exactly frame/FPS for every declared frame — no sampling window,
// no skipped frames — and reports two signed quantities:
//
//   - the support joint's largest horizontal drift from its position
//     at the first support frame, and
//   - the surface gap at impact: the centre distance between the
//     foot and ball joints, minus the declared foot radius, minus
//     the declared ball radius. Positive is a miss, negative is
//     penetration, and both directions are checked against the
//     tolerance; the sign is never clamped away.
//
// Radii are declarations, not guesses: a joint that sits ON the
// surface it represents (a toe-tip joint, for example) declares
// radius 0, while a joint at a sphere's centre declares the sphere
// radius. The report restates the declared radii so a measurement
// can be re-graded under a different declaration without re-sampling.

// ContactQuery is one declared contact measurement.
type ContactQuery struct {
	Take              string
	FPS               float64
	SupportJoint      string
	SupportStartFrame int
	SupportEndFrame   int
	FootJoint         string
	BallJoint         string
	FootRadius        float64
	BallRadius        float64
	ImpactFrame       int
	Tolerance         float64
}

// ContactReport is the measured result of a ContactQuery.
type ContactReport struct {
	Take              string   `json:"take"`
	FPS               float64  `json:"fps"`
	SupportJoint      string   `json:"support_joint"`
	SupportStartFrame int      `json:"support_start_frame"`
	SupportEndFrame   int      `json:"support_end_frame"`
	SupportSamples    int      `json:"support_samples"`
	SupportMaxDrift   float64  `json:"support_max_drift_m"`
	FootJoint         string   `json:"foot_joint"`
	BallJoint         string   `json:"ball_joint"`
	FootRadius        float64  `json:"foot_radius_m"`
	BallRadius        float64  `json:"ball_radius_m"`
	ImpactFrame       int      `json:"impact_frame"`
	CentreDistance    float64  `json:"centre_distance_m"`
	SurfaceGap        float64  `json:"surface_gap_m"`
	Tolerance         float64  `json:"tolerance_m"`
	Problems          []string `json:"problems,omitempty"`
}

// Clean reports whether every declared check held within tolerance.
func (r *ContactReport) Clean() bool { return len(r.Problems) == 0 }

// MeasureContact runs one declared measurement against a parsed
// motion bake. A query that cannot be measured at all — unknown
// take or joint, a declared frame outside the take, invalid
// parameters — returns an error and no report; a measurement that
// runs but misses its tolerance returns a report whose Problems say
// so, with the signed quantities preserved.
func MeasureContact(m *Motion, q ContactQuery) (*ContactReport, error) {
	if q.FPS <= 0 {
		return nil, fmt.Errorf("contact: fps must be positive, got %v", q.FPS)
	}
	if q.Tolerance <= 0 {
		return nil, fmt.Errorf("contact: tolerance must be positive, got %v", q.Tolerance)
	}
	if q.FootRadius < 0 || q.BallRadius < 0 {
		return nil, fmt.Errorf("contact: radii must be non-negative, got foot %v ball %v", q.FootRadius, q.BallRadius)
	}
	if q.SupportStartFrame < 0 || q.SupportEndFrame < q.SupportStartFrame {
		return nil, fmt.Errorf("contact: invalid support frames %d..%d", q.SupportStartFrame, q.SupportEndFrame)
	}
	if q.ImpactFrame < 0 {
		return nil, fmt.Errorf("contact: invalid impact frame %d", q.ImpactFrame)
	}
	duration, err := m.Duration(q.Take)
	if err != nil {
		return nil, err
	}
	at := func(frame int) (map[string]Pose, error) {
		t := float64(frame) / q.FPS
		if t > duration+1e-9 {
			return nil, fmt.Errorf("contact: frame %d at %.4fs is outside take %q (duration %.4fs)", frame, t, q.Take, duration)
		}
		return m.Sample(q.Take, t)
	}
	for _, joint := range []string{q.SupportJoint, q.FootJoint, q.BallJoint} {
		if _, ok := m.byName[joint]; !ok {
			return nil, fmt.Errorf("contact: joint %q not present in motion", joint)
		}
	}

	report := &ContactReport{
		Take: q.Take, FPS: q.FPS,
		SupportJoint: q.SupportJoint, SupportStartFrame: q.SupportStartFrame, SupportEndFrame: q.SupportEndFrame,
		FootJoint: q.FootJoint, BallJoint: q.BallJoint,
		FootRadius: q.FootRadius, BallRadius: q.BallRadius,
		ImpactFrame: q.ImpactFrame, Tolerance: q.Tolerance,
	}

	var anchor Vec3
	for f := q.SupportStartFrame; f <= q.SupportEndFrame; f++ {
		poses, err := at(f)
		if err != nil {
			return nil, err
		}
		p, ok := poses[q.SupportJoint]
		if !ok {
			return nil, fmt.Errorf("contact: joint %q has no pose at frame %d", q.SupportJoint, f)
		}
		report.SupportSamples++
		if f == q.SupportStartFrame {
			anchor = p.Position
			continue
		}
		if d := math.Hypot(p.Position[0]-anchor[0], p.Position[2]-anchor[2]); d > report.SupportMaxDrift {
			report.SupportMaxDrift = d
		}
	}
	if report.SupportMaxDrift > q.Tolerance {
		report.Problems = append(report.Problems, fmt.Sprintf(
			"support joint %q drifted %.4f m horizontally over frames %d..%d, tolerance %.4f m",
			q.SupportJoint, report.SupportMaxDrift, q.SupportStartFrame, q.SupportEndFrame, q.Tolerance))
	}

	poses, err := at(q.ImpactFrame)
	if err != nil {
		return nil, err
	}
	foot, ok := poses[q.FootJoint]
	if !ok {
		return nil, fmt.Errorf("contact: joint %q has no pose at frame %d", q.FootJoint, q.ImpactFrame)
	}
	ball, ok := poses[q.BallJoint]
	if !ok {
		return nil, fmt.Errorf("contact: joint %q has no pose at frame %d", q.BallJoint, q.ImpactFrame)
	}
	dx := foot.Position[0] - ball.Position[0]
	dy := foot.Position[1] - ball.Position[1]
	dz := foot.Position[2] - ball.Position[2]
	report.CentreDistance = math.Sqrt(dx*dx + dy*dy + dz*dz)
	report.SurfaceGap = report.CentreDistance - q.FootRadius - q.BallRadius
	switch {
	case report.SurfaceGap > q.Tolerance:
		report.Problems = append(report.Problems, fmt.Sprintf(
			"foot joint %q misses ball joint %q at frame %d: signed surface gap %+.4f m, tolerance %.4f m",
			q.FootJoint, q.BallJoint, q.ImpactFrame, report.SurfaceGap, q.Tolerance))
	case report.SurfaceGap < -q.Tolerance:
		report.Problems = append(report.Problems, fmt.Sprintf(
			"foot joint %q penetrates ball joint %q at frame %d: signed surface gap %+.4f m, tolerance %.4f m",
			q.FootJoint, q.BallJoint, q.ImpactFrame, report.SurfaceGap, q.Tolerance))
	}
	return report, nil
}
