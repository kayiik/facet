//go:build unix

package components

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func testComponentDir(t *testing.T) string {
	t.Helper()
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
	return dir
}

// A Docker/overlayfs lower-layer directory refuses rename with EXDEV; removal
// must still delete the receipt-gated component and finish uninstall.
func TestRemoveFallsBackToInPlaceDeleteOnCrossDeviceRename(t *testing.T) {
	dir := testComponentDir(t)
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

// Only EXDEV means the directory is still in a lower layer and safe to
// delete in place. Permission or busy failures must keep the component intact
// and return the error.
func TestRemoveKeepsComponentOnNonCrossDeviceRenameFailure(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EACCES, syscall.EBUSY} {
		errno := errno
		t.Run(errno.Error(), func(t *testing.T) {
			dir := testComponentDir(t)
			saved := renameComponentDir
			renameComponentDir = func(from, to string) error {
				if from == dir {
					return &os.LinkError{Op: "rename", Old: from, New: to, Err: errno}
				}
				return saved(from, to)
			}
			t.Cleanup(func() { renameComponentDir = saved })

			err := Remove([]string{"browser"}, Options{})
			if err == nil || !errors.Is(err, errno) {
				t.Fatalf("remove on %s rename: error = %v, want wrapping %v", errno, err, errno)
			}
			if _, err := os.Stat(filepath.Join(dir, "chrome-headless-shell")); err != nil {
				t.Fatalf("remove deleted the component after %s rename: %v", errno, err)
			}
			if _, err := os.Stat(dir + ".removing"); !os.IsNotExist(err) {
				t.Fatalf("remove left %s.removing after %s rename: %v", dir, errno, err)
			}
		})
	}
}
