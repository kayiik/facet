package scene3d

import (
	"fmt"
	"math"
)

// ShotOptions declares what a prepared shot claims, in the shot's own
// terms (facet#127): a planted support marker that must not drift
// horizontally over the declared plant frames, and a foot marker that
// must meet the ball marker's surface at the declared impact frame.
// Radii are the declared surface radii of the foot and ball markers, in
// the asset's units (metres for the #127 fixture). Every declared frame
// is sampled exactly at frame/FPS — there is no sampling window that
// can skip a declared frame, and a marker missing at any sampled frame
// is an explicit failure, never a silent pass.
type ShotOptions struct {
	Clip            string
	FPS             float64
	PlantMarker     string
	PlantStartFrame int
	PlantEndFrame   int
	FootMarker      string
	BallMarker      string
	FootRadius      float64
	BallRadius      float64
	ImpactFrame     int
	Tolerance       float64
}

// PlantSample is the horizontal drift of the plant marker at one
// declared plant frame, measured against the first plant frame.
type PlantSample struct {
	Frame int     `json:"frame"`
	Drift float64 `json:"drift_m"`
}

// ShotReport is the measured result of a ShotCheck. ContactGap is
// signed: positive is a miss (surfaces apart), negative is penetration
// (surfaces overlapping). Both directions are checked against the
// tolerance; the sign is preserved in the report.
type ShotReport struct {
	Clip            string        `json:"clip"`
	PlantMarker     string        `json:"plant_marker"`
	FootMarker      string        `json:"foot_marker"`
	BallMarker      string        `json:"ball_marker"`
	FPS             float64       `json:"fps"`
	PlantStartFrame int           `json:"plant_start_frame"`
	PlantEndFrame   int           `json:"plant_end_frame"`
	PlantSamples    []PlantSample `json:"plant_samples"`
	MaxPlantDrift   float64       `json:"max_plant_drift_m"`
	ImpactFrame     int           `json:"impact_frame"`
	FootRadius      float64       `json:"foot_radius_m"`
	BallRadius      float64       `json:"ball_radius_m"`
	ContactGap      float64       `json:"contact_gap_m"`
	Samples         int           `json:"samples"`
	Tolerance       float64       `json:"tolerance_m"`
	Flags           []string      `json:"flags,omitempty"`
}

// OK reports whether every declared check held within tolerance.
func (r *ShotReport) OK() bool { return len(r.Flags) == 0 }

// ShotCheck measures a prepared shot against its declaration. It
// samples the plant marker at every declared plant frame (first frame
// included, as the reference) and the foot and ball markers at exactly
// the impact frame. It returns an error — no report — when the
// declaration itself cannot be measured: unknown clip or marker, a
// frame outside the clip, or invalid options.
func ShotCheck(m *Motion, opts ShotOptions) (*ShotReport, error) {
	if opts.FPS <= 0 {
		return nil, fmt.Errorf("shot: fps must be positive, got %v", opts.FPS)
	}
	if opts.Tolerance <= 0 {
		return nil, fmt.Errorf("shot: tolerance must be positive, got %v", opts.Tolerance)
	}
	if opts.FootRadius < 0 || opts.BallRadius < 0 {
		return nil, fmt.Errorf("shot: radii must be non-negative, got foot %v ball %v", opts.FootRadius, opts.BallRadius)
	}
	if opts.PlantStartFrame < 0 || opts.PlantEndFrame < opts.PlantStartFrame {
		return nil, fmt.Errorf("shot: invalid plant frames %d..%d", opts.PlantStartFrame, opts.PlantEndFrame)
	}
	if opts.ImpactFrame < 0 {
		return nil, fmt.Errorf("shot: invalid impact frame %d", opts.ImpactFrame)
	}
	duration, err := m.Duration(opts.Clip)
	if err != nil {
		return nil, err
	}
	for _, f := range []int{opts.PlantStartFrame, opts.PlantEndFrame, opts.ImpactFrame} {
		if t := float64(f) / opts.FPS; t > duration+1e-9 {
			return nil, fmt.Errorf("shot: frame %d at %.4fs is outside clip %q (duration %.4fs)", f, t, opts.Clip, duration)
		}
	}
	for _, name := range []string{opts.PlantMarker, opts.FootMarker, opts.BallMarker} {
		if _, ok := m.byName[name]; !ok {
			return nil, fmt.Errorf("shot: marker %q not present in motion", name)
		}
	}

	report := &ShotReport{
		Clip: opts.Clip, PlantMarker: opts.PlantMarker,
		FootMarker: opts.FootMarker, BallMarker: opts.BallMarker,
		FPS: opts.FPS, PlantStartFrame: opts.PlantStartFrame, PlantEndFrame: opts.PlantEndFrame,
		ImpactFrame: opts.ImpactFrame, FootRadius: opts.FootRadius, BallRadius: opts.BallRadius,
		Tolerance: opts.Tolerance,
	}
	sample := func(frame int) (map[string]Pose, error) {
		poses, err := m.Sample(opts.Clip, float64(frame)/opts.FPS)
		if err != nil {
			return nil, err
		}
		report.Samples++
		for _, name := range []string{opts.PlantMarker, opts.FootMarker, opts.BallMarker} {
			if _, ok := poses[name]; !ok {
				return nil, fmt.Errorf("shot: marker %q has no pose at frame %d", name, frame)
			}
		}
		return poses, nil
	}

	var reference Vec3
	for f := opts.PlantStartFrame; f <= opts.PlantEndFrame; f++ {
		poses, err := sample(f)
		if err != nil {
			return nil, err
		}
		p := poses[opts.PlantMarker].Position
		if f == opts.PlantStartFrame {
			reference = p
		}
		drift := math.Hypot(p[0]-reference[0], p[2]-reference[2])
		report.PlantSamples = append(report.PlantSamples, PlantSample{Frame: f, Drift: drift})
		if drift > report.MaxPlantDrift {
			report.MaxPlantDrift = drift
		}
	}
	if report.MaxPlantDrift > opts.Tolerance {
		report.Flags = append(report.Flags, fmt.Sprintf(
			"plant marker %q drifted %.4f m horizontally over frames %d..%d, tolerance %.4f m",
			opts.PlantMarker, report.MaxPlantDrift, opts.PlantStartFrame, opts.PlantEndFrame, opts.Tolerance))
	}

	poses, err := sample(opts.ImpactFrame)
	if err != nil {
		return nil, err
	}
	foot := poses[opts.FootMarker].Position
	ball := poses[opts.BallMarker].Position
	centre := math.Sqrt(
		(foot[0]-ball[0])*(foot[0]-ball[0]) +
			(foot[1]-ball[1])*(foot[1]-ball[1]) +
			(foot[2]-ball[2])*(foot[2]-ball[2]))
	report.ContactGap = centre - opts.FootRadius - opts.BallRadius
	if report.ContactGap > opts.Tolerance {
		report.Flags = append(report.Flags, fmt.Sprintf(
			"foot marker %q misses ball marker %q at frame %d: signed surface gap %+.4f m, tolerance %.4f m",
			opts.FootMarker, opts.BallMarker, opts.ImpactFrame, report.ContactGap, opts.Tolerance))
	}
	if report.ContactGap < -opts.Tolerance {
		report.Flags = append(report.Flags, fmt.Sprintf(
			"foot marker %q penetrates ball marker %q at frame %d: signed surface gap %+.4f m, tolerance %.4f m",
			opts.FootMarker, opts.BallMarker, opts.ImpactFrame, report.ContactGap, opts.Tolerance))
	}
	return report, nil
}
