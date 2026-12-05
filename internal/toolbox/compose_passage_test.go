package toolbox

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPassageBoundsAndNames(t *testing.T) {
	from, to := 1.0, 4.0
	p := passageOptions{FromSeconds: &from, ToSeconds: &to, Shapes: []string{"9:16"}}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	start, end, err := p.frameRange(30, 150)
	if start != 30 || end != 120 || err != nil {
		t.Fatalf("unexpected frame range: %d:%d (%v)", start, end, err)
	}
	want := filepath.Join("project", "renders", "master.9x16.1-4.mp4")
	if got := p.filename(filepath.Join("project", "master.mp4"), "9:16"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, tc := range []struct {
		name     string
		from, to float64
	}{
		{"negative", -1, 4}, {"reversed", 4, 1}, {"past end", 1, 5.5}, {"subframe", 1.01, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := passageOptions{FromSeconds: &tc.from, ToSeconds: &tc.to}
			if invalid.validate() == nil {
				if _, _, err := invalid.frameRange(30, 150); err == nil {
					t.Fatal("invalid range accepted")
				}
			}
		})
	}
	f := 1
	p.FromFrame = &f
	if p.validate() == nil {
		t.Fatal("mixed time and frame units accepted")
	}
}

func TestPassagePosterAndSlice(t *testing.T) {
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s is required", name)
		}
	}
	ctx := context.Background()
	dir := t.TempDir()
	master := filepath.Join(dir, "master.mp4")
	video := "testsrc2=s=320x180:r=10:d=5"
	args := []string{"-v", "error", "-f", "lavfi", "-i", video, "-f", "lavfi", "-i", "sine=d=5", "-vf", "drawbox=c=black:t=fill:enable='lt(t,1)'", "-c:v", "libx264", "-threads", "1", "-pix_fmt", "yuv420p", "-c:a", "aac", master}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
	original, err := os.ReadFile(master)
	if err != nil {
		t.Fatal(err)
	}
	render := func(path string) (any, []string, error) {
		err := os.WriteFile(path, original, 0600)
		return map[string]any{"output": path}, nil, err
	}
	from, to, poster := 0, 30, 12
	p := passageOptions{FromFrame: &from, ToFrame: &to, DeliveryMode: true}
	output := p.filename(master, "")
	if _, _, err := renderPostprocessedPassage(ctx, 30*time.Second, output, p, render); err == nil || !strings.Contains(err.Error(), "frame 0 is blank") {
		t.Fatalf("expected frame 0 failure, got %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("blank render was published: %v", err)
	}
	p.PosterFrame = &poster
	if _, _, err := renderPostprocessedPassage(ctx, 30*time.Second, output, p, render); err != nil {
		t.Fatal(err)
	}
	frames, fps, audio, err := passageStreamInfo(ctx, 10*time.Second, output)
	if err != nil || frames != 30 || fps != 10 || !audio {
		t.Fatalf("want 3 seconds at 10fps with audio, got %d frames at %.2f fps, audio %t, err %v", frames, fps, audio, err)
	}
	unchanged, err := os.ReadFile(master)
	if err != nil || !bytes.Equal(original, unchanged) {
		t.Fatalf("master changed: %v", err)
	}
}

func TestRemotionNativePassage(t *testing.T) {
	composer := os.Getenv(ComposerDirEnv)
	if composer == "" || !fileExists(filepath.Join(composer, "node_modules", "@remotion", "cli", "remotion-cli.js")) {
		t.Skip("set FACET_REMOTION_COMPOSER to the built composer to run the native render")
	}
	dir := t.TempDir()
	master := filepath.Join(dir, "master.mp4")
	if err := os.WriteFile(master, []byte("previous master"), 0600); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{
		"output": master, "width": 320, "height": 180, "fps": 10, "from_seconds": 1, "to_seconds": 4,
		"poster_frame": 45, "delivery_mode": true, "duration_seconds": 5,
		"cuts": []any{map[string]any{"type": "text_card", "id": "title", "text": "Slice test", "in_seconds": 0, "out_seconds": 5}},
	}
	data, _ := json.Marshal(req)
	value, _, err := doVideoComposeContext(context.Background(), "run", data)
	if err != nil {
		if f, ok := err.(*toolFailure); ok {
			t.Fatalf("%v: %v", err, f.err.Details)
		}
		t.Fatal(err)
	}
	output := value.(map[string]any)["output"].(string)
	if output != filepath.Join(dir, "renders", "master.1-4.mp4") {
		t.Fatalf("unexpected output path: %s", output)
	}
	frames, fps, _, err := passageStreamInfo(context.Background(), 10*time.Second, output)
	if err != nil || frames != 30 || fps != 10 {
		t.Fatalf("want exactly 30 frames at 10fps: %d %.2f %v", frames, fps, err)
	}
	prior, err := os.ReadFile(master)
	if err != nil || string(prior) != "previous master" {
		t.Fatalf("master changed: %v", err)
	}
}

func TestHyperFramesStagedShape(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "index.html")
	html := `<html><body><main data-composition-id="root" data-width='1920' data-height=1080><div data-width="300"></div></main></body></html>`
	if err := os.WriteFile(path, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	if err := setHyperFramesShape(workspace, "4:5"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), `data-width="1080" data-height="1350" data-facet-aspect="4:5"`) || !strings.Contains(string(got), `<div data-width="300">`) {
		t.Fatalf("unexpected shaped workspace: %s (%v)", got, err)
	}
}
