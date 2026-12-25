package scene3d

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Portable replay package tests (facet #130). The committed fixture is the
// exact package shipped in facet-recipes examples/portable-replay: a
// procedural hero motion bake plus a procedural known box, with no private
// media. Controls mutate one manifest, scene or asset byte at a time and
// require the named refusal field before any replay proceeds.

func portableFixtureDir() string {
	return filepath.Join("..", "..", "fixtures", "portable-replay")
}

func copyPortableFixture(t *testing.T) string {
	t.Helper()
	src := portableFixtureDir()
	dst := t.TempDir()
	for _, name := range []string{"package.json", "scene3d.json", "assets/motion.glb", "assets/prop.glb"} {
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		full := filepath.Join(dst, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func editPortableManifest(t *testing.T, dir string, edit func(map[string]any)) {
	t.Helper()
	path := filepath.Join(dir, "package.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	edit(manifest)
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantPackageError(t *testing.T, err error, field string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected refusal at %s, got nil", field)
	}
	var named *Error
	if !errors.As(err, &named) {
		t.Fatalf("refusal is not a *scene3d.Error: %v", err)
	}
	if named.Field != field {
		t.Fatalf("refusal field = %q, want %q (%v)", named.Field, field, err)
	}
}

func TestReplayPackageVerifiesPortableFixture(t *testing.T) {
	replay, err := ReplayPackage(filepath.Join(portableFixtureDir(), "package.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Scene.Verified || !replay.Scene.PlaybackReady {
		t.Fatalf("scene verified=%v playback_ready=%v", replay.Scene.Verified, replay.Scene.PlaybackReady)
	}
	if replay.Package.ID != "portable-replay-fixture" || replay.Package.Version != PackageVersion {
		t.Fatalf("package = %s %s", replay.Package.ID, replay.Package.Version)
	}
	if len(replay.Poses) != 5 {
		t.Fatalf("poses = %d, want 5", len(replay.Poses))
	}
	for i, p := range replay.Poses {
		if !p.Deterministic {
			t.Errorf("pose %d not deterministic", i)
		}
		if p.ErrorM > replay.Package.Expectations.Poses[i].ToleranceM {
			t.Errorf("pose %d error %.9f exceeds tolerance", i, p.ErrorM)
		}
	}
	if replay.Contact.AssetID != "motion" || !replay.Contact.Deterministic {
		t.Fatalf("contact identity = %+v", replay.Contact)
	}
	c := replay.Contact.Report
	if !c.Clean() || c.SupportSamples != 21 || c.ImpactFrame != 20 {
		t.Fatalf("contact report = %+v", c)
	}
	if c.SupportMaxDrift <= 0 || c.SupportMaxDrift > 0.013 {
		t.Fatalf("support drift %.9f outside declared tolerance", c.SupportMaxDrift)
	}
	if len(replay.Props) != 1 || !replay.Props[0].Deterministic || replay.Props[0].Report.Name != "known-box" {
		t.Fatalf("props = %+v", replay.Props)
	}
	if replay.Props[0].Report.Triangles != 12 || replay.Props[0].Report.Vertices != 24 {
		t.Fatalf("prop report = %+v", replay.Props[0].Report)
	}
	// A second independent replay proves the package result is a pure
	// function of the bytes: same poses, contact and prop measurements.
	again, err := ReplayPackage(filepath.Join(portableFixtureDir(), "package.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(replay.Poses, again.Poses) {
		t.Fatal("poses differ between two replays")
	}
	if !reflect.DeepEqual(replay.Contact, again.Contact) {
		t.Fatal("contact differs between two replays")
	}
	if !reflect.DeepEqual(replay.Props, again.Props) {
		t.Fatal("props differ between two replays")
	}
}

func TestReplayPackageAllowsPropWithoutMotionExpectations(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(manifest map[string]any) {
		delete(manifest, "expectations")
		refs := manifest["references"].([]any)
		kept := refs[:0]
		for _, ref := range refs {
			if ref.(map[string]any)["kind"] != "clip" {
				kept = append(kept, ref)
			}
		}
		manifest["references"] = kept
	})
	replay, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Scene.Verified || !replay.Scene.PlaybackReady {
		t.Fatal("the replay still has to verify and be ready for playback")
	}
	if len(replay.Poses) != 0 || replay.Contact != nil || len(replay.Props) != 0 {
		t.Fatal("replay measured assertions the package did not request")
	}
}

func TestReplayPackageRefusesCorruptAsset(t *testing.T) {
	dir := copyPortableFixture(t)
	path := filepath.Join(dir, "assets", "motion.glb")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body[len(body)/2] ^= 0xff
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "assets[0].sha256")
	if !strings.Contains(err.Error(), "digest mismatch for asset \"motion\"") {
		t.Fatalf("refusal does not name the corrupted asset: %v", err)
	}
}

func TestReplayPackageRefusesMissingAsset(t *testing.T) {
	dir := copyPortableFixture(t)
	if err := os.Remove(filepath.Join(dir, "assets", "prop.glb")); err != nil {
		t.Fatal(err)
	}
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	if err == nil {
		t.Fatal("missing asset accepted")
	}
	var named *Error
	if !errors.As(err, &named) || named.Field != "assets[1].path" {
		t.Fatalf("missing asset refusal = %v, want assets[1].path", err)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable in this environment: %v", err)
	}
}

func requireNoDigestLeak(t *testing.T, err error, digest string) {
	t.Helper()
	if strings.Contains(err.Error(), digest) {
		t.Fatalf("refusal leaked outside-file digest %s: %v", digest, err)
	}
	if strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("symlink escape was hashed instead of refused before hashing: %v", err)
	}
}

func TestReplayPackageRefusesSymlinkEscapesBeforeHashing(t *testing.T) {
	t.Run("package manifest symlink", func(t *testing.T) {
		dir := copyPortableFixture(t)
		outside := filepath.Join(t.TempDir(), "package.json")
		data, err := os.ReadFile(filepath.Join(dir, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outside, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "package.json")); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, filepath.Join(dir, "package.json"))
		_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
		wantPackageError(t, err, "package_path")
		if !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("refusal does not name the escape: %v", err)
		}
	})

	t.Run("scene record symlink", func(t *testing.T) {
		dir := copyPortableFixture(t)
		outside := filepath.Join(t.TempDir(), "outside-scene.json")
		body := []byte("synthetic outside-root scene bytes\n")
		if err := os.WriteFile(outside, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "scene3d.json")); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, filepath.Join(dir, "scene3d.json"))
		_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
		wantPackageError(t, err, "scene_path")
		requireNoDigestLeak(t, err, digestBytes(body))
	})

	t.Run("asset file symlink", func(t *testing.T) {
		dir := copyPortableFixture(t)
		outside := filepath.Join(t.TempDir(), "outside-motion.glb")
		body := []byte("synthetic outside-root asset bytes\n")
		if err := os.WriteFile(outside, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "assets", "motion.glb")); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, filepath.Join(dir, "assets", "motion.glb"))
		_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
		wantPackageError(t, err, "assets[0].path")
		requireNoDigestLeak(t, err, digestBytes(body))
	})

	t.Run("nested asset directory symlink", func(t *testing.T) {
		dir := copyPortableFixture(t)
		outsideDir := t.TempDir()
		motion := []byte("synthetic outside-root directory asset\n")
		if err := os.WriteFile(filepath.Join(outsideDir, "motion.glb"), motion, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(dir, "assets")); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outsideDir, filepath.Join(dir, "assets"))
		_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
		wantPackageError(t, err, "assets[0].path")
		requireNoDigestLeak(t, err, digestBytes(motion))
	})

	t.Run("nested tool receipt input symlink", func(t *testing.T) {
		dir := copyPortableFixture(t)
		outsideDir := t.TempDir()
		body := []byte("synthetic outside-root receipt input\n")
		if err := os.WriteFile(filepath.Join(outsideDir, "input.bin"), body, 0o644); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outsideDir, filepath.Join(dir, "receipts"))
		editPortableManifest(t, dir, func(m map[string]any) {
			in := m["tool_receipts"].([]any)[0].(map[string]any)["inputs"].([]any)[0].(map[string]any)
			in["path"] = "receipts/input.bin"
			in["sha256"] = strings.Repeat("f", 64)
		})
		_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
		wantPackageError(t, err, "tool_receipts[0].inputs[0].path")
		requireNoDigestLeak(t, err, digestBytes(body))
	})

	t.Run("tool receipt output symlink", func(t *testing.T) {
		dir := copyPortableFixture(t)
		outside := filepath.Join(t.TempDir(), "outside-receipt-output.json")
		body := []byte("synthetic outside-root receipt output\n")
		if err := os.WriteFile(outside, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "receipts"), 0o755); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, filepath.Join(dir, "receipts", "output.json"))
		editPortableManifest(t, dir, func(m map[string]any) {
			out := m["tool_receipts"].([]any)[0].(map[string]any)["outputs"].([]any)[0].(map[string]any)
			out["path"] = "receipts/output.json"
			out["sha256"] = strings.Repeat("e", 64)
		})
		_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
		wantPackageError(t, err, "tool_receipts[0].outputs[0].path")
		requireNoDigestLeak(t, err, digestBytes(body))
	})
}

