package scene3d

import (
	"math"
	"strings"
	"testing"
)

// Contact measurement controls (facet #127, authored implementation).
// The synthetic take is built so the answers are exact: the support
// joint never moves, the toe reaches the ball surface — ball centre
// minus the declared ball radius, with the toe declaring radius 0
// because the toe joint sits on its own surface — at frame 30 of
// 60 fps, and each failing control changes exactly one declaration.

const (
	contactFPS    = 60.0
	contactImpact = 30
	contactBallR  = 0.11
)

func contactMotion() *Motion {
	ball := Vec3{0.60, 0.11, 0}
	nodes := []motionNode{
		{name: "support_L", parent: -1, restT: Vec3{0, 0.08, 0}, restR: Quat{0, 0, 0, 1}},
		{name: "toe_R", parent: -1, restT: Vec3{}, restR: Quat{0, 0, 0, 1}},
		{name: "ball", parent: -1, restT: ball, restR: Quat{0, 0, 0, 1}},
	}
	impactT := float64(contactImpact) / contactFPS
	clip := &motionClip{
		name: "strike", duration: 1.5, keys: 3,
		channels: []motionChannel{{
			node: 1, path: "translation",
			times: []float64{0, impactT, 1.5},
			vecs: []Vec3{
				{ball[0] - 0.50, ball[1], ball[2]},
				{ball[0] - contactBallR, ball[1], ball[2]},
				{ball[0] + 0.25, ball[1], ball[2]},
			},
		}},
	}
	return &Motion{
		nodes:  nodes,
		byName: map[string]int{"support_L": 0, "toe_R": 1, "ball": 2},
		clips:  map[string]*motionClip{"strike": clip},
		order:  []string{"strike"},
	}
}

func contactQuery() ContactQuery {
	return ContactQuery{
		Take: "strike", FPS: contactFPS,
		SupportJoint: "support_L", SupportStartFrame: 0, SupportEndFrame: contactImpact,
		FootJoint: "toe_R", BallJoint: "ball",
		FootRadius: 0, BallRadius: contactBallR,
		ImpactFrame: contactImpact, Tolerance: 0.005,
	}
}

func TestMeasureContactCleanStrike(t *testing.T) {
	r, err := MeasureContact(contactMotion(), contactQuery())
	if err != nil {
		t.Fatal(err)
	}
	if !r.Clean() {
		t.Fatalf("problems = %v", r.Problems)
	}
	if math.Abs(r.SurfaceGap) > 1e-9 {
		t.Fatalf("surface gap = %v, want 0", r.SurfaceGap)
	}
	if r.SupportMaxDrift != 0 || r.SupportSamples != contactImpact+1 {
		t.Fatalf("support drift/samples = %v/%d", r.SupportMaxDrift, r.SupportSamples)
	}
}

// Declaring a toe radius the joint does not have (it sits on the
// surface) manufactures a penetration reading: the signed gap moves
// by exactly the declared radius and the verdict flips. The report
// restates the declaration so the grading is auditable.
func TestMeasureContactDeclaredRadiusChangesVerdict(t *testing.T) {
	q := contactQuery()
	q.FootRadius = 0.02
	r, err := MeasureContact(contactMotion(), q)
	if err != nil {
		t.Fatal(err)
	}
	if r.Clean() {
		t.Fatal("inflated declared radius passed, want penetration problem")
	}
	if math.Abs(r.SurfaceGap-(-0.02)) > 1e-9 {
		t.Fatalf("surface gap = %v, want -0.02 (signed, not clamped)", r.SurfaceGap)
	}
	if !strings.Contains(strings.Join(r.Problems, " "), "penetrates") {
		t.Fatalf("problems = %v", r.Problems)
	}
}

func TestMeasureContactMissAndDriftFail(t *testing.T) {
	q := contactQuery()
	q.ImpactFrame = 0 // toe still 0.39 m short of the surface
	r, err := MeasureContact(contactMotion(), q)
	if err != nil {
		t.Fatal(err)
	}
	if r.Clean() || math.Abs(r.SurfaceGap-(0.50-contactBallR)) > 1e-9 {
		t.Fatalf("miss control: gap = %v problems = %v", r.SurfaceGap, r.Problems)
	}
	q = contactQuery()
	q.SupportJoint = "toe_R" // the moving joint declared as support
	r, err = MeasureContact(contactMotion(), q)
	if err != nil {
		t.Fatal(err)
	}
	if r.Clean() || r.SupportMaxDrift <= q.Tolerance {
		t.Fatalf("drift control: drift = %v problems = %v", r.SupportMaxDrift, r.Problems)
	}
}

func TestMeasureContactUnmeasurableFailsExplicitly(t *testing.T) {
	q := contactQuery()
	q.FootJoint = "toe_L"
	if _, err := MeasureContact(contactMotion(), q); err == nil || !strings.Contains(err.Error(), `"toe_L"`) {
		t.Fatalf("want named missing-joint error, got %v", err)
	}
	q = contactQuery()
	q.ImpactFrame = 120 // 2s into a 1.5s take
	if _, err := MeasureContact(contactMotion(), q); err == nil || !strings.Contains(err.Error(), "outside take") {
		t.Fatalf("want outside-take error, got %v", err)
	}
	q = contactQuery()
	q.BallRadius = -0.1
	if _, err := MeasureContact(contactMotion(), q); err == nil {
		t.Fatal("negative radius accepted")
	}
}
