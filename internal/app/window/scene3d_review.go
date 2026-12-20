package window

import (
	"context"
	"net/http"
	"time"

	"github.com/kayiik/facet/internal/app/journeys"
)

// scene3dReview exposes the shared scene3d_review executor to the App: the
// same inspect, preview, diff, frame_range, cancel and resume operations
// the CLI and MCP run, with every input, cache and output kept inside the
// named project. A tool failure is reported in the envelope, not as an HTTP
// error, like a technical review or preview slice.
func (s *Server) scene3dReview(w http.ResponseWriter, r *http.Request) error {
	var req journeys.Scene3DReviewRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	loc, err := journeys.LocateProject(s.opts(), r.PathValue("slug"))
	if err != nil {
		return err
	}
	seconds := req.TimeoutSeconds
	if seconds <= 0 {
		seconds = 1800
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(seconds+60)*time.Second)
	defer cancel()
	outcome, envelope, err := journeys.Scene3DReview(ctx, loc.Dir, req)
	if err != nil {
		return err
	}
	out := map[string]any{"envelope": envelope}
	if outcome != nil {
		output := map[string]any{
			"operation": outcome.Operation, "status": outcome.Status,
			"cancelled": outcome.Cancelled, "output_preserved": outcome.OutputPreserved,
			"already_completed": outcome.AlreadyComplete,
		}
		if outcome.JobID != "" {
			output["job_id"] = outcome.JobID
		}
		if outcome.SHA256 != "" {
			output["sha256"] = outcome.SHA256
		}
		if outcome.File != "" {
			output["file"] = outcome.File
			if ref, ok := loc.MediaRef(outcome.File); ok {
				if _, err := journeys.ResolveMediaRef(s.opts(), ref); err == nil {
					output["url"] = journeys.MediaURL(mediaRoute, ref)
				}
			}
		}
		out["output"] = output
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
