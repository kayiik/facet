package toolbox

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// An empty library says where tracks come from instead of returning a
// silent empty result an agent cannot act on.
func TestMusicLibraryEmptyCarriesGuidance(t *testing.T) {
	for _, dir := range []string{filepath.Join(t.TempDir(), "missing"), t.TempDir()} {
		request, _ := json.Marshal(map[string]any{"library_dir": dir})
		result, warnings, err := doMusicLibrary("run", request)
		if err != nil {
			t.Fatal(err)
		}
		got := result.(map[string]any)
		guidance, _ := got["guidance"].(string)
		if got["track_count"] != 0 || !strings.Contains(guidance, "MUSIC_LIBRARY_DIR") {
			t.Fatalf("empty library %s reported %#v, want guidance", dir, got)
		}
		if len(warnings) == 0 {
			t.Fatalf("empty library %s carried no warning", dir)
		}
		assertResultConforms(t, "music_library", result)
	}
}
