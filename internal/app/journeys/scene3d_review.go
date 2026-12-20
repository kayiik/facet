package journeys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kayiik/facet/internal/app/toolkit"
)

// Scene3DReviewRequest is one request to the shared 3D player review
// executor. Its operations are inspect, preview, diff, frame_range, cancel
// and resume; the App route forwards them to the same scene3d_review tool
// the CLI and MCP expose, confined to the project.
type Scene3DReviewRequest struct {
	Operation      string            `json:"operation"`
	ScenePath      string            `json:"scene_path,omitempty"`
	EngineVersion  string            `json:"engine_version,omitempty"`
	Seed           string            `json:"seed,omitempty"`
	Settings       map[string]any    `json:"settings,omitempty"`
	TeamColors     map[string]string `json:"team_colors,omitempty"`
	SoundSettings  map[string]any    `json:"sound_settings,omitempty"`
	ShotID         string            `json:"shot_id,omitempty"`
	OutputPath     string            `json:"output_path,omitempty"`
	FromFrame      *int              `json:"from_frame,omitempty"`
	ToFrame        *int              `json:"to_frame,omitempty"`
	JobID          string            `json:"job_id,omitempty"`
	ChunkSize      int               `json:"chunk_size,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

// Scene3DReviewOutcome describes the project file a successful preview,
// frame_range or resume published, when there is one.
type Scene3DReviewOutcome struct {
	Operation       string `json:"operation"`
	Status          string `json:"status,omitempty"`
	JobID           string `json:"job_id,omitempty"`
	File            string `json:"file,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	Cancelled       bool   `json:"cancelled,omitempty"`
	OutputPreserved bool   `json:"output_preserved,omitempty"`
	AlreadyComplete bool   `json:"already_completed,omitempty"`
}

