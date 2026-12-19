package scene3d

import (
	"math"
	"strings"
	"testing"
)

// #127 ShotCheck controls. The synthetic shot is built so the correct
// answers are known exactly: the plant marker never moves, the toe
// reaches the ball surface at frame 52 of 60 fps, and every failing
// control below changes exactly one declared value. The penetration
// control is the direction the #126 check lost: a signed gap of
// -0.05 m must fail, not read as zero.

const (
	shotFPS       = 60.0
	shotImpact    = 52
	shotBallR     = 0.11
	shotFootR     = 0.02
	shotTolerance = 0.02
)

// syntheticShot builds a 2 s clip: ankle_L planted at (0, 0.09, 0),
// ball centred at (0.5, 0.11, 0), toe_R starting 0.40 m short of the
// ball centre, reaching exactly foot+ball radius from the centre at
// the impact frame, and ending past it.
func syntheticShot() *Motion {
	impactT := float64(shotImpact) / shotFPS
	ball := Vec3{0.5, 0.11, 0}
	reach := shotFootR + shotBallR
	nodes := []motionNode{
		{name: "ankle_L", parent: -1, restT: Vec3{0, 0.09, 0}, restR: Quat{0, 0, 0, 1}},
		{name: "toe_R", parent: -1, restT: Vec3{}, restR: Quat{0, 0, 0, 1}},
		{name: "ball", parent: -1, restT: ball, restR: Quat{0, 0, 0, 1}},
	}
	clip := &motionClip{
		name:     "delivery",
		duration: 2,
		keys:     3,
		channels: []motionChannel{{
			node:  1,
			path:  "translation",
			times: []float64{0, impactT, 2},
			vecs: []Vec3{
				{ball[0] - 0.40, ball[1], ball[2]},
				{ball[0] - reach, ball[1], ball[2]},
				{ball[0] + 0.30, ball[1], ball[2]},
			},
		}},
	}
	return &Motion{
		nodes:  nodes,
		byName: map[string]int{"ankle_L": 0, "toe_R": 1, "ball": 2},
		clips:  map[string]*motionClip{"delivery": clip},
		order:  []string{"delivery"},
	}
}

func shotOptions() ShotOptions {
	return ShotOptions{
		Clip: "delivery", FPS: shotFPS,
		PlantMarker: "ankle_L", PlantStartFrame: 0, PlantEndFrame: shotImpact,
		FootMarker: "toe_R", BallMarker: "ball",
		FootRadius: shotFootR, BallRadius: shotBallR,
		ImpactFrame: shotImpact, Tolerance: shotTolerance,
	}
}

func TestShotCheckValidShotPasses(t *testing.T) {
	r, err := ShotCheck(syntheticShot(), shotOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() {
		t.Fatalf("flags = %v", r.Flags)
	}
	if math.Abs(r.ContactGap) > 1e-9 {
		t.Fatalf("contact gap = %v, want 0", r.ContactGap)
	}
	if r.MaxPlantDrift != 0 {
		t.Fatalf("plant drift = %v, want 0", r.MaxPlantDrift)
	}
	// Every declared plant frame (0..52) plus the impact sample.
	if want := shotImpact + 1 + 1; r.Samples != want {
		t.Fatalf("samples = %d, want %d", r.Samples, want)
	}
	if len(r.PlantSamples) != shotImpact+1 || r.PlantSamples[0].Frame != 0 || r.PlantSamples[shotImpact].Frame != shotImpact {
		t.Fatalf("plant samples = %v", r.PlantSamples)
	}
}

// Failing control: a ball radius declared 5 cm too large puts the
// signed gap at -0.05 m. A check that clamps negative gaps to zero
// passes this; ShotCheck must flag penetration.
func TestShotCheckPenetrationControlFails(t *testing.T) {
	o := shotOptions()
	o.BallRadius += 0.05
	r, err := ShotCheck(syntheticShot(), o)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK() {
		t.Fatal("penetration control passed, want failure")
	}
	if math.Abs(r.ContactGap-(-0.05)) > 1e-9 {
		t.Fatalf("contact gap = %v, want -0.05 (signed, not clamped)", r.ContactGap)
	}
	if !strings.Contains(strings.Join(r.Flags, " "), "penetrates") {
		t.Fatalf("flags = %v", r.Flags)
	}
}

// Failing control: declaring impact at frame 0, where the toe is
// still 0.27 m from the surface, must flag a miss.
func TestShotCheckMissedImpactControlFails(t *testing.T) {
	o := shotOptions()
	o.ImpactFrame = 0
	r, err := ShotCheck(syntheticShot(), o)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK() {
		t.Fatal("missed-impact control passed, want failure")
	}
	if math.Abs(r.ContactGap-(0.40-shotFootR-shotBallR)) > 1e-9 {
		t.Fatalf("contact gap = %v", r.ContactGap)
	}
}

// Failing control: the moving toe declared as the plant marker must
// flag drift over the plant frames.
func TestShotCheckPlantDriftControlFails(t *testing.T) {
	o := shotOptions()
	o.PlantMarker = "toe_R"
	r, err := ShotCheck(syntheticShot(), o)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK() {
		t.Fatal("plant-drift control passed, want failure")
	}
	if r.MaxPlantDrift <= shotTolerance {
		t.Fatalf("max plant drift = %v", r.MaxPlantDrift)
	}
}

// A marker that does not exist is an explicit error, never a pass —
// including when it would only be reached inside a sampling window.
func TestShotCheckMissingMarkerFailsExplicitly(t *testing.T) {
	o := shotOptions()
	o.FootMarker = "nonexistent"
	if _, err := ShotCheck(syntheticShot(), o); err == nil || !strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("want named missing-marker error, got %v", err)
	}
	o = shotOptions()
	o.PlantMarker = "nonexistent"
	if _, err := ShotCheck(syntheticShot(), o); err == nil || !strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("want named missing-marker error, got %v", err)
	}
}

// A declared frame beyond the clip cannot be measured and must error
// rather than clamp to the last pose.
func TestShotCheckFrameOutsideClipFailsExplicitly(t *testing.T) {
	o := shotOptions()
	o.ImpactFrame = 180 // 3 s into a 2 s clip
	if _, err := ShotCheck(syntheticShot(), o); err == nil || !strings.Contains(err.Error(), "outside clip") {
		t.Fatalf("want outside-clip error, got %v", err)
	}
}
