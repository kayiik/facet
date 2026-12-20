package toolbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The #175 loudness controls: the delivery stage must never publish a
// file whose decoded true peak exceeds the -1.5 dBFS ceiling, under
// the default target and under explicit ones — including when the
// target forces a large amplification of a quiet mix (the exact case
// that shipped a +1.5 dBFS peak while reporting no clipping risk).

func writeToneVideo(t *testing.T, path string, amplitude float64) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:r=10:d=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-af", "volume=" + formatFloat(amplitude),
		"-c:v", "mpeg4", "-c:a", "aac", "-ar", "48000", "-shortest", path}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("tone video: %v\n%s", err, out)
	}
}

func TestNormalizeLoudnessHoldsPeakCeiling(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	ctx := context.Background()
	cases := []struct {
		name      string
		amplitude float64
		target    float64
	}{
		{"default target amplifies a quiet mix", 0.02, -14},
		{"explicit quiet target", 0.02, -23},
		{"explicit hot target", 0.02, -10},
		{"loud mix at default target", 0.9, -14},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tone.mp4")
			writeToneVideo(t, path, c.amplitude)
			before, err := decodedTruePeakDB(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			if err := normalizeLoudness(ctx, path, c.target); err != nil {
				t.Fatal(err)
			}
			after, err := decodedTruePeakDB(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			if after > peakCeilingDBFS {
				t.Fatalf("decoded true peak %.2f dBFS exceeds the %.1f dBFS ceiling (target %g LUFS, input peak %.2f)", after, peakCeilingDBFS, c.target, before)
			}
			if c.amplitude < 0.1 && after < before+6 {
				t.Fatalf("quiet mix was not amplified toward the target: peak %.2f -> %.2f dBFS", before, after)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNormalizeLoudnessNoAudioIsUntouched(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	path := filepath.Join(t.TempDir(), "silent.mp4")
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:r=10:d=1", "-c:v", "mpeg4", path}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("silent video: %v\n%s", err, out)
	}
	if err := normalizeLoudness(context.Background(), path, -14); err != nil {
		t.Fatal(err)
	}
}
