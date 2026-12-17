package toolbox

import (
	"os"
	"path"
	"runtime"
	"strings"
)

// The pinned FFmpeg facet installs on Linux and macOS is the Riedl build,
// compiled --enable-fontconfig --enable-libass under a build prefix
// (/home/ffmpegBuild/out) that does not exist on the machine running it.
// Fontconfig therefore looks for its configuration under that prefix, finds
// none, libass finds no fonts, and burned captions render fallback-tiny
// (facet#153: ink height 10px at font_size 40). Pointing FONTCONFIG_PATH at
// the system fontconfig directory fixes it; CI proved that with a job-level
// env var, and facet now sets it for its own FFmpeg children instead.
//
// A FONTCONFIG_PATH or FONTCONFIG_FILE the person already set is theirs and
// is never overridden. Windows gets the Gyan build, which does not have the
// baked-prefix problem, and has no system fontconfig directory to point at.

// fontconfigCandidates names the directories that may hold the system
// fonts.conf, most standard first. macOS ships no fontconfig of its own, so
// the package-manager locations are checked too; a candidate only counts
// when a fonts.conf actually exists in it, so a machine without fontconfig
// is left exactly as it was.
func fontconfigCandidates(goos string) []string {
	switch goos {
	case "linux":
		return []string{"/etc/fonts"}
	case "darwin":
		return []string{"/etc/fonts", "/opt/homebrew/etc/fonts", "/usr/local/etc/fonts", "/opt/local/etc/fonts"}
	default:
		return nil
	}
}

// withFontconfigPath returns env with FONTCONFIG_PATH set to the first
// candidate directory holding a fonts.conf, unless env already configures
// fontconfig (a non-empty FONTCONFIG_PATH or FONTCONFIG_FILE) or no
// candidate exists, in which case env is returned unchanged. An empty
// FONTCONFIG_PATH= entry counts as unset and is replaced, not duplicated:
// exec keeps the last duplicate on Unix but the first on some platforms, so
// the result carries exactly one entry.
func withFontconfigPath(env []string, goos string, exists func(string) bool) []string {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "FONTCONFIG_PATH="); ok && value != "" {
			return env
		}
		if value, ok := strings.CutPrefix(entry, "FONTCONFIG_FILE="); ok && value != "" {
			return env
		}
	}
	dir := ""
	for _, candidate := range fontconfigCandidates(goos) {
		// path.Join, not filepath.Join: candidates are Unix paths (only
		// linux/darwin have any), so the join must use forward slashes
		// whatever host this runs or is tested on — filepath.Join on
		// Windows would rewrite them with backslashes.
		if exists(path.Join(candidate, "fonts.conf")) {
			dir = candidate
			break
		}
	}
	if dir == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, "FONTCONFIG_PATH=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "FONTCONFIG_PATH="+dir)
}

// ffmpegEnvironment is withFontconfigPath against this machine.
func ffmpegEnvironment(env []string) []string {
	return withFontconfigPath(env, runtime.GOOS, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular()
	})
}

// isFFmpeg reports whether path names the FFmpeg binary, so only its
// children get the fontconfig environment; node, piper and the rest inherit
// the person's environment untouched.
func isFFmpeg(path string) bool {
	// Split on both separators so a Windows path is recognised even when
	// this runs (or is tested) on Unix.
	name := strings.ToLower(path)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return name == "ffmpeg" || name == "ffmpeg.exe"
}