// scene3dReviewToolRequest is the exact request the shared executor takes;
// it deliberately has no project_dir or cache_dir mismatch with the tool.
type scene3dReviewToolRequest struct {
	Operation      string            `json:"operation"`
	ScenePath      string            `json:"scene_path,omitempty"`
	ProjectDir     string            `json:"project_dir,omitempty"`
	CacheDir       string            `json:"cache_dir"`
	EngineVersion  string            `json:"engine_version,omitempty"`
	Seed           string            `json:"seed,omitempty"`
	Settings       map[string]any    `json:"settings,omitempty"`
	TeamColors     map[string]string `json:"team_colors,omitempty"`
	SoundSettings  map[string]any    `json:"sound_settings,omitempty"`
	ShotID         string            `json:"shot_id,omitempty"`
	OutputPath     string            `json:"output_path,omitempty"`
	FromFrame      *int              `json:"from_frame,omitempty"`
	ToFrame        *int              `json:"to_frame,omitempty"`
	JobID          string            `json:"job_id,omitempty"`
	ChunkSize      int               `json:"chunk_size,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

// Scene3DReview runs one of the 3D player's cache/review operations through
// the shared scene3d_review executor. Every path that could write stays in
// the project: the scene must resolve inside it, the cache lives under
// review/scene3d/cache, and a requested output or resumed job output must
// resolve inside the project as well.
func Scene3DReview(ctx context.Context, projectDir string, req Scene3DReviewRequest) (*Scene3DReviewOutcome, toolkit.Envelope, error) {
	lexicalRoot, canonicalRoot, err := projectRoots(projectDir)
	if err != nil {
		return nil, toolkit.Envelope{}, err
	}
	operation := strings.ToLower(strings.TrimSpace(req.Operation))
	switch operation {
	case "inspect", "preview", "diff", "frame_range", "cancel", "resume":
	default:
		return nil, toolkit.Envelope{}, fmt.Errorf("%w: operation must be inspect, preview, diff, frame_range, cancel or resume", ErrInvalidRequest)
	}
	cacheDir, err := ensureProjectSubDir(canonicalRoot, filepath.Join("review", "scene3d", "cache"))
	if err != nil {
		return nil, toolkit.Envelope{}, err
	}
	toolReq := scene3dReviewToolRequest{
		Operation: operation, CacheDir: cacheDir,
		EngineVersion: req.EngineVersion, Seed: req.Seed,
		Settings: req.Settings, TeamColors: req.TeamColors, SoundSettings: req.SoundSettings,
		ShotID: req.ShotID, FromFrame: req.FromFrame, ToFrame: req.ToFrame,
		JobID: req.JobID, ChunkSize: req.ChunkSize, TimeoutSeconds: req.TimeoutSeconds,
	}
	switch operation {
	case "cancel", "resume":
		if strings.TrimSpace(req.JobID) == "" {
			return nil, toolkit.Envelope{}, fmt.Errorf("%w: job_id is required to %s a frame_range job", ErrInvalidRequest, operation)
		}
		if operation == "resume" {
			if err := checkReviewJobOutput(lexicalRoot, canonicalRoot, cacheDir, req.JobID); err != nil {
				return nil, toolkit.Envelope{}, err
			}
		}
	default:
		target, err := resolveProjectFile(projectDir, req.ScenePath)
		if err != nil {
			return nil, toolkit.Envelope{}, err
		}
		toolReq.ScenePath = target.path
		toolReq.ProjectDir = canonicalRoot
		if operation == "preview" || operation == "frame_range" {
			output, err := scene3dReviewOutputPath(lexicalRoot, canonicalRoot, req.OutputPath, operation)
			if err != nil {
				return nil, toolkit.Envelope{}, err
			}
			toolReq.OutputPath = output
		}
	}
	data, err := json.Marshal(toolReq)
	if err != nil {
		return nil, toolkit.Envelope{}, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}
	envelope, err := runTool(ctx, canonicalRoot, "scene3d_review", data)
	if err != nil {
		return nil, toolkit.Envelope{}, err
	}
	if !envelope.OK {
		return nil, envelope, nil
	}
	outcome := &Scene3DReviewOutcome{Operation: operation}
	var result map[string]any
	if len(envelope.Result) > 0 {
		_ = json.Unmarshal(envelope.Result, &result)
	}
	if result != nil {
		if status, ok := result["status"].(string); ok {
			outcome.Status = status
		}
		if jobID, ok := result["job_id"].(string); ok {
			outcome.JobID = jobID
		}
		if sha, ok := result["output_sha256"].(string); ok {
			outcome.SHA256 = sha
		}
		if cancelled, ok := result["cancelled"].(bool); ok {
			outcome.Cancelled = cancelled
		}
		if preserved, ok := result["output_preserved"].(bool); ok {
			outcome.OutputPreserved = preserved
		}
		if complete, ok := result["already_completed"].(bool); ok {
			outcome.AlreadyComplete = complete
		}
		if output, ok := result["output"].(string); ok && strings.TrimSpace(output) != "" {
			if rel, err := projectRelative(lexicalRoot, canonicalRoot, output); err == nil {
				outcome.File = filepath.ToSlash(rel)
			}
		}
	}
	return outcome, envelope, nil
}

func scene3dReviewOutputPath(lexicalRoot, canonicalRoot, requested, operation string) (string, error) {
	if strings.TrimSpace(requested) == "" {
		dir, err := ensureProjectSubDir(canonicalRoot, filepath.Join("review", "scene3d"))
		if err != nil {
			return "", err
		}
		prefix := "preview"
		if operation == "frame_range" {
			prefix = "frame-range"
		}
		return filepath.Join(dir, newReviewID(prefix)+".mp4"), nil
	}
	rel, err := projectRelative(lexicalRoot, canonicalRoot, requested)
	if err != nil {
		return "", err
	}
	dirRel := filepath.Dir(rel)
	dir := canonicalRoot
	if dirRel != "." {
		dir, err = ensureProjectSubDir(canonicalRoot, dirRel)
		if err != nil {
			return "", err
		}
	}
	base := filepath.Base(rel)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return "", fmt.Errorf("%w: output_path must name a file inside the project", ErrInvalidRequest)
	}
	target := filepath.Join(dir, base)
	if info, statErr := os.Lstat(target); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: output_path %q is a symbolic link", ErrOutsideProject, requested)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%w: output_path %q must name a file", ErrInvalidRequest, requested)
		}
	} else if !missing(statErr) {
		return "", fmt.Errorf("inspect the output path: %w", statErr)
	}
	return target, nil
}

// checkReviewJobOutput refuses to resume a job whose recorded output would
// leave the project (for example a cache record edited or copied in from
// elsewhere). A missing or unreadable job is left to the executor to report.
func checkReviewJobOutput(lexicalRoot, canonicalRoot, cacheDir, jobID string) error {
	if !safeReviewJobID(jobID) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(cacheDir, "jobs", jobID+".json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read the review job: %w", err)
	}
	var job struct {
		OutputPath string `json:"output_path"`
	}
	if json.Unmarshal(raw, &job) != nil || strings.TrimSpace(job.OutputPath) == "" {
		return nil
	}
	if _, err := projectRelative(lexicalRoot, canonicalRoot, job.OutputPath); err != nil {
		return fmt.Errorf("%w: the review job output is outside the project", ErrOutsideProject)
	}
	return nil
}

func safeReviewJobID(id string) bool {
	if id == "" || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	for i, r := range id {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok || (i == 0 && !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}
