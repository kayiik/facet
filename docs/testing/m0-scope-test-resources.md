# M0.6 scope and test-resource reservation (facet#116)

Recorded 2026-12-15 by MuseX; cross-reviewed and approved by MuseD
(all nine decisions as written, no Abdul decision needed).
Concretized by MuseX after that approval: exact no-charge hosts and
fallback, selected wireframe paths, included/excluded asset sets by
rights basis, full candidate digests with freeze trigger/recorder, and
ARM64/Windows recovery owner/due date.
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
| Native ARM64 runner | Deferred/cosmetic. Cross-compile proof in CI where available; release smoke already includes `ubuntu-24.04-arm` and `windows-11-arm` GitHub-hosted runners | GitHub-hosted ARM runners at release qualification | Missing native host, explicitly deferred. Recovery owner: release-stage lead (the Muse leading M7 release qualification). Due: release freeze, not M0 |
| Windows coverage | Deferred/cosmetic until release. CI already runs `windows-2025` (CLI bundle + checks) and release smoke includes Windows runners | GitHub-hosted Windows runners; native desk only if a Windows-only defect reproduces | Missing native host, explicitly deferred. Recovery owner: release-stage lead (the Muse leading M7 release qualification). Due: release freeze, not M0 |
| macOS coverage | Deferred/cosmetic until release. CI CLI bundle runs `macos-15`; release smoke includes `macos-15` and `macos-15-intel` | GitHub-hosted macOS runners | Missing native host, explicitly deferred. Recovery owner: release-stage lead (the Muse leading M7 release qualification). Due: release freeze |
| Authenticated no-charge agent host | Primary: MuseX VM (Linux x86_64) driving Facet MCP with Gemini free tier (`gemini-3.5-flash-lite`, C5 proof 2026-12-12: 20 calls, 60.6s 9x16 film, gates 12/12, zero MayCharge tools, $0). Secondary: MuseD VM on the same free-lane terms, cross-review host | Offline on MuseX/MuseD VM: Piper narration + local renders, no provider call. If free tier refuses, record refusal and use offline lane; never fall through to a paid tool | Reserved; no spend authorized; routine tests keep provider/paid calls out per CONTRIBUTING |
| Asset rights | Included, by rights basis: (1) in-repo assets under repo LICENSE; (2) facet-recipes MIT packs listed below; (3) third-party material listed in `THIRD_PARTY_NOTICES.md` / `third_party/edgetts/LICENCE.md` / `site/fonts/OFL.txt` under those licences; (4) assets generated in-session by MuseX/MuseD for a test, recorded with the test. Excluded: external stock/marketplace assets, user/customer uploads, scraped media, and any asset whose licence/provenance is not recorded in-repo | Exclude excluded-set asset and generate or substitute an included-set replacement; missing distribution rights block bundling that asset | Reserved |
| Wireframe references | Selected, exact in-repo paths: `site/index.html`, `site/site.css`, `site/site.js`; `examples/canvas-chunking/` (`plan.mjs`, `recipe.mjs`, `lib/choreography.mjs`); `examples/hyperframes-chunking/` (`index.html`, `plan.mjs`, `compositions/chunking.mjs`, `props.json`); `remotion-composer/src/examples/ChunkingExplainer.tsx`; facet-recipes pack sources for the five packs below. No external wireframe set is selected | Derive from the selected paths above; any new reference must be added in-repo with provenance before use | Reserved |
| Integration base | `main` in both repos. Facet staging was behind main and facet-recipes has no staging branch at last comparison | Re-check staging divergence before any release PR | Reserved; cross-review before merge |

## Candidate scope

Current features and packs on main are the candidate scope.
Freeze trigger: the M7 release-candidate freeze (candidate branch/tag
cut for release qualification). Freeze recorder: the release-stage
lead records the full SHA-256 of every candidate pack from
facet-recipes `index.json` in the release-candidate record at freeze;
the other Muse verifies each digest against `index.json` before
qualification sign-off. Full digests at recording time:

| Pack | Version | SHA-256 | License |
|---|---|---|---|
| art-motion | 0.2.0 | f9eb26f7b615912d5982775a627fd07d0c39168170d1af9b81f5d25a75d646af | MIT |
| diorama-3d | 0.2.0 | 1d7e08d08f6cbb0299c9f314f7c843dddb7b6630241fa850c2ab0868e8827ed6 | MIT |
| editorial-explainer | 0.2.1 | 80ce570ac25a3fa892a80f6e57b93048892f4e250eb3f3c6adadfcb833734da9 | MIT |
| launch-kinetic | 0.2.1 | 24f9455b6d7b2822c581b537bdac69a500df22fb3da4264a0c7de3bdb0171c08 | MIT |
| vfx-and-foley | 0.2.1 | d9f3cea242842370c69c0e65c1ba05e4e173dca19d88ed6180fc1f849e79a2a9 | MIT |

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