func TestReplayPackageRefusesSizeMismatch(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		m["assets"].([]any)[0].(map[string]any)["size_bytes"] = 1
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "assets[0].size_bytes")
}

func TestReplayPackageRefusesSceneDigestAndSceneByteTamper(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		m["scene_sha256"] = strings.Repeat("0", 64)
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "scene_sha256")

	dir = copyPortableFixture(t)
	scenePath := filepath.Join(dir, "scene3d.json")
	body, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scenePath, append(body, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "scene_sha256")
}

func TestReplayPackageRefusesManifestSceneDisagreement(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		m["assets"].([]any)[0].(map[string]any)["sha256"] = strings.Repeat("a", 64)
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "assets[0].sha256")
}

func TestParsePackageStrictShapeRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(map[string]any)
		field string
	}{
		{"unknown field", func(m map[string]any) { m["surprise"] = true }, "$"},
		{"unknown version", func(m map[string]any) { m["version"] = "2.0" }, "version"},
		{"missing id", func(m map[string]any) { delete(m, "id") }, "id"},
		{"duplicate asset id", func(m map[string]any) {
			a := m["assets"].([]any)
			dup := map[string]any{}
			for k, v := range a[0].(map[string]any) {
				dup[k] = v
			}
			dup["path"] = "assets/other.glb"
			m["assets"] = append(a, dup)
		}, "assets[2].id"},
		{"non-glb asset", func(m map[string]any) {
			m["assets"].([]any)[0].(map[string]any)["path"] = "assets/motion.gltf"
		}, "assets[0].path"},
		{"escaping asset path", func(m map[string]any) {
			m["assets"].([]any)[0].(map[string]any)["path"] = "../motion.glb"
		}, "assets[0].path"},
		{"missing attribution source", func(m map[string]any) {
			a := m["attribution"].(map[string]any)
			a["sources"] = a["sources"].([]any)[:1]
		}, "attribution.sources[1]"},
		{"attribution license disagrees", func(m map[string]any) {
			m["attribution"].(map[string]any)["sources"].([]any)[0].(map[string]any)["license"] = "MIT"
		}, "attribution.sources[0].license"},
		{"no receipts", func(m map[string]any) { m["tool_receipts"] = []any{} }, "tool_receipts"},
		{"missing clip reference", func(m map[string]any) {
			m["references"].([]any)[1].(map[string]any)["ref"] = "missing-clip"
		}, ""},
		{"computed references not shape", func(m map[string]any) {
			m["references"].([]any)[2].(map[string]any)["kind"] = "other"
		}, "references[2].kind"},
		{"missing player reference", func(m map[string]any) {
			m["references"] = m["references"].([]any)[1:]
		}, "references"},
		{"pose tolerance zero", func(m map[string]any) {
			m["expectations"].(map[string]any)["poses"].([]any)[0].(map[string]any)["tolerance_m"] = 0
		}, "expectations.poses[0].tolerance_m"},
		{"contact nonpositive fps", func(m map[string]any) {
			m["expectations"].(map[string]any)["contact"].(map[string]any)["fps"] = 0
		}, "expectations.contact.fps"},
		{"negative prop vertices", func(m map[string]any) {
			m["expectations"].(map[string]any)["props"].([]any)[0].(map[string]any)["vertices"] = -1
		}, "expectations.props[0].vertices"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyPortableFixture(t)
			editPortableManifest(t, dir, tc.edit)
			_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
			if tc.field == "" {
				if err == nil {
					t.Fatal("invalid reference accepted")
				}
				return
			}
			wantPackageError(t, err, tc.field)
		})
	}
}

