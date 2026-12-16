package components

import (
	"fmt"
	"io"

	"github.com/kayiik/facet/internal/doctor"
)

// Verify checks what `facet install defaults` must provide: every default
// component, and the runtimes the doctor resolves the same way the tools
// do. It prints one line per check and returns 0 only when nothing
// required is missing, so a scripted install can fail instead of
// reporting success with components absent.
func Verify(w io.Writer) int {
	var missing []string
	for _, s := range Statuses() {
		if !s.Component.Default {
			continue
		}
		mark, note := "ok ", ""
		if s.State == Missing {
			mark = "MISS"
			note = " — " + s.Detail
			missing = append(missing, s.ID)
		}
		fmt.Fprintf(w, "%s %-11s %s%s\n", mark, s.ID, s.State, note)
	}
	// The doctor resolves the same programs the tools run; a runtime it
	// cannot find names the component that provides it.
	needed := map[string]string{
		"FFmpeg": "ffmpeg", "FFprobe": "ffmpeg",
		"Node": "node", "Remotion Composer": "remotion",
	}
	report := doctor.Generate()
	for _, r := range report.Runtimes {
		id, ok := needed[r.Name]
		if !ok || r.Available {
			continue
		}
		already := false
		for _, m := range missing {
			if m == id {
				already = true
			}
		}
		if !already {
			fmt.Fprintf(w, "MISS %-11s %s\n", id, r.Details)
			missing = append(missing, id)
		}
	}
	for _, r := range report.Runtimes {
		if r.Name == "Chromium WebGL2 (CPU)" {
			fmt.Fprintf(w, "renderer Chromium WebGL2 (CPU) path=%s version=%s %s\n", r.Path, r.Version, r.Details)
		}
	}
	if len(missing) != 0 {
		fmt.Fprintf(w, "facet verify: %d required component(s) missing: %v; run: facet install %v\n", len(missing), missing, missing)
		return 1
	}
	fmt.Fprintln(w, "facet verify: all required components are present")
	return 0
}
