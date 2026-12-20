//go:build unix

package components

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A Docker/overlayfs lower-layer directory refuses rename with EXDEV; removal
// must still delete the receipt-gated component and finish uninstall.
func TestRemoveFallsBackToInPlaceDeleteOnCrossDeviceRename(t *testing.T) {
	root := fakeRuntime(t)
	dir := filepath.Join(root, "dependencies", "browser")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "chrome-headless-shell"), []byte("browser"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeReceipt(dir, receipt{Component: "browser", Version: "test", Platform: platform}); err != nil {
		t.Fatal(err)
	}
	saved := renameComponentDir
	renameComponentDir = func(from, to string) error {
		if from == dir {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EXDEV}
		}
		return saved(from, to)
	}
	t.Cleanup(func() { renameComponentDir = saved })

	if err := Remove([]string{"browser"}, Options{}); err != nil {
		t.Fatalf("remove on EXDEV rename: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("remove left %s: %v", dir, err)
	}
	if _, err := os.Stat(dir + ".removing"); !os.IsNotExist(err) {
		t.Fatalf("remove left %s.removing: %v", dir, err)
	}
}