func TestReplayPackageRefusesUnresolvedReferences(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		m["references"].([]any)[1].(map[string]any)["ref"] = "missing-clip"
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "references[1].ref")

	dir = copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		m["references"].([]any)[2].(map[string]any)["ref"] = "missing-prop"
	})
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "references[2].ref")
}

func TestReplayPackageRefusesReceiptDigestMismatch(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		receipts := m["tool_receipts"].([]any)
		receipts[0].(map[string]any)["outputs"].([]any)[0].(map[string]any)["sha256"] = strings.Repeat("b", 64)
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "tool_receipts[0].outputs[0].sha256")
}

func TestReplayPackageRefusesPoseContactAndPropMismatch(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		pose := m["expectations"].(map[string]any)["poses"].([]any)[0].(map[string]any)
		pose["position"] = []any{0.0, 0.0, 0.0}
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "expectations.poses[0].position")

	dir = copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		contact := m["expectations"].(map[string]any)["contact"].(map[string]any)
		contact["tolerance"] = 0.0001
	})
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "expectations.contact")

	dir = copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		prop := m["expectations"].(map[string]any)["props"].([]any)[0].(map[string]any)
		prop["triangles"] = 13
	})
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "expectations.props[0].triangles")

	dir = copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		prop := m["expectations"].(map[string]any)["props"].([]any)[0].(map[string]any)
		prop["volume"] = 2.0
	})
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "expectations.props[0].volume")
}

func TestReplayPackageRefusesPoseOutsideTakeAndMissingJoint(t *testing.T) {
	dir := copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		pose := m["expectations"].(map[string]any)["poses"].([]any)[0].(map[string]any)
		pose["frame"] = 1000
	})
	_, err := ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "expectations.poses[0].frame")

	dir = copyPortableFixture(t)
	editPortableManifest(t, dir, func(m map[string]any) {
		pose := m["expectations"].(map[string]any)["poses"].([]any)[0].(map[string]any)
		pose["joint"] = "missing_joint"
	})
	_, err = ReplayPackage(filepath.Join(dir, "package.json"), "")
	wantPackageError(t, err, "expectations.poses[0].joint")
}
