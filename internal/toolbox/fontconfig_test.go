package toolbox

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

func fontconfigEntries(env []string) []string {
	var out []string
	for _, entry := range env {
		if strings.HasPrefix(entry, "FONTCONFIG_") {
			out = append(out, entry)
		}
	}
	return out
}

func TestWithFontconfigPathLinux(t *testing.T) {
	exists := func(path string) bool { return path == "/etc/fonts/fonts.conf" }
	env := withFontconfigPath([]string{"PATH=/usr/bin", "HOME=/home/x"}, "linux", exists)
	if got := fontconfigEntries(env); !slices.Equal(got, []string{"FONTCONFIG_PATH=/etc/fonts"}) {
		t.Fatalf("fontconfig entries = %v, want [FONTCONFIG_PATH=/etc/fonts]", got)
	}
	if !slices.Contains(env, "PATH=/usr/bin") || !slices.Contains(env, "HOME=/home/x") {
		t.Fatalf("environment lost entries: %v", env)
	}
}

func TestWithFontconfigPathRespectsPersonsConfig(t *testing.T) {
	exists := func(string) bool { return true }
	for _, preset := range []string{"FONTCONFIG_PATH=/opt/my/fonts", "FONTCONFIG_FILE=/opt/my/fonts.conf"} {
		env := []string{"PATH=/usr/bin", preset}
		if got := withFontconfigPath(env, "linux", exists); !slices.Equal(got, env) {
			t.Fatalf("preset %s: env = %v, want unchanged %v", preset, got, env)
		}
	}
}

func TestWithFontconfigPathEmptyEntryReplacedNotDuplicated(t *testing.T) {
	exists := func(path string) bool { return path == "/etc/fonts/fonts.conf" }
	env := withFontconfigPath([]string{"FONTCONFIG_PATH=", "PATH=/usr/bin"}, "linux", exists)
	if got := fontconfigEntries(env); !slices.Equal(got, []string{"FONTCONFIG_PATH=/etc/fonts"}) {
		t.Fatalf("fontconfig entries = %v, want exactly [FONTCONFIG_PATH=/etc/fonts]", got)
	}
}

func TestWithFontconfigPathNoSystemConfigLeavesEnvAlone(t *testing.T) {
	none := func(string) bool { return false }
	env := []string{"PATH=/usr/bin"}
	if got := withFontconfigPath(env, "linux", none); !slices.Equal(got, env) {
		t.Fatalf("linux without fonts.conf: env = %v, want unchanged", got)
	}
	// Windows runs the Gyan build and has no system fontconfig directory.
	always := func(string) bool { return true }
	if got := withFontconfigPath(env, "windows", always); !slices.Equal(got, env) {
		t.Fatalf("windows: env = %v, want unchanged", got)
	}
}

func TestWithFontconfigPathDarwinPackageManagers(t *testing.T) {
	homebrew := func(path string) bool { return path == "/opt/homebrew/etc/fonts/fonts.conf" }
	env := withFontconfigPath(nil, "darwin", homebrew)
	if got := fontconfigEntries(env); !slices.Equal(got, []string{"FONTCONFIG_PATH=/opt/homebrew/etc/fonts"}) {
		t.Fatalf("darwin fontconfig entries = %v, want Homebrew path", got)
	}
	// /etc/fonts wins when both exist.
	both := func(path string) bool {
		return path == "/etc/fonts/fonts.conf" || path == "/opt/homebrew/etc/fonts/fonts.conf"
	}
	env = withFontconfigPath(nil, "darwin", both)
	if got := fontconfigEntries(env); !slices.Equal(got, []string{"FONTCONFIG_PATH=/etc/fonts"}) {
		t.Fatalf("darwin fontconfig entries = %v, want /etc/fonts first", got)
	}
}

func TestIsFFmpeg(t *testing.T) {
	for path, want := range map[string]bool{
		"ffmpeg": true,
		"/runtime/dependencies/ffmpeg/bin/ffmpeg": true,
		`C:\facet\ffmpeg.exe`:                     true,
		"FFmpeg.EXE":                              true,
		"ffprobe":                                 false,
		"/usr/bin/node":                           false,
		"ffmpeg-helper":                           false,
	} {
		if got := isFFmpeg(path); got != want {
			t.Errorf("isFFmpeg(%q) = %v, want %v", path, got, want)
		}
	}
}

// The wiring, not just the helper: an FFmpeg child prepared by newCommand
// carries the fontconfig fix, and other programs inherit untouched. On a
// machine with no system fonts.conf (or Windows) the fix is a no-op, so the
// assertion is that the child's env equals ffmpegEnvironment's verdict.
func TestNewCommandFontconfigOnlyForFFmpeg(t *testing.T) {
	t.Setenv("FONTCONFIG_PATH", "")
	ffmpegCmd := newCommand(context.Background(), "/somewhere/bin/ffmpeg", "-version")
	want := fontconfigEntries(ffmpegEnvironment(os.Environ()))
	if got := fontconfigEntries(ffmpegCmd.Env); !slices.Equal(got, want) {
		t.Fatalf("ffmpeg child fontconfig = %v, want %v", got, want)
	}
	nodeCmd := newCommand(context.Background(), "/somewhere/bin/node", "--version")
	if nodeCmd.Env != nil {
		t.Fatalf("node child env = %v, want nil (inherit untouched)", nodeCmd.Env)
	}
}
