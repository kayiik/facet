package components

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kayiik/facet/internal/toolbox"
)

// The optional 3D authoring tools (facet#123, milestone M3): BoneDry for
// motion baking, Sculta for prop creation and Hullyeah for mesh inspection.
// They are not default components: a clean base install works with all
// three absent, each installs and removes independently of the others, and
// nothing downloads them except an explicit `facet install <tool>` —
// discovery, doctor and reopening a baked project only ever read.
//
// The native engines stay behind Facet: the executables land in
// <runtime>/dependencies/<tool>/bin and are resolved through the toolbox
// like every other program Facet runs; no tool surface exposes them
// directly until the M3 integration issues wire them in.
//
// Pins are the wrong-nebula GitHub releases the M3 issues name (BoneDry
// 0.2.0 for #126, Sculta 0.4.6 and Hullyeah 0.4.0 for #128). Every digest
// below is the release asset's GitHub digest, verified against a download
// of the archive, and every archive layout was listed before its Files
// mapping was written. Sculta's executable is named forma; its 0.4.6
// release ships Linux builds only, so other hosts are refused as
// unsupported rather than half-supported. Hullyeah's darwin-arm64 pin is
// the plain CPU build, not the -metal one: Facet is CPU-only.

const (
	bonedryVersion  = "0.2.0"
	scultaVersion   = "0.4.6"
	hullyeahVersion = "0.4.0"
)

// optionalTool describes one authoring tool component.
type optionalTool struct {
	id      string
	program string // the executable Facet runs; Sculta's is forma
	version string
	pins    map[string][]download
}

func bonedryDownload(name, sha string, size int64, exe string) download {
	files := map[string]string{"README.md": "README.md", "SKILL.md": "SKILL.md"}
	if exe == "bonedry.exe" {
		files["target/x86_64-pc-windows-msvc/release/bonedry.exe"] = "bin/bonedry.exe"
	} else {
		files["bonedry"] = "bin/bonedry"
	}
	return download{
		Name:   name,
		URL:    "https://github.com/wrong-nebula/bonedry/releases/download/v" + bonedryVersion + "/" + name,
		SHA256: sha, Size: size, Files: files,
	}
}

func formaDownload(name, sha string, size int64) download {
	return download{
		Name:   name,
		URL:    "https://github.com/wrong-nebula/sculta/releases/download/v" + scultaVersion + "/" + name,
		SHA256: sha, Size: size,
		Files: map[string]string{"forma": "bin/forma"},
	}
}

func hullyeahDownload(name, sha string, size int64, exe string) download {
	return download{
		Name:   name,
		URL:    "https://github.com/wrong-nebula/hullyeah/releases/download/v" + hullyeahVersion + "/" + name,
		SHA256: sha, Size: size, Strip: 1,
		Files: map[string]string{
			exe:         "bin/" + exe,
			"LICENSE":   "LICENSE",
			"README.md": "README.md",
		},
	}
}

var bonedryPins = map[string][]download{
	"linux/amd64":   {bonedryDownload("bonedry-linux-x86_64.tar.gz", "bfde84eb3750ac05fd2ba50cca4dab8423e83b8ca3776bfcbca9ad2a5cafb1d1", 1235257, "bonedry")},
	"linux/arm64":   {bonedryDownload("bonedry-linux-arm64.tar.gz", "717d7232d3433c2c97c7c461a1991b88b5af86584327fcb0359e628333e774ec", 1109880, "bonedry")},
	"darwin/arm64":  {bonedryDownload("bonedry-macos-arm64.tar.gz", "a64a8d33d5f58f57ccd9494118a68a4513de6dca96f087d3a5d81e0e9380d2fc", 1008709, "bonedry")},
	"darwin/amd64":  {bonedryDownload("bonedry-macos-x86_64.tar.gz", "9551b1032150f99ccc58e26d4d01684910b6417969afabca4b3de47537fc54e2", 1104646, "bonedry")},
	"windows/amd64": {bonedryDownload("bonedry-windows-x86_64.zip", "9ee38c8f24e299eee587eb1216c343605aba3449070bf382c037c7a9c8681a30", 986470, "bonedry.exe")},
	// No windows/arm64 build in the v0.2.0 release.
}

// scultaPins: the Sculta 0.4.6 release ships the forma executable for
// Linux only (musl builds; the -server and -sandbox variants are not the
// authoring CLI Facet runs). macOS and Windows hosts are unsupported and
// refused before any download.
var scultaPins = map[string][]download{
	"linux/amd64": {formaDownload("forma-linux-x86_64-musl.tar.gz", "28716daf052b2cbb61773b75af420fb7f5ccf04e3617fb230baa583d2966fcd4", 1496696)},
	"linux/arm64": {formaDownload("forma-linux-aarch64-musl.tar.gz", "834b47f404d839d8c5e87c5c0948fba8868d5cf6e2d9c7588976b7ae2a8a8e51", 1284711)},
}

