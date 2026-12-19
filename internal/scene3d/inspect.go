package scene3d

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AssetReport is the byte-verified record for one declared asset.
type AssetReport struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	SizeBytes int    `json:"size_bytes"`
	Verified  bool   `json:"verified"`
}

// ClipReport is the inspection record for one scene clip. MotionClips,
// MotionJoints and MotionDurationSeconds are filled from ParseMotion on
// the clip asset's actual bytes when the clip names an asset; a clip
// asset that does not parse as a motion bake is a refusal, not a silent
// pass, because playback would consume exactly those bytes.
type ClipReport struct {
	ID                    string   `json:"id"`
	ActorID               string   `json:"actor_id"`
	AssetID               string   `json:"asset_id,omitempty"`
	StartFrame            int      `json:"start_frame"`
	EndFrame              int      `json:"end_frame"`
	MotionClips           []string `json:"motion_clips,omitempty"`
	MotionJoints          []string `json:"motion_joints,omitempty"`
	MotionDurationSeconds float64  `json:"motion_duration_seconds,omitempty"`
}

// Report is the byte-aware inspection of one scene3d record in a project.
type Report struct {
	SceneID  string        `json:"scene_id"`
	Version  string        `json:"version"`
	Units    string        `json:"units"`
	Axes     string        `json:"axes"`
	Assets   []AssetReport `json:"assets"`
	Clips    []ClipReport  `json:"clips"`
	Delivery Delivery      `json:"delivery"`
	Verified bool          `json:"verified"`
}

// InspectProject loads the scene3d record at scenePath, reads every
// declared asset's actual bytes from projectDir (asset paths are
// project-relative, as Validate's path check enforces), and validates
// the record against those bytes — Scene.Validate with a non-nil map,
// never the Validate(nil) that Parse performs, under which a correctly
// formatted but wrong digest passes. Each clip that names an asset has
// that asset parsed with ParseMotion, so an embedded clip that is not a
// self-contained motion bake is refused here, before any encoding.
//
// A tampered asset is refused at the same field path the package tests
// pin: assets[<i>].sha256.
func InspectProject(scenePath, projectDir string) (*Report, error) {
	data, err := os.ReadFile(scenePath)
	if err != nil {
		return nil, fail("scene_path", "cannot read scene record: %v", err)
	}
	scene, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if projectDir == "" {
		projectDir = "."
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, fail("project_dir", "cannot resolve project dir: %v", err)
	}
	assetBytes := make(map[string][]byte, len(scene.Assets))
	report := &Report{
		SceneID: scene.ID, Version: scene.Version, Units: scene.Units, Axes: scene.Axes,
		Delivery: scene.Delivery, Verified: true,
	}
	for i, a := range scene.Assets {
		full := filepath.Join(root, filepath.FromSlash(a.Path))
		if rel, err := filepath.Rel(root, full); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fail(fmt.Sprintf("assets[%d].path", i), "path %q escapes the project", a.Path)
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, fail(fmt.Sprintf("assets[%d].path", i), "cannot read asset %q bytes: %v", a.ID, err)
		}
		assetBytes[a.ID] = b
		report.Assets = append(report.Assets, AssetReport{
			ID: a.ID, Kind: a.Kind, Path: a.Path, SHA256: a.SHA256, SizeBytes: len(b), Verified: true,
		})
	}
	// The byte-aware check Parse skipped: digests verified against the
	// actual project bytes, keyed by asset ID.
	if err := scene.Validate(assetBytes); err != nil {
		return nil, err
	}
	for _, c := range scene.Clips {
		cr := ClipReport{ID: c.ID, ActorID: c.ActorID, AssetID: c.AssetID, StartFrame: c.StartFrame, EndFrame: c.EndFrame}
		if c.AssetID != "" {
			motion, err := ParseMotion(assetBytes[c.AssetID])
			if err != nil {
				return nil, fail("clips", "clip %q asset %q is not a parseable motion bake: %v", c.ID, c.AssetID, err)
			}
			cr.MotionClips = motion.Clips()
			if cr.MotionClips == nil {
				cr.MotionClips = []string{}
			}
			cr.MotionJoints = motion.Joints()
			if cr.MotionJoints == nil {
				cr.MotionJoints = []string{}
			}
			for _, name := range cr.MotionClips {
				if d, err := motion.Duration(name); err == nil && d > cr.MotionDurationSeconds {
					cr.MotionDurationSeconds = d
				}
			}
		}
		report.Clips = append(report.Clips, cr)
	}
	if report.Assets == nil {
		report.Assets = []AssetReport{}
	}
	if report.Clips == nil {
		report.Clips = []ClipReport{}
	}
	return report, nil
}
