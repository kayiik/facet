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
  independent of this lane and of the first shot (#127): they consume
  these records later; nothing here calls them, and no paid tool or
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

What this does **not** prove: Sculta/Hullyeah integration, glTF import of
arbitrary prop files, or visual quality. Those are separate surfaces; the
box test is the agreed first step for #128 and the weld/inspect contract
they will build on.