var hullyeahPins = map[string][]download{
	"linux/amd64":   {hullyeahDownload("hullyeah-v"+hullyeahVersion+"-linux-x86_64.tar.gz", "772c232a56312ce4855d66f5ea34df7d39a2e8681815933a3aedc187dc7eaf94", 1351558, "hullyeah")},
	"linux/arm64":   {hullyeahDownload("hullyeah-v"+hullyeahVersion+"-linux-aarch64.tar.gz", "f5277108eab7f5d8ec803932b64d19d17424fe23bad22a03fa9e80af980ff6e1", 1291436, "hullyeah")},
	"darwin/arm64":  {hullyeahDownload("hullyeah-v"+hullyeahVersion+"-darwin-arm64.tar.gz", "ebe646450de55d29cf353deb0c38122f1572b0afeadbe584412a7c8e55d5103f", 1171209, "hullyeah")},
	"windows/amd64": {hullyeahDownload("hullyeah-v"+hullyeahVersion+"-windows-x86_64.zip", "15fad5a05711e391a72288ef482ff3074cdf976eaa6537ee787c7b1cacee4671", 1123870, "hullyeah.exe")},
	// No darwin/amd64 or windows/arm64 build in the v0.4.0 release.
}

var optionalTools = []optionalTool{
	{id: "bonedry", program: "bonedry", version: bonedryVersion, pins: bonedryPins},
	{id: "sculta", program: "forma", version: scultaVersion, pins: scultaPins},
	{id: "hullyeah", program: "hullyeah", version: hullyeahVersion, pins: hullyeahPins},
}

func lookupOptionalTool(id string) (optionalTool, bool) {
	for _, tool := range optionalTools {
		if tool.id == id {
			return tool, true
		}
	}
	return optionalTool{}, false
}

// optionalToolStatus reports one authoring tool without downloading
// anything: the copy Facet installed (receipt + executable + pinned
// version), a supported copy already on the computer, missing, or
// unavailable on this host. A copy whose version is not the pin does not
// count: the M3 integrations are written against the pinned releases, so
// it reports missing and `facet install` puts Facet's own copy beside it.
func optionalToolStatus(c Component, tool optionalTool) Status {
	s := Status{Component: c}
	if len(tool.pins[platform]) == 0 {
		s.State = Unavailable
		s.Detail = "Facet has no " + c.Name + " " + tool.version + " for " + platform +
			"; the pinned release ships no build for this host"
		return s
	}
	program, err := toolbox.ResolveProgram(tool.program)
	if err != nil || program == "" {
		s.State = Missing
		s.Detail = c.Name + " is not installed; it is optional and downloads only on request: facet install " + tool.id
		return s
	}
	s.Path = program
	if origin(c, program) == Installed {
		// Facet's own copy is verified by its receipt, not by running
		// it: discovery never executes an authoring tool. An executable
		// in Facet's folder without a receipt naming this component was
		// not put there by facet install, so it does not count and
		// removal/replacement leave it alone.
		r, ok := componentReceipt(c)
		switch {
		case !ok:
			s.State = Missing
			s.Detail = program + " was not installed by facet install; remove it, or install with --force to replace it"
		case r.Version != tool.version:
			s.State, s.Found = Missing, r.Version
			s.Detail = "Facet installed " + c.Name + " " + r.Version + ", but this facet pins " + tool.version +
				"; reinstall with: facet install --force " + tool.id
		default:
			s.State, s.Found = Installed, r.Version
		}
		return s
	}
	// A copy already on the computer counts only at the pinned version:
	// the M3 integrations are written against those exact releases.
	found := toolVersionOf(program)
	s.Found = found
	if found != tool.version {
		s.State = Missing
		s.Detail = c.Name + " " + firstNonEmpty(found, "(version unreadable)") + " is on this computer, but Facet pins " +
			tool.version + "; install Facet's copy with: facet install " + tool.id
		return s
	}
	s.State = System
	return s
}

// componentReceipt returns the install receipt in the component's folder
// in a runtime Facet resolves from, when it names this component.
func componentReceipt(c Component) (receipt, bool) {
	for _, dir := range []string{toolbox.RuntimeDependency(c.Dir), toolbox.RuntimeDependencyLookup(c.Dir)} {
		if dir == "" {
			continue
		}
		if r, ok := readReceipt(dir); ok && r.Component == c.ID {
			return r, true
		}
	}
	return receipt{}, false
}

// toolVersionOf reads "<program> X.Y.Z" from --version; forma answers for
// Sculta. Anything else is unreadable and reported as "".
func toolVersionOf(program string) string {
	fields := strings.Fields(firstLine(program, "--version"))
	if len(fields) >= 2 {
		return fields[1]
	}
	return ""
}

// optionalToolExecutable is where an installed tool's program lives under
// its component folder, for layout documentation and tests.
func optionalToolExecutable(tool optionalTool) string {
	exe := tool.program
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	return filepath.Join("bin", exe)
}
