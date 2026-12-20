package scene3d

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/kayiik/facet/internal/props"
)

// Portable replay packages (facet #130).
//
// A package is one strict JSON manifest (package.json) beside the baked
// scene record and its self-contained GLB assets. The manifest repeats the
// digests so a consumer can refuse a corrupted asset before parsing the
// scene or starting any renderer, and carries the attribution, tool
// receipts and reusable references that make the package inspectable
// without the authoring tools. Verification and replay are pure functions
// of the package bytes; staging a copy of the native player recipe for a
// render happens only after every check below has passed.
const PackageVersion = "1.0"

type Package struct {
	Version      string               `json:"version"`
	ID           string               `json:"id"`
	ScenePath    string               `json:"scene_path"`
	SceneSHA256  string               `json:"scene_sha256"`
	Assets       []PackageAsset       `json:"assets"`
	Attribution  PackageAttribution   `json:"attribution"`
	ToolReceipts []PackageToolReceipt `json:"tool_receipts"`
	References   []PackageReference   `json:"references"`
	Expectations PackageExpectations  `json:"expectations"`
}

// PackageAsset is the manifest's byte-level record for one baked asset.
// Rights and attribution travel with the bytes, not in a side document
// that can fall out of sync with the package.
type PackageAsset struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Path        string `json:"path"`
	SHA256      string `json:"sha256"`
	SizeBytes   int    `json:"size_bytes"`
	License     string `json:"license"`
	Attribution string `json:"attribution"`
}

type PackageAttribution struct {
	License string                     `json:"license"`
	Creator string                     `json:"creator"`
	Sources []PackageAttributionSource `json:"sources"`
}

type PackageAttributionSource struct {
	AssetID string `json:"asset_id"`
	Work    string `json:"work"`
	Origin  string `json:"origin"`
	License string `json:"license"`
}

type PackageFileDigest struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// PackageToolReceipt records what a baked step read and wrote. Every
// listed file is present in the package, so each digest can be rechecked
// instead of trusted.
type PackageToolReceipt struct {
	Tool      string              `json:"tool"`
	Version   string              `json:"version"`
	Operation string              `json:"operation"`
	Inputs    []PackageFileDigest `json:"inputs,omitempty"`
	Outputs   []PackageFileDigest `json:"outputs"`
}

