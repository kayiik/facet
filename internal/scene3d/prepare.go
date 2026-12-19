package scene3d

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// parseDraft decodes a scene3d draft without validating it. A draft is
// a scene record whose asset digests may be empty or stale: filling
// them from the actual asset bytes is preparation's job, so the
// digest-format and cross-reference checks Parse performs must not
// run first. Unknown fields and unknown versions are still rejected
// (versions surface at Validate, fields at decode).
func parseDraft(data []byte) (*Scene, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var s Scene
	if err := dec.Decode(&s); err != nil {
		return nil, fail("$", "invalid scene3d draft: %v", err)
	}
	return &s, nil
}

// PrepareProject turns a scene3d draft plus the project's raw asset
// files into the declared scene record the player consumes — the
// scene-preparation step #127 recorded as missing. Until now the only
// ways to produce a valid record were hand-writing it (including
// computing every asset's SHA-256 by hand) or a fixture-specific
// generator script.
//
// Preparation is deliberately narrow:
//   - Every declared asset's digest is derived from its actual
//     project bytes. A digest written in the draft is never trusted:
//     empty and stale digests are both replaced. (Verification of a
//     finished record stays scene3d_inspect's claim, not this one's.)
//   - The completed record must pass the full byte-aware validation
//     (Scene.Validate with the asset bytes) and the same playback
//     inspection InspectProject performs: a clip whose selected take
//     is missing, whose asset has no animations, or whose source
//     interval overruns the take refuses preparation, before any
//     rendering — and no output file is left behind on a refusal.
//   - Takes are never guessed or auto-selected, choreography is not
//     authored, and contacts are not solved: the draft's declarations
//     are the author's, preparation only completes and proves them.
//
// The prepared record is written to outPath (the draft path itself
// when outPath is empty, i.e. in-place preparation) via a temporary
// file in the same directory, so a refused preparation never leaves a
// half-written or invalid record at outPath. The returned Report is
// InspectProject's report on the written record.
func PrepareProject(draftPath, projectDir, outPath string) (*Report, string, error) {
	data, err := os.ReadFile(draftPath)
	if err != nil {
		return nil, "", fail("draft_path", "cannot read scene draft: %v", err)
	}
	scene, err := parseDraft(data)
	if err != nil {
		return nil, "", err
	}
	if projectDir == "" {
		projectDir = "."
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, "", fail("project_dir", "cannot resolve project dir: %v", err)
	}
	assetBytes := make(map[string][]byte, len(scene.Assets))
	for i, a := range scene.Assets {
		if err := checkPath(fmt.Sprintf("assets[%d].path", i), a.Path); err != nil {
			return nil, "", err
		}
		full := filepath.Join(root, filepath.FromSlash(a.Path))
		if rel, err := filepath.Rel(root, full); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, "", fail(fmt.Sprintf("assets[%d].path", i), "path %q escapes the project", a.Path)
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, "", fail(fmt.Sprintf("assets[%d].path", i), "cannot read asset %q bytes: %v", a.ID, err)
		}
		assetBytes[a.ID] = b
		sum := sha256.Sum256(b)
		scene.Assets[i].SHA256 = hex.EncodeToString(sum[:])
	}
	if err := scene.Validate(assetBytes); err != nil {
		return nil, "", err
	}
	if outPath == "" {
		outPath = draftPath
	}
	outAbs, err := filepath.Abs(outPath)
	if err != nil {
		return nil, "", fail("out_path", "cannot resolve output path: %v", err)
	}
	prepared, err := json.MarshalIndent(scene, "", "  ")
	if err != nil {
		return nil, "", fail("out_path", "cannot render prepared scene: %v", err)
	}
	prepared = append(prepared, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(outAbs), ".scene3d-prepare-*")
	if err != nil {
		return nil, "", fail("out_path", "cannot create temporary output: %v", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(prepared); err != nil {
		tmp.Close()
		return nil, "", fail("out_path", "cannot write prepared scene: %v", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, "", fail("out_path", "cannot write prepared scene: %v", err)
	}
	// Prove the written record through the same installed inspection
	// route playback trusts, before it lands at outPath.
	report, err := InspectProject(tmpName, projectDir)
	if err != nil {
		return nil, "", err
	}
	if err := os.Rename(tmpName, outAbs); err != nil {
		return nil, "", fail("out_path", "cannot install prepared scene at %q: %v", outPath, err)
	}
	return report, outPath, nil
}
