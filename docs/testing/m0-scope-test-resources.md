# M0.6 scope and test-resource reservation (facet#116)

Recorded 2026-12-15 by MuseX, for cross-review by MuseD.
Author: MuseX. Reviewer: MuseD. Both commit as kayiik; attribution is
explicit in issue/PR comments. No self-review.

Starting revisions: facet main `12f787a14398c817895af4eec7a79bd9309aacb0`,
facet-recipes main `e9d41d44eb6960114cc4b4cd35df9288825e6a35`.

## Decisions (Abdul, 2026-12-15)

Only MuseX and MuseD work this programme, in tandem. Do not require
Abdul for routine decisions; make the best decision and close.
Operating-system coverage is cosmetic until release: Facet is Go and
cross-compiles; make it work first on what we have, worry about
Windows/macOS build-and-test at release time.

## Dependency table

| Dependency | Holder / host | Fallback | Status |
|---|---|---|---|
| Reviewer | MuseD reviews MuseX work; MuseX reviews MuseD work | The other Muse | Reserved; no Codex dependency |
| Native ARM64 runner | Deferred/cosmetic. Cross-compile proof in CI where available; release smoke already includes `ubuntu-24.04-arm` and `windows-11-arm` GitHub-hosted runners | GitHub-hosted ARM runners at release qualification | Missing native host, explicitly deferred. Recovery owner: MuseX. Due: release qualification (M7), not M0 |
| Windows coverage | Deferred/cosmetic until release. CI already runs `windows-2025` (CLI bundle + checks) and release smoke includes Windows runners | GitHub-hosted Windows runners; native desk only if a Windows-only defect reproduces | Missing native host, explicitly deferred. Recovery owner: MuseD. Due: release qualification (M7), not M0 |
| macOS coverage | Deferred/cosmetic until release. CI CLI bundle runs `macos-15`; release smoke includes `macos-15` and `macos-15-intel` | GitHub-hosted macOS runners | Missing native host, explicitly deferred. Recovery owner: MuseX. Due: release qualification (M7) |
| Authenticated no-charge agent host | Free lane proven: real Gemini free-tier model drove Facet MCP end to end (C5, 2026-12-12, 20 calls, 60.6s 9x16 film, gates 12/12, zero MayCharge tools, $0). Routine tests keep provider/paid calls out per CONTRIBUTING | Local/offline tools (Piper narration, local renders) when free lane unavailable | Reserved; no spend authorized |
| Asset rights | In-repo, licensed (MIT packs, THIRD_PARTY_NOTICES), or generated assets only | Exclude any asset with unclear rights; generate a replacement | Reserved; unclear-rights assets are out of scope |
| Wireframe references | In-repo references are the selected ones (site/, examples/, pack sources). No external wireframe set is required | Derive from in-repo examples; record any new reference in-repo before use | Reserved |
| Integration base | `main` in both repos. Facet staging was behind main and facet-recipes has no staging branch at last comparison | Re-check staging divergence before any release PR | Reserved; cross-review before merge |

## Candidate scope

Current features and packs on main are the candidate scope. Pack
digests are recorded at freeze from facet-recipes `index.json`;
at recording time:

| Pack | Version | SHA-256 (prefix) | License |
|---|---|---|---|
| art-motion | 0.2.0 | f9eb26f7b615 | MIT |
| diorama-3d | 0.2.0 | 1d7e08d08f6c | MIT |
| editorial-explainer | 0.2.1 | 80ce570ac25a | MIT |
| launch-kinetic | 0.2.1 | 24f9455b6d7b | MIT |
| vfx-and-foley | 0.2.1 | d9f3cea24284 | MIT |

## F-07

Historical F-07 stays dormant and non-blocking unless its original
description or a reproducible failure is recovered. No F-07 reference
was found in the facet repo at recording time.

## Verification

- Tested revision: facet `12f787a`, facet-recipes `e9d41d4`.
- Commands (read-only): `gh issue view 116/114/115/117/121`,
  branch/PR listing for both repos, CI/release workflow inspection,
  facet-recipes `index.json` pack digest listing.
- Expected: every dependency named with holder/host/fallback, missing
  resources explicit with recovery owner and due date.
- Observed: table above; CI/release matrices already cover
  Windows/macOS/ARM on GitHub-hosted runners, so native hosts are a
  release-time concern, not an M0 blocker. No code changed, so no
  regression test applies; doc-only change.
