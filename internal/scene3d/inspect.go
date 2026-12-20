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
//
// Byte verification and playback readiness are separate claims.
// PlaybackReady is true only when the clip's explicitly selected Take
// exists in the asset and the declared source interval fits inside
// that take. MotionDurationSeconds is the selected take's duration —
// never the longest take in the asset, and a take is never guessed
// from the clip ID. A clip with no selected take is byte-verifiable
// but not playback-ready.
type ClipReport struct {
	ID                    string   `json:"id"`
	ActorID               string   `json:"actor_id"`
	AssetID               string   `json:"asset_id,omitempty"`
	Take                  string   `json:"take,omitempty"`
	StartFrame            int      `json:"start_frame"`
	EndFrame              int      `json:"end_frame"`
	MotionClips           []string `json:"motion_clips,omitempty"`
	MotionJoints          []string `json:"motion_joints,omitempty"`
	MotionDurationSeconds float64  `json:"motion_duration_seconds,omitempty"`
	PlaybackReady         bool     `json:"playback_ready"`
}

// Report is the byte-aware inspection of one scene3d record in a project.
//
// Verified is byte verification only: every declared asset's digest
// matched its actual project bytes. PlaybackReady is the separate
// playback claim: every clip that plays motion selected a take that
// exists, with a source interval that fits that take. A report can be
// Verified without being PlaybackReady; the two are never conflated.
type Report struct {
	SceneID       string        `json:"scene_id"`
	Version       string        `json:"version"`
	Units         string        `json:"units"`
	Axes          string        `json:"axes"`
	Assets        []AssetReport `json:"assets"`
	Clips         []ClipReport  `json:"clips"`
	Delivery      Delivery      `json:"delivery"`
	Verified      bool          `json:"verified"`
	PlaybackReady bool          `json:"playback_ready"`
}

// fitsWithinTake reports whether seconds fits inside a take of the
// given duration, compared at the timestamp precision of the take
// itself: glTF key times are float32, so a take ending at the float32
// nearest 0.7s stores 0.699999988079071, while the float64 quotient
// 21/30 is slightly larger than 0.7. A fixed small epsilon rejects
// that exact fit ("0.7000s exceeds 0.7000s"); comparing both operands
// as float32 — the precision the take's timestamps actually carry —
// accepts the exact fit and still rejects one frame over. Both
// duration checks (source interval and canvas span) share this
// comparison, and a real overrun remains a failure.
func fitsWithinTake(seconds, takeDuration float64) bool {
	return float32(seconds) <= float32(takeDuration)
}

// inspectScene builds the inspection report from an already parsed scene
// and its verified bytes, without touching the filesystem.
func inspectScene(scene *Scene, assetBytes map[string][]byte) (*Report, error) {
	if err := scene.Validate(assetBytes); err != nil {
		return nil, err
	}
	report := &Report{
		SceneID: scene.ID, Version: scene.Version, Units: scene.Units, Axes: scene.Axes,
		Delivery: scene.Delivery, Verified: true, PlaybackReady: true,
	}
	for _, a := range scene.Assets {
		report.Assets = append(report.Assets, AssetReport{
			ID: a.ID, Kind: a.Kind, Path: a.Path, SHA256: a.SHA256,
			SizeBytes: len(assetBytes[a.ID]), Verified: true,
		})
	}
	for i, c := range scene.Clips {
		cr := ClipReport{ID: c.ID, ActorID: c.ActorID, AssetID: c.AssetID, Take: c.Take, StartFrame: c.StartFrame, EndFrame: c.EndFrame}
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
			// A scene clip referencing an asset is a motion claim:
			// playback consumes an animation from exactly those
			// bytes. An asset with no animations at all cannot play
			// it, however well its digest verifies — byte
			// verification is not playback readiness. (Assets no
			// clip references are static and remain valid with no
			// animations.)
			if len(cr.MotionClips) == 0 {
				return nil, fail(fmt.Sprintf("clips[%d].asset_id", i),
					"clip %q requires motion but asset %q contains no animations", c.ID, c.AssetID)
			}
			if c.Take != "" {
				// Validate the explicitly selected take — never a
				// take guessed from the clip ID — and the declared
				// source interval against that take's duration.
				d, err := motion.Duration(c.Take)
				if err != nil {
					return nil, fail(fmt.Sprintf("clips[%d].take", i),
						"clip %q selected take %q not in asset %q: %v", c.ID, c.Take, c.AssetID, err)
				}
				cr.MotionDurationSeconds = d
				if scene.Delivery.FPS > 0 {
					if c.SourceStartFrame != nil && c.SourceEndFrame != nil {
						// With an explicit source interval, the
						// interval is what the take must cover;
						// the canvas span is a separate timeline
						// placement (retiming lives in TimeMaps).
						if end := float64(*c.SourceEndFrame) / scene.Delivery.FPS; !fitsWithinTake(end, d) {
							return nil, fail(fmt.Sprintf("clips[%d].source_end_frame", i),
								"clip %q source interval [%d, %d) at %v fps ends at %.4fs, beyond selected take %q duration %.4fs",
								c.ID, *c.SourceStartFrame, *c.SourceEndFrame, scene.Delivery.FPS, end, c.Take, d)
						}
					} else {
						// Without a source interval the clip
						// plays the take from its start for the
						// clip's canvas span, so the canvas
						// duration at the delivery fps must fit
						// inside the take. There is no implicit
						// looping or holding: a span longer
						// than the take is a refusal, not a
						// silent stretch.
						if span := float64(c.EndFrame-c.StartFrame) / scene.Delivery.FPS; !fitsWithinTake(span, d) {
							return nil, fail(fmt.Sprintf("clips[%d].end_frame", i),
								"clip %q spans %.4fs at %v fps with no source interval, beyond selected take %q duration %.4fs (no implicit loop or hold)",
								c.ID, span, scene.Delivery.FPS, c.Take, d)
						}
					}
				}
				cr.PlaybackReady = true
			}
		}
		if !cr.PlaybackReady {
			report.PlaybackReady = false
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

// InspectProject loads the scene3d record at scenePath, reads every
// declared asset's actual bytes from projectDir (asset paths are
// project-relative, as Validate's path check enforces), and validates
// the record against those bytes — Scene.Validate with a non-nil map,
// never the Validate(nil) that Parse performs, under which a correctly
// formatted but wrong digest passes. Each clip that names an asset has
// that asset parsed with ParseMotion, so an embedded clip that is not a
// self-contained motion bake is refused here, before any encoding.
// Playback is validated separately from bytes: a clip whose asset
// contains no animations, whose explicitly selected take is missing
// from the asset, or whose source interval overruns that take is
// refused here, before any rendering.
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
	}
	return inspectScene(scene, assetBytes)
}