// PackageReference is a reusable handle into the package: the native
// player recipe, a scene clip, or a static prop asset. Clip and prop
// references must resolve against the embedded scene record.
type PackageReference struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Version string `json:"version,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

type PackageExpectations struct {
	Poses   []PackagePoseExpectation  `json:"poses"`
	Contact PackageContactExpectation `json:"contact"`
	Props   []PackagePropExpectation  `json:"props"`
}

type PackagePoseExpectation struct {
	AssetID    string  `json:"asset_id"`
	Take       string  `json:"take"`
	FPS        float64 `json:"fps"`
	Frame      int     `json:"frame"`
	Joint      string  `json:"joint"`
	Position   Vec3    `json:"position"`
	ToleranceM float64 `json:"tolerance_m"`
}

type PackageContactExpectation struct {
	AssetID           string  `json:"asset_id"`
	Take              string  `json:"take"`
	FPS               float64 `json:"fps"`
	SupportJoint      string  `json:"support_joint"`
	SupportStartFrame int     `json:"support_start_frame"`
	SupportEndFrame   int     `json:"support_end_frame"`
	FootJoint         string  `json:"foot_joint"`
	BallJoint         string  `json:"ball_joint"`
	FootRadius        float64 `json:"foot_radius"`
	BallRadius        float64 `json:"ball_radius"`
	ImpactFrame       int     `json:"impact_frame"`
	Tolerance         float64 `json:"tolerance"`
}

type PackagePropExpectation struct {
	AssetID          string  `json:"asset_id"`
	Name             string  `json:"name"`
	Skinned          bool    `json:"skinned"`
	Deforming        bool    `json:"deforming"`
	Vertices         int     `json:"vertices"`
	TopologyVertices int     `json:"topology_vertices"`
	RenderVertices   int     `json:"render_vertices"`
	Corners          int     `json:"corners"`
	Triangles        int     `json:"triangles"`
	BoundaryEdges    int     `json:"boundary_edges"`
	SeamCorners      int     `json:"seam_corners"`
	Volume           float64 `json:"volume"`
	VolumeTolerance  float64 `json:"volume_tolerance"`
}

// PackagePoseReport is one replayed pose and the tolerance check against
// the manifest's expectation. Deterministic is true when a second replay
// in reverse order produced the exact same sampled transform.
type PackagePoseReport struct {
	AssetID       string  `json:"asset_id"`
	Take          string  `json:"take"`
	FPS           float64 `json:"fps"`
	Frame         int     `json:"frame"`
	Joint         string  `json:"joint"`
	Position      Vec3    `json:"position"`
	Expected      Vec3    `json:"expected_position"`
	ErrorM        float64 `json:"error_m"`
	Deterministic bool    `json:"deterministic"`
	rotation      Quat
}

type PackagePropReport struct {
	AssetID       string       `json:"asset_id"`
	Report        props.Report `json:"report"`
	Deterministic bool         `json:"deterministic"`
}

type PackageContactReport struct {
	Report        *ContactReport `json:"report"`
	AssetID       string         `json:"asset_id"`
	Deterministic bool           `json:"deterministic"`
}

// PackageReplay is the verified package and its replay evidence. Bytes
// are retained so staging writes exactly the bytes whose digests were
// verified, never a second read that could have changed.
type PackageReplay struct {
	Package      *Package
	ManifestPath string
	ProjectDir   string
	ScenePath    string
	Scene        *Report
	Poses        []PackagePoseReport
	Contact      PackageContactReport
	Props        []PackagePropReport
	PackageBytes []byte
	SceneBytes   []byte
	AssetBytes   map[string][]byte
}

var packageAssetKinds = map[string]bool{
	"mesh": true, "rig": true, "animation": true, "texture": true,
	"material": true, "audio": true, "environment": true,
}

// ParsePackage strict-decodes one package manifest and validates its
// shape without touching the filesystem. Unknown fields and versions are
// refused; everything that names bytes is checked again with those bytes
// by ReplayPackage.
func ParsePackage(data []byte) (*Package, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Package
	if err := dec.Decode(&p); err != nil {
		return nil, fail("$", "invalid portable package manifest: %v", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fail("$", "invalid portable package manifest: trailing content after the manifest object")
	}
	if err := validatePackageShape(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

func finiteVec3(v Vec3) bool {
	for _, c := range v {
		if math.IsNaN(c) || math.IsInf(c, 0) {
			return false
		}
	}
	return true
}

func validPackageFileRef(field string, r PackageFileDigest) error {
	if err := checkPath(field+".path", r.Path); err != nil {
		return err
	}
	if !digestRe.MatchString(r.SHA256) {
		return fail(field+".sha256", "broken digest %q, want 64 lowercase hex", r.SHA256)
	}
	return nil
}

func validatePackageShape(p *Package) error {
	if p.Version != PackageVersion {
		return fail("version", "unknown portable package version %q, want %q", p.Version, PackageVersion)
	}
	if p.ID == "" {
		return fail("id", "is required")
	}
	if err := checkPath("scene_path", p.ScenePath); err != nil {
		return err
	}
	if !digestRe.MatchString(p.SceneSHA256) {
		return fail("scene_sha256", "broken digest %q, want 64 lowercase hex", p.SceneSHA256)
	}
	if len(p.Assets) == 0 {
		return fail("assets", "at least one asset is required")
	}
	assets := map[string]PackageAsset{}
	assetPaths := map[string]bool{}
	for i, a := range p.Assets {
		f := fmt.Sprintf("assets[%d]", i)
		if a.ID == "" {
			return fail(f+".id", "is required")
		}
		if _, dup := assets[a.ID]; dup {
			return fail(f+".id", "duplicate asset id %q", a.ID)
		}
		if !packageAssetKinds[a.Kind] {
			return fail(f+".kind", "unknown asset kind %q", a.Kind)
		}
		if err := checkPath(f+".path", a.Path); err != nil {
			return err
		}
		if assetPaths[a.Path] {
			return fail(f+".path", "duplicate asset path %q", a.Path)
		}
		assetPaths[a.Path] = true
		if !strings.EqualFold(filepath.Ext(a.Path), ".glb") {
			return fail(f+".path", "asset path %q must name a self-contained .glb", a.Path)
		}
		if !digestRe.MatchString(a.SHA256) {
			return fail(f+".sha256", "broken digest %q, want 64 lowercase hex", a.SHA256)
		}
		if a.SizeBytes < 0 {
			return fail(f+".size_bytes", "must be >= 0, got %d", a.SizeBytes)
		}
		if strings.TrimSpace(a.License) == "" {
			return fail(f+".license", "is required")
		}
		if strings.TrimSpace(a.Attribution) == "" {
			return fail(f+".attribution", "is required")
		}
		assets[a.ID] = a
	}

	if strings.TrimSpace(p.Attribution.License) == "" {
		return fail("attribution.license", "is required")
	}
	if strings.TrimSpace(p.Attribution.Creator) == "" {
		return fail("attribution.creator", "is required")
	}
	if len(p.Attribution.Sources) == 0 {
		return fail("attribution.sources", "at least one source is required")
	}
	sources := map[string]bool{}
	for i, s := range p.Attribution.Sources {
		f := fmt.Sprintf("attribution.sources[%d]", i)
		if s.AssetID == "" {
			return fail(f+".asset_id", "is required")
		}
		a, ok := assets[s.AssetID]
		if !ok {
			return fail(f+".asset_id", "missing asset %q", s.AssetID)
		}
		if sources[s.AssetID] {
			return fail(f+".asset_id", "duplicate attribution source for asset %q", s.AssetID)
		}
		sources[s.AssetID] = true
		if strings.TrimSpace(s.Work) == "" {
			return fail(f+".work", "is required")
		}
		if strings.TrimSpace(s.Origin) == "" {
			return fail(f+".origin", "is required")
		}
		if strings.TrimSpace(s.License) == "" {
			return fail(f+".license", "is required")
		}
		if s.License != a.License {
			return fail(f+".license", "source license %q disagrees with asset license %q", s.License, a.License)
		}
	}
	for i, a := range p.Assets {
		if !sources[a.ID] {
			return fail(fmt.Sprintf("attribution.sources[%d]", len(p.Attribution.Sources)), "no attribution source for asset %q (assets[%d])", a.ID, i)
		}
	}

	if len(p.ToolReceipts) == 0 {
		return fail("tool_receipts", "at least one tool receipt is required")
	}
	for i, r := range p.ToolReceipts {
		f := fmt.Sprintf("tool_receipts[%d]", i)
		if strings.TrimSpace(r.Tool) == "" {
			return fail(f+".tool", "is required")
		}
		if strings.TrimSpace(r.Version) == "" {
			return fail(f+".version", "is required")
		}
		if strings.TrimSpace(r.Operation) == "" {
			return fail(f+".operation", "is required")
		}
		if len(r.Outputs) == 0 {
			return fail(f+".outputs", "at least one output is required")
		}
		for j, in := range r.Inputs {
			if err := validPackageFileRef(fmt.Sprintf("%s.inputs[%d]", f, j), in); err != nil {
				return err
			}
		}
		for j, out := range r.Outputs {
			if err := validPackageFileRef(fmt.Sprintf("%s.outputs[%d]", f, j), out); err != nil {
				return err
			}
		}
	}

	referenceIDs := map[string]bool{}
	kinds := map[string]int{}
	for i, ref := range p.References {
		f := fmt.Sprintf("references[%d]", i)
		if ref.ID == "" {
			return fail(f+".id", "is required")
		}
		if referenceIDs[ref.ID] {
			return fail(f+".id", "duplicate reference id %q", ref.ID)
		}
		referenceIDs[ref.ID] = true
		if strings.TrimSpace(ref.Ref) == "" {
			return fail(f+".ref", "is required")
		}
		switch ref.Kind {
		case "player":
			if strings.TrimSpace(ref.Version) == "" {
				return fail(f+".version", "player reference %q needs a version", ref.ID)
			}
			if ref.SHA256 != "" && !digestRe.MatchString(ref.SHA256) {
				return fail(f+".sha256", "broken digest %q, want 64 lowercase hex", ref.SHA256)
			}
		case "clip", "prop":
			if ref.Version != "" {
				return fail(f+".version", "only a player reference may declare version")
			}
			if ref.SHA256 != "" {
				return fail(f+".sha256", "only a player reference may pin an archive digest")
			}
		default:
			return fail(f+".kind", "unknown reference kind %q, want player, clip or prop", ref.Kind)
		}
		kinds[ref.Kind]++
	}
	for _, kind := range []string{"player", "clip", "prop"} {
		if kinds[kind] == 0 {
			return fail("references", "at least one %s reference is required", kind)
		}
	}
	if kinds["player"] != 1 {
		return fail("references", "exactly one player reference is required, got %d", kinds["player"])
	}

	if len(p.Expectations.Poses) == 0 {
		return fail("expectations.poses", "at least one deterministic pose expectation is required")
	}
	for i, e := range p.Expectations.Poses {
		f := fmt.Sprintf("expectations.poses[%d]", i)
		if e.AssetID == "" {
			return fail(f+".asset_id", "is required")
		}
		if e.Take == "" {
			return fail(f+".take", "is required")
		}
		if e.FPS <= 0 || math.IsNaN(e.FPS) || math.IsInf(e.FPS, 0) {
			return fail(f+".fps", "must be > 0, got %v", e.FPS)
		}
		if e.Frame < 0 {
			return fail(f+".frame", "must be >= 0, got %d", e.Frame)
		}
		if e.Joint == "" {
			return fail(f+".joint", "is required")
		}
		if !finiteVec3(e.Position) {
			return fail(f+".position", "must be three finite coordinates")
		}
		if e.ToleranceM <= 0 || math.IsNaN(e.ToleranceM) || math.IsInf(e.ToleranceM, 0) {
			return fail(f+".tolerance_m", "must be > 0, got %v", e.ToleranceM)
		}
	}
	c := p.Expectations.Contact
	cf := "expectations.contact"
	if c.AssetID == "" {
		return fail(cf+".asset_id", "is required")
	}
	if c.Take == "" {
		return fail(cf+".take", "is required")
	}
	if c.FPS <= 0 || math.IsNaN(c.FPS) || math.IsInf(c.FPS, 0) {
		return fail(cf+".fps", "must be > 0, got %v", c.FPS)
	}
	if c.SupportJoint == "" {
		return fail(cf+".support_joint", "is required")
	}
	if c.SupportStartFrame < 0 {
		return fail(cf+".support_start_frame", "must be >= 0, got %d", c.SupportStartFrame)
	}
	if c.SupportEndFrame < c.SupportStartFrame {
		return fail(cf+".support_end_frame", "must be >= support_start_frame, got %d", c.SupportEndFrame)
	}
	if c.FootJoint == "" {
		return fail(cf+".foot_joint", "is required")
	}
	if c.BallJoint == "" {
		return fail(cf+".ball_joint", "is required")
	}
	if c.FootRadius < 0 || math.IsNaN(c.FootRadius) || math.IsInf(c.FootRadius, 0) {
		return fail(cf+".foot_radius", "must be >= 0, got %v", c.FootRadius)
	}
	if c.BallRadius < 0 || math.IsNaN(c.BallRadius) || math.IsInf(c.BallRadius, 0) {
		return fail(cf+".ball_radius", "must be >= 0, got %v", c.BallRadius)
	}
	if c.ImpactFrame < 0 {
		return fail(cf+".impact_frame", "must be >= 0, got %d", c.ImpactFrame)
	}
	if c.Tolerance <= 0 || math.IsNaN(c.Tolerance) || math.IsInf(c.Tolerance, 0) {
		return fail(cf+".tolerance", "must be > 0, got %v", c.Tolerance)
	}

	if len(p.Expectations.Props) == 0 {
		return fail("expectations.props", "at least one prop expectation is required")
	}
	for i, e := range p.Expectations.Props {
		f := fmt.Sprintf("expectations.props[%d]", i)
		if e.AssetID == "" {
			return fail(f+".asset_id", "is required")
		}
		if e.Name == "" {
			return fail(f+".name", "is required")
		}
		for _, field := range []struct {
			name  string
			value int
		}{
			{"vertices", e.Vertices}, {"topology_vertices", e.TopologyVertices},
			{"render_vertices", e.RenderVertices}, {"corners", e.Corners},
			{"triangles", e.Triangles}, {"boundary_edges", e.BoundaryEdges},
			{"seam_corners", e.SeamCorners},
		} {
			if field.value < 0 {
				return fail(f+"."+field.name, "must be >= 0, got %d", field.value)
			}
		}
		if math.IsNaN(e.Volume) || math.IsInf(e.Volume, 0) {
			return fail(f+".volume", "must be finite")
		}
		if e.VolumeTolerance < 0 || math.IsNaN(e.VolumeTolerance) || math.IsInf(e.VolumeTolerance, 0) {
			return fail(f+".volume_tolerance", "must be >= 0, got %v", e.VolumeTolerance)
		}
	}
	return nil
}

func rootPathEscapes(err error) bool {
	return err != nil && strings.Contains(err.Error(), "path escapes from parent")
}

// readProjectFile reads one package-relative file through an os.Root
// opened on the package/project directory. os.Root resolves symbolic
// links only when their targets stay inside that root, so a nested
// symlink cannot escape to outside bytes before they are hashed.
func readProjectFile(root *os.Root, rel, field, label string) ([]byte, error) {
	if err := checkPath(field, rel); err != nil {
		return nil, err
	}
	b, err := root.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		if rootPathEscapes(err) {
			return nil, fail(field, "path %q escapes the package directory", rel)
		}
		return nil, fail(field, "cannot read %s %q: %v", label, rel, err)
	}
	return b, nil
}

func digestBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ReplayPackage verifies the manifest, scene record and every asset byte,
// then replays the declared poses, contact measurement and prop
// inspection. It never writes anything. All checks run in a fixed order,
// and each refusal names the exact manifest or expectation field path.
func ReplayPackage(manifestPath, projectDir string) (*PackageReplay, error) {
	manifestAbs, err := filepath.Abs(manifestPath)
	if err != nil {
		return nil, fail("package_path", "cannot resolve manifest path: %v", err)
	}
	// The manifest itself is read through an os.Root on its directory,
	// so a package.json symlink cannot point outside the package.
	manifestRoot, err := os.OpenRoot(filepath.Dir(manifestAbs))
	if err != nil {
		return nil, fail("package_path", "cannot open manifest directory: %v", err)
	}
	defer manifestRoot.Close()
	manifestBytes, err := manifestRoot.ReadFile(filepath.Base(manifestAbs))
	if err != nil {
		if rootPathEscapes(err) {
			return nil, fail("package_path", "manifest %q escapes its package directory", filepath.Base(manifestAbs))
		}
		return nil, fail("package_path", "cannot read manifest: %v", err)
	}
	pkg, err := ParsePackage(manifestBytes)
	if err != nil {
		return nil, err
	}
	if projectDir == "" {
		projectDir = filepath.Dir(manifestAbs)
	}
	rootAbs, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, fail("project_dir", "cannot resolve project directory: %v", err)
	}
	root, err := os.OpenRoot(rootAbs)
	if err != nil {
		return nil, fail("project_dir", "cannot open project directory: %v", err)
	}
	defer root.Close()

	sceneAbs := filepath.Join(rootAbs, filepath.FromSlash(pkg.ScenePath))
	sceneBytes, err := readProjectFile(root, pkg.ScenePath, "scene_path", "scene record")
	if err != nil {
		return nil, err
	}
	if got := digestBytes(sceneBytes); got != pkg.SceneSHA256 {
		return nil, fail("scene_sha256", "digest mismatch for scene %q: manifest declares %s, bytes are %s", pkg.ScenePath, pkg.SceneSHA256, got)
	}
	scene, err := Parse(sceneBytes)
	if err != nil {
		return nil, err
	}

	// The manifest and scene record are two views of the same baked data.
	// Disagreement is a refusal at the manifest asset field, before any
	// bytes are trusted for replay.
	if len(pkg.Assets) != len(scene.Assets) {
		return nil, fail("assets", "manifest lists %d assets, scene record declares %d", len(pkg.Assets), len(scene.Assets))
	}
	for i, a := range pkg.Assets {
		s := scene.Assets[i]
		f := fmt.Sprintf("assets[%d]", i)
		if a.ID != s.ID {
			return nil, fail(f+".id", "manifest asset id %q disagrees with scene asset id %q", a.ID, s.ID)
		}
		if a.Kind != s.Kind {
			return nil, fail(f+".kind", "manifest asset kind %q disagrees with scene asset kind %q", a.Kind, s.Kind)
		}
		if a.Path != s.Path {
			return nil, fail(f+".path", "manifest asset path %q disagrees with scene asset path %q", a.Path, s.Path)
		}
		if a.SHA256 != s.SHA256 {
			return nil, fail(f+".sha256", "manifest asset digest %q disagrees with scene asset digest %q", a.SHA256, s.SHA256)
		}
	}

	assetBytes := make(map[string][]byte, len(pkg.Assets))
	for i, a := range pkg.Assets {
		b, err := readProjectFile(root, a.Path, fmt.Sprintf("assets[%d].path", i), "asset")
		if err != nil {
			return nil, err
		}
		if got := digestBytes(b); got != a.SHA256 {
			return nil, fail(fmt.Sprintf("assets[%d].sha256", i),
				"digest mismatch for asset %q (%s): manifest declares %s, bytes are %s", a.ID, a.Path, a.SHA256, got)
		}
		if len(b) != a.SizeBytes {
			return nil, fail(fmt.Sprintf("assets[%d].size_bytes", i),
				"size mismatch for asset %q (%s): manifest declares %d bytes, bytes are %d", a.ID, a.Path, a.SizeBytes, len(b))
		}
		assetBytes[a.ID] = b
	}
	if err := scene.Validate(assetBytes); err != nil {
		return nil, err
	}

	// Recheck receipt inputs and outputs against package bytes.
	for i, r := range pkg.ToolReceipts {
		check := func(list []PackageFileDigest, role string) error {
			for j, item := range list {
				f := fmt.Sprintf("tool_receipts[%d].%s[%d]", i, role, j)
				b, err := readProjectFile(root, item.Path, f+".path", "receipt "+role+" file")
				if err != nil {
					return err
				}
				if got := digestBytes(b); got != item.SHA256 {
					return fail(f+".sha256", "digest mismatch for receipt %s %q: receipt declares %s, bytes are %s", role, item.Path, item.SHA256, got)
				}
			}
			return nil
		}
		if err := check(r.Inputs, "inputs"); err != nil {
			return nil, err
		}
		if err := check(r.Outputs, "outputs"); err != nil {
			return nil, err
		}
	}

	// References must resolve to real scene declarations, not just names.
	sceneClips := map[string]Clip{}
	for _, c := range scene.Clips {
		sceneClips[c.ID] = c
	}
	sceneAssets := map[string]Asset{}
	for _, a := range scene.Assets {
		sceneAssets[a.ID] = a
	}
	for i, ref := range pkg.References {
		f := fmt.Sprintf("references[%d]", i)
		switch ref.Kind {
		case "clip":
			c, ok := sceneClips[ref.Ref]
			if !ok {
				return nil, fail(f+".ref", "clip reference %q names missing scene clip %q", ref.ID, ref.Ref)
			}
			if c.Take == "" {
				return nil, fail(f+".ref", "clip reference %q names clip %q with no selected take", ref.ID, ref.Ref)
			}
			a, ok := sceneAssets[c.AssetID]
			if !ok || a.Kind != "animation" {
				return nil, fail(f+".ref", "clip reference %q names clip %q whose asset %q is not animation", ref.ID, ref.Ref, c.AssetID)
			}
		case "prop":
			a, ok := sceneAssets[ref.Ref]
			if !ok {
				return nil, fail(f+".ref", "prop reference %q names missing scene asset %q", ref.ID, ref.Ref)
			}
			if a.Kind != "mesh" {
				return nil, fail(f+".ref", "prop reference %q names asset %q of kind %q, want mesh", ref.ID, ref.Ref, a.Kind)
			}
		}
	}

	// Build the inspection report from the scene and asset bytes already
	// read through the confined root. InspectProject would read the scene
	// and assets a second time, which is both unnecessary and a second
	// chance for a path to escape.
	report, err := inspectScene(scene, assetBytes)
	if err != nil {
		return nil, err
	}
	if !report.PlaybackReady {
		return nil, fail("clips", "scene record is not playback-ready: at least one clip has no declared selected take")
	}

	// Deterministic poses: replay forward, then in reverse, using fresh
	// parses and samples, and require the exact same transform both times.
	samplePose := func(i int, e PackagePoseExpectation) (Pose, error) {
		body, ok := assetBytes[e.AssetID]
		if !ok {
			return Pose{}, fail(fmt.Sprintf("expectations.poses[%d].asset_id", i), "missing asset %q", e.AssetID)
		}
		motion, err := ParseMotion(body)
		if err != nil {
			return Pose{}, fail(fmt.Sprintf("expectations.poses[%d].asset_id", i), "asset %q is not a parseable motion bake: %v", e.AssetID, err)
		}
		duration, err := motion.Duration(e.Take)
		if err != nil {
			return Pose{}, fail(fmt.Sprintf("expectations.poses[%d].take", i), "asset %q: %v", e.AssetID, err)
		}
		t := float64(e.Frame) / e.FPS
		if !fitsWithinTake(t, duration) {
			return Pose{}, fail(fmt.Sprintf("expectations.poses[%d].frame", i), "frame %d at %.4fs is outside take %q (duration %.4fs)", e.Frame, t, e.Take, duration)
		}
		poses, err := motion.Sample(e.Take, t)
		if err != nil {
			return Pose{}, fail(fmt.Sprintf("expectations.poses[%d].take", i), "cannot sample take %q: %v", e.Take, err)
		}
		pose, ok := poses[e.Joint]
		if !ok {
			return Pose{}, fail(fmt.Sprintf("expectations.poses[%d].joint", i), "joint %q is not present at frame %d", e.Joint, e.Frame)
		}
		return pose, nil
	}
	poseReports := make([]PackagePoseReport, len(pkg.Expectations.Poses))
	for i, e := range pkg.Expectations.Poses {
		pose, err := samplePose(i, e)
		if err != nil {
			return nil, err
		}
		errM := math.Sqrt(
			(pose.Position[0]-e.Position[0])*(pose.Position[0]-e.Position[0]) +
				(pose.Position[1]-e.Position[1])*(pose.Position[1]-e.Position[1]) +
				(pose.Position[2]-e.Position[2])*(pose.Position[2]-e.Position[2]))
		if errM > e.ToleranceM {
			return nil, fail(fmt.Sprintf("expectations.poses[%d].position", i),
				"joint %q at frame %d differs from expected pose by %.9f m (tolerance %.9f m): got [%.12f %.12f %.12f]",
				e.Joint, e.Frame, errM, e.ToleranceM, pose.Position[0], pose.Position[1], pose.Position[2])
		}
		poseReports[i] = PackagePoseReport{
			AssetID: e.AssetID, Take: e.Take, FPS: e.FPS, Frame: e.Frame, Joint: e.Joint,
			Position: pose.Position, Expected: e.Position, ErrorM: errM,
			Deterministic: true, rotation: pose.Rotation,
		}
	}
	for i := len(pkg.Expectations.Poses) - 1; i >= 0; i-- {
		e := pkg.Expectations.Poses[i]
		pose, err := samplePose(i, e)
		if err != nil {
			return nil, err
		}
		prev := poseReports[i]
		if prev.Position != pose.Position || prev.rotation != pose.Rotation {
			return nil, fail(fmt.Sprintf("expectations.poses[%d]", i),
				"pose replay is not deterministic: forward [%v] vs reversed [%v]", prev.Position, pose.Position)
		}
	}

	// Contact timing: parse the same bake and measure twice, requiring a
	// clean declared contact and identical measurements.
	contactExp := pkg.Expectations.Contact
	contactBody, ok := assetBytes[contactExp.AssetID]
	if !ok {
		return nil, fail("expectations.contact.asset_id", "missing asset %q", contactExp.AssetID)
	}
	measureContact := func() (*ContactReport, error) {
		if err := CheckRigidBake(contactBody); err != nil {
			return nil, fail("expectations.contact.asset_id", "contact asset %q: %v", contactExp.AssetID, err)
		}
		motion, err := ParseMotion(contactBody)
		if err != nil {
			return nil, fail("expectations.contact.asset_id", "contact asset %q is not a parseable motion bake: %v", contactExp.AssetID, err)
		}
		r, err := MeasureContact(motion, ContactQuery{
			Take: contactExp.Take, FPS: contactExp.FPS,
			SupportJoint: contactExp.SupportJoint, SupportStartFrame: contactExp.SupportStartFrame, SupportEndFrame: contactExp.SupportEndFrame,
			FootJoint: contactExp.FootJoint, BallJoint: contactExp.BallJoint,
			FootRadius: contactExp.FootRadius, BallRadius: contactExp.BallRadius,
			ImpactFrame: contactExp.ImpactFrame, Tolerance: contactExp.Tolerance,
		})
		if err != nil {
			return nil, fail("expectations.contact", "cannot measure contact: %v", err)
		}
		return r, nil
	}
	contactReport, err := measureContact()
	if err != nil {
		return nil, err
	}
	if !contactReport.Clean() {
		return nil, fail("expectations.contact", "contact measurement failed: %s", strings.Join(contactReport.Problems, "; "))
	}
	contactSecond, err := measureContact()
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(contactReport, contactSecond) {
		return nil, fail("expectations.contact", "contact replay is not deterministic: two measurements differ")
	}

	// Prop inspection: byte-verified GLB parsed and measured through the
	// same static-prop package the installed prop route uses.
	propReports := make([]PackagePropReport, len(pkg.Expectations.Props))
	for i, e := range pkg.Expectations.Props {
		f := fmt.Sprintf("expectations.props[%d]", i)
		body, ok := assetBytes[e.AssetID]
		if !ok {
			return nil, fail(f+".asset_id", "missing asset %q", e.AssetID)
		}
		asset := sceneAssets[e.AssetID]
		if asset.Kind != "mesh" {
			return nil, fail(f+".asset_id", "asset %q has kind %q, want mesh", e.AssetID, asset.Kind)
		}
		measureProp := func() (props.Report, error) {
			mesh, err := props.ParseGLB(body, "")
			if err != nil {
				return props.Report{}, err
			}
			return props.Inspect(mesh)
		}
		r, err := measureProp()
		if err != nil {
			return nil, fail(f+".asset_id", "asset %q is not a parseable self-contained prop GLB: %v", e.AssetID, err)
		}
		if r.Name != e.Name {
			return nil, fail(f+".name", "prop name %q, want %q", r.Name, e.Name)
		}
		if r.Skinned != e.Skinned {
			return nil, fail(f+".skinned", "skinned=%v, want %v", r.Skinned, e.Skinned)
		}
		if r.Deforming != e.Deforming {
			return nil, fail(f+".deforming", "deforming=%v, want %v", r.Deforming, e.Deforming)
		}
		for _, field := range []struct {
			name     string
			measured int
			expected int
		}{
			{"vertices", r.Vertices, e.Vertices},
			{"topology_vertices", r.TopologyVertices, e.TopologyVertices},
			{"render_vertices", r.RenderVertices, e.RenderVertices},
			{"corners", r.Corners, e.Corners},
			{"triangles", r.Triangles, e.Triangles},
			{"boundary_edges", r.BoundaryEdges, e.BoundaryEdges},
			{"seam_corners", r.SeamCorners, e.SeamCorners},
		} {
			if field.measured != field.expected {
				return nil, fail(f+"."+field.name, "measured %d, want %d", field.measured, field.expected)
			}
		}
		if math.Abs(r.Volume-e.Volume) > e.VolumeTolerance {
			return nil, fail(f+".volume", "measured %.12f, want %.12f within %.12f", r.Volume, e.Volume, e.VolumeTolerance)
		}
		r2, err := measureProp()
		if err != nil || !reflect.DeepEqual(r, r2) {
			return nil, fail(f, "prop inspection is not deterministic")
		}
		propReports[i] = PackagePropReport{AssetID: e.AssetID, Report: r, Deterministic: true}
	}
	return &PackageReplay{
		Package: pkg, ManifestPath: manifestAbs, ProjectDir: rootAbs, ScenePath: sceneAbs,
		Scene: report, Poses: poseReports,
		Contact: PackageContactReport{Report: contactReport, AssetID: contactExp.AssetID, Deterministic: true},
		Props:   propReports, PackageBytes: manifestBytes, SceneBytes: sceneBytes, AssetBytes: assetBytes,
	}, nil
}
