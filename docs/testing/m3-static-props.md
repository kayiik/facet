# M3.3 static props — create and inspect (#128)

Author: MuseD. Reviewer: MuseX (cross-review, both commit as kayiik).
Lane taken over from MuseX's claim of 2026-12-17 (starting main
`fb916145cec6da1961a51d78d41ae54ec55e6810`); current main at takeover
`81462c89ad27ea34e3e8bcf870db63f193ddbfce` (PR #164, #126 merged).
Prerequisites verified closed: #123, facet-recipes#12 (also #118).

## What landed

- `internal/props/props.go` — a self-contained static-prop package,
  disjoint from the #127 first-shot surface (`internal/scene3d/`).
  - `Mesh` separates position vertices from triangle corners; corners own
    their UV and normal, so welding positions cannot destroy per-face
    normals or UV seams.
  - `Inspect` reports vertices, triangles, boundary edges (used by
    exactly one triangle), seam corners and signed volume. It never
    mutates the mesh; the original record is preserved by construction.
  - `Weld` merges coincident positions **only** for an explicitly
    selected static mesh. Unselected, the mesh returns unchanged, so an
    intentionally split mesh keeps its split by default. Seam corners'
    vertices are never merged, so intentional seams survive even a
    selected weld. A skinned actor is refused (`ErrSkinned`), selected
    or not. The input mesh is never mutated.
  - `KnownBox()` — the acceptance box: unit cube as six split faces.
- `fixtures/static-props/known-box.json` — the same box on disk; a test
  pins the file to `KnownBox()` exactly.
- Sculta 0.4.6 prop creation and optional Hullyeah 0.4.0 inspection stay
  independent of the first shot (#127). As first landed nothing here
  called them; the follow-up below wires them in. No paid tool or
  release is involved. CPU-only.

## Acceptance evidence

Command: `go test ./internal/props/ -count=1` — 7/7 pass, `go vet` clean.

| Check | Expected | Observed |
|---|---|---|
| Known box before weld | 24 vertices, 24 boundary edges, 12 triangles, volume 1 | as expected |
| Selected weld | 8 vertices, 0 boundary edges, 12 triangles, volume unchanged | as expected |
| Corner UVs/normals after weld | unchanged, in order | unchanged |
| Input mesh after weld | unmutated (original preserved) | unmutated |
| Split mesh, not selected | returned unchanged, still split | unchanged |
| Seam-marked face, selected weld | seam vertices unmerged, seam stays boundary, volume/triangles kept | as expected |
| Skinned actor | weld refused, selected or not; inspection allowed | `ErrSkinned` both ways |
| Broken mesh (no positions/triangles, bad index, NaN) | rejected, not repaired | rejected |
| 1 mm-nudged corner | exact weld keeps it apart (9 vertices); 1 cm tolerance welds to 8/0 | as expected |

What this first landing did **not** prove: Sculta/Hullyeah integration
(added in the follow-up below), glTF import of arbitrary prop files, or
visual quality.

## Follow-up: user-facing route (#128 reopened, comment 7860536238)

The geometry above passed while Facet exposed no prop operation (44 tools,
none for props). Two toolbox tools now expose it through the public entry
point (`facet tools run …` and MCP; 46 registry tools, 53 listed over MCP with planning tools):

- `prop_create` — runs the pinned Sculta program (`forma` 0.4.6,
  `facet install sculta`, Linux only) as
  `forma eval --no-fs --json --out <temp> -` with the request's `program`
  (inline forma program, deliberately not named `source` — that key is a
  path/media field to the MCP path policy, which rewrote the program
  text as a relative path) or `source_path` file on stdin, parses the exported GLB back through
  `internal/props`, and publishes it at `output_path` (`.glb`) with its
  SHA-256, size, measured mesh report and forma's own JSON report.
  `inspect:true` additionally runs the optional pinned Hullyeah inspector
  (0.4.0); creation never requires it, and if that inspection cannot run
  the error names the prop that was created.
- `prop_inspect` — measures a GLB (`input_path`) or a mesh record
  (`mesh`/`mesh_path`) through `internal/props`. Default preserves the
  split mesh exactly and writes nothing; `weld:true` is the explicit
  selection a weld requires, `output_path` writes a downstream-usable
  GLB when it ends in `.glb` (split corner attributes serialized as
  render vertices, preserved exactly) or the mesh record JSON otherwise
  (never over the input), and `inspect:true` adds Hullyeah's report,
  scoped `hullyeah_scope: original_input` — it measures the original
  input (24/24 for the box), not the welded topology (8/0). Reports
  distinguish `topology_vertices` from `render_vertices` and `corners`;
  a welded box is 8 topology / 24 render / 36 corners, never a 24→8
  render-vertex claim. A skinned actor (GLB skins/JOINTS_0, or `skinned:true`) is
  inspectable but its weld is refused. File inputs report
  `input_sha256` and `input_unchanged`. Hullyeah is listed as a dependency
  but does not gate `configured`, because inspection and welding run
  locally without it. Both tools are free, local, no network, no charge;
  capability `props`.

`internal/props.ParseGLB` is a deliberately minimal binary-glTF reader:
triangle primitives of the default scene, node transforms applied,
POSITION/NORMAL/TEXCOORD_0 float32 and integer indices; external buffers,
sparse accessors and non-triangle modes are refused rather than guessed.
Corners own UV/normal, so welding the parsed record preserves per-face
normals and UV seams (reported as `corners_preserved`). Morph targets
and animations parse as `deforming`: inspectable as a base shape, weld
refused. Scene selection is never silent: a single scene with no
selector applies its transforms, several scenes with no selector (or an
out-of-range selector) are refused. `props.WriteGLB` re-exports a welded
mesh as a GLB downstream consumers load directly, corners preserved.

### Evidence (2026-12-18, Linux amd64, pinned forma 0.4.6 / hullyeah 0.4.0)

Installed with `facet install sculta hullyeah` into a disposable runtime;
built facet at the follow-up tree.

- `facet tools list`: 46 registry tools (53 over MCP); `prop_create` configured (forma),
  `prop_inspect` configured (hullyeah). Doctor: Sculta OK (forma 0.4.6),
  Hullyeah OK (0.4.0), both prop tools configured.
- `prop_create {"program":"cube = box(1,1,1)\n","output_path":"box.glb","inspect":true}` (field renamed from `source` after the PR #167 retest found MCP rewriting it as a path; inline and file-backed parity pinned by test):
  mesh 24 vertices / 24 boundary edges / 12 triangles / volume 1;
  Hullyeah agrees (24/12/24, volume 1); SHA-256
  `92878934054cde8f9d99a8a54765cd5349ff11e6d77adf870db5eba1c54e854f`,
  1412 bytes, artifact recorded.
- `prop_inspect {"input_path":"box.glb"}`: before = after = 24/24/12/1,
  `welded:false`, `input_unchanged:true` — split preserved by default.
- `prop_inspect {"input_path":"box.glb","weld":true,"inspect":true,"output_path":"welded.json"}`:
  after 8 vertices / 0 boundary edges / 12 triangles / volume 1,
  `corners_preserved:true`, `input_unchanged:true` (same digest before and
  after); the written record holds 8 positions, 12 triangles and all six
  face normals. Hullyeah report included.
- Sculta-only runtime (no Hullyeah installed): `prop_inspect` still
  configured with hullyeah listed unavailable; `prop_create` and a welded
  `prop_inspect` both succeed with the same numbers — creation is usable
  without the optional inspection.
- Skinned mesh record through `prop_inspect`: weld refused
  (`props: refusing to weld a skinned actor`), plain inspection succeeds.
- Tests: `go test ./internal/props/` 11/11 (7 original + 4 GLB);
  prop toolbox tests (fake forma/hullyeah) cover creation without
  Hullyeah, default preservation, selected weld, skinned refusal and the
  listing declarations; result-schema conformance cases added for both
  tools; MCP listing pin updated 44+7 → 46+7 = 53. `go vet` clean on the
  touched packages.

Not proven: arbitrary glTF (external buffers and sparse accessors are
refused; morphs/animations are deforming-guarded, not played), visual quality,
and non-Linux creation (Sculta 0.4.6 ships Linux builds only; inspection
and welding are platform-independent). Full toolbox suite on this host
still shows pre-existing environment failures unrelated to props
(Chromium sandbox render tests, Edge TTS network test).
