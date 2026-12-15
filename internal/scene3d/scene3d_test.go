package scene3d

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func digest(b string) string {
	sum := sha256.Sum256([]byte(b))
	return hex.EncodeToString(sum[:])
}

func valid() *Scene {
	return &Scene{
		Version: Version, ID: "kick", Units: "meters", Axes: "right_handed_y_up",
		Assets: []Asset{
			{ID: "hero-rig", Kind: "rig", Path: "assets/hero.glb", SHA256: digest("hero")},
			{ID: "ball", Kind: "mesh", Path: "assets/ball.glb", SHA256: digest("ball")},
			{ID: "kick-anim", Kind: "animation", Path: "assets/kick.glb", SHA256: digest("kick")},
		},
		Materials: []Material{{ID: "kit", BaseColor: "#224466"}},
		Actors: []Actor{
			{ID: "hero", AssetID: "hero-rig", MaterialIDs: []string{"kit"}},
			{ID: "ball-actor", AssetID: "ball", ParentActorID: "hero"},
		},
		Clips: []Clip{{ID: "kick-clip", ActorID: "hero", AssetID: "kick-anim", StartFrame: 0, EndFrame: 1080}},
		Paths: []Path{{ID: "run-path", ActorID: "hero", Points: []PathPoint{
			{Frame: 0, Position: [3]float64{0, 0, 0}},
			{Frame: 540, Position: [3]float64{5, 0, 0}},
		}}},
		Contacts:    []Contact{{ID: "plant", ActorID: "hero", OtherActorID: "ball-actor", Joint: "ankle", StartFrame: 500, EndFrame: 560}},
		Cameras:     []Camera{{ID: "cam-a", FocalLengthMM: 35, LookAtActorID: "hero"}},
		Shots:       []Shot{{ID: "shot-1", CameraID: "cam-a", ClipIDs: []string{"kick-clip"}, StartFrame: 0, EndFrame: 1080}},
		TimeMaps:    []TimeMap{{ID: "slowmo", ClipID: "kick-clip", SourceStartFrame: 0, SourceEndFrame: 540, TargetStartFrame: 0, TargetEndFrame: 1080}},
		SoundEvents: []SoundEvent{{ID: "thump", Frame: 540, GainDB: -6}},
		Delivery:    Delivery{FPS: 30, Width: 1920, Height: 1080, StartFrame: 0, EndFrame: 1080},
	}
}

func TestValidRoundTripsAndFrameMapping(t *testing.T) {
	s := valid()
	data, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := back.Marshal()
	if string(again) != string(data) {
		t.Fatalf("round-trip drift:\n%s\n%s", data, again)
	}
	frames := s.Delivery.Frames()
	if len(frames) != 1080 || frames[0] != 0 || frames[1079] != 1079 {
		t.Fatalf("[0,1080) must map to canvas frames 0-1079, got len=%d first/last=%v", len(frames), frames[:1])
	}
	// Digests verify against real bytes.
	if err := s.Validate(map[string][]byte{
		"hero-rig": []byte("hero"), "ball": []byte("ball"), "kick-anim": []byte("kick"),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRejectionsCarryFieldPaths(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Scene)
		field  string
	}{
		{"unknown version", func(s *Scene) { s.Version = "2.0" }, "version"},
		{"missing clip in shot", func(s *Scene) { s.Shots[0].ClipIDs = []string{"nope"} }, "shots[0].clip_ids[0]"},
		{"missing clip in time map", func(s *Scene) { s.TimeMaps[0].ClipID = "nope" }, "time_maps[0].clip_id"},
		{"invalid clip range", func(s *Scene) { s.Clips[0].EndFrame = 0 }, "clips[0].end_frame"},
		{"invalid delivery range", func(s *Scene) { s.Delivery.EndFrame = s.Delivery.StartFrame }, "delivery.end_frame"},
		{"path escape", func(s *Scene) { s.Assets[0].Path = "../secret.glb" }, "assets[0].path"},
		{"absolute path", func(s *Scene) { s.Assets[0].Path = "/etc/passwd" }, "assets[0].path"},
		{"broken digest format", func(s *Scene) { s.Assets[0].SHA256 = "xyz" }, "assets[0].sha256"},
		{"actor cycle", func(s *Scene) { s.Actors[0].ParentActorID = "ball-actor" }, "actors[0].parent_actor_id"},
		{"path cycle", func(s *Scene) {
			s.Paths = append(s.Paths, Path{ID: "p2", ActorID: "hero", ParentPathID: "run-path",
				Points: []PathPoint{{Frame: 0}}})
			s.Paths[0].ParentPathID = "p2"
		}, "paths[0].parent_path_id"},
		{"missing asset", func(s *Scene) { s.Actors[0].AssetID = "nope" }, "actors[0].asset_id"},
		{"unknown units", func(s *Scene) { s.Units = "furlongs" }, "units"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := valid()
			tc.mutate(s)
			err := s.Validate(nil)
			if err == nil || !strings.HasPrefix(err.Error(), tc.field+":") {
				t.Fatalf("want field path %s, got %v", tc.field, err)
			}
		})
	}
	// Broken digest against supplied bytes.
	s := valid()
	err := s.Validate(map[string][]byte{"hero-rig": []byte("tampered"), "ball": []byte("ball"), "kick-anim": []byte("kick")})
	if err == nil || !strings.HasPrefix(err.Error(), "assets[0].sha256:") {
		t.Fatalf("want digest mismatch at assets[0].sha256, got %v", err)
	}
}

func TestExisting2DScenePlanStillLoadsAndScene3DRefIsOptional(t *testing.T) {
	data, err := os.ReadFile("../../schemas/artifacts/scene_plan.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	props := schema["properties"].(map[string]any)["scenes"].(map[string]any)["items"].(map[string]any)
	required := props["required"].([]any)
	for _, r := range required {
		if r == "scene3d_ref" {
			t.Fatal("scene3d_ref must stay optional so 2D projects load unchanged")
		}
	}
	if _, ok := props["properties"].(map[string]any)["scene3d_ref"]; !ok {
		t.Fatal("scene_plan must extend by scene3d_ref reference")
	}
	// The shipped scene3d schema parses and pins the version.
	data, err = os.ReadFile("../../schemas/artifacts/scene3d.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s3 map[string]any
	if err := json.Unmarshal(data, &s3); err != nil {
		t.Fatal(err)
	}
	if got := s3["properties"].(map[string]any)["version"].(map[string]any)["const"]; got != Version {
		t.Fatalf("schema version const %v != %s", got, Version)
	}
}
