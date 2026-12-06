# Release-harness drafts for Wave 4 (#40)

This pull request adopts `@xibodev/release-harness@3.0.0-beta.1` and prepares
four **drafts**. None of them is accepted. `release-harness validate` exits 2
(UNPROVEN) because every draft carries blocking questions that only the founder
or the accountable operator can answer. That is the intended state.

```text
release-harness validate                     -> 2
release-harness lifecycle check              -> 2  [CONTRACT_MISSING]
release-harness run ... --exploratory (x4)   -> 2  (always; exploratory)
```

## What is sealed

One subject per proposition, each run under the harness's `cli` kind, each
printing one receipt with its exit code, stdout hash, stderr hash and artifact
hashes:

| Subject | File | What it seals |
| --- | --- | --- |
| `facet` | `scripts/harness/facet-cli.mjs` | the built CLI's version, help, doctor, components |
| `app` | `scripts/harness/app-http.mjs` | the built App's ephemeral-port lifecycle and the exact 401/403/400/404/421 probes |
| `render` | `scripts/harness/render-matrix.mjs` | fresh-HOME render, MP4 SHA-256, duration, frames, fps, plus three negative controls |
| `uat` | `scripts/harness/suite.mjs` | `scripts/uat.py` in a network-less container |
| `app-smoke` | `scripts/harness/suite.mjs` | `tests/app/smoke.spec.mjs` |
| `cli` | `scripts/harness/suite.mjs` | `tests/cli` |
| `verdict` | `scripts/verify-uat-verdict.mjs` | the human-pass verdict bindings |
| `gate` | `scripts/release-gate.mjs` | FAIL 1 and UNPROVEN 2 can never become PASS |

The receipt is the evidence. A subject that cannot run on the host exits 3 and
the harness reports it UNPROVEN; it never exits 0 to make a run look green.

## The four drafts, and what the founder must decide

### 1. `facet-cli-core`

Promise: the built `facet` answers its documented commands, refuses a missing
component with a reason a person can act on, refuses bytes that do not match an
embedded pin, and refuses an invalid composition before rendering.

Negative controls (the Tester's additions 2):

- `dependency-missing`: `install node --force --from tests/release-harness/fixtures/no-downloads --offline` exits 1 and names the missing pinned file.
- `pin-mismatch`: `install node --force --from tests/release-harness/fixtures/pin-mismatch --offline` exits 1 with the pinned SHA-256 and the observed SHA-256.
- `invalid-render`: an empty scene list is refused (`invalid_request`) before a renderer starts.
- `invalid-output-review`: a file that is not a video is refused by `output_review`.

Founder decisions:

1. Which release commit and platform matrix is the first accepted candidate?
2. Is `facet install` refusal the accepted `dependency_missing` control, or
   must the promise also cover a missing renderer discovered at render time?
3. May the pin-mismatch fixture cover the platform of each run, with the other
   platforms covered by their own runs, rather than all six in every run?

### 2. `facet-app-http-security`

Promise: the App on loopback refuses unauthenticated, query-token,
cross-origin and foreign-Host requests, keeps a stored model key out of
`/api/state` and the page, and refuses bulk approval.

Exact probes (the Tester's addition 3):

| Probe | Expected |
| --- | --- |
| `/api/state` no token | 401 |
| `/api/state?t=<token>` | 401 |
| `/api/state` wrong token | 401 |
| `/api/events` no token | 401 |
| `/api/state` with `X-Facet-Token` | 200 |
| `POST /api/model` synthetic key | 200 |
| `/api/state` after storage | 200, key absent from body |
| `/api/state` foreign `Host` | 421 |
| `POST /api/projects` foreign `Origin` | 403 |
| `POST /api/projects` no token | 401 |
| `POST /api/answer` unknown id | 404 |
| `POST /api/send` `/approve all` | 400 |

The secrecy assertion is in the receipt: `state-hides-model-key` fails if the
synthetic key appears in the body. The page is covered by `app-smoke`, which
also asserts the key is absent from the page.

Founder decisions:

1. Is a synthetic key the accepted evidence, with a manual run using the
   person's real provider key out of scope?
2. Are the exact codes 401/403/400/404/421 the accepted contract, including
   421 for a foreign `Host`?

### 3. `facet-offline-render-matrix`

Promise: a fresh HOME renders the same two-second composition offline, reports
its MP4 SHA-256, duration, frame size and frame rate, and refuses a mismatched
pin, an invalid composition and a non-video review input.

Paired negative controls (the Tester's addition 4):

- `--negative-pin`: a component whose bytes are not its pinned SHA-256 is refused; nothing is installed.
- `--negative-render`: an empty scene list is refused before a renderer starts.
- `--negative-review`: `output_review` fails a file that is not a video.

Architecture caveat: the free amd64 instabox box cannot run the M1 media QA
gates (the pinned Remotion composer and HyperFrames renderer). Use an arm64
host, or record the limitation in `limits` and leave this proposition
unaccepted. The CI job sets `FACET_RENDER=0`, so the positive and
negative-render subjects report UNPROVEN (exit 3) instead of a fabricated pass.

Founder decisions:

1. arm64 box for the media matrix, or accept the recorded architecture
   limitation as an explicit caveat?
2. Is bit-identical MP4 SHA-256 required across FFmpeg builds, or is decoded
   equality plus duration, dimensions and frame count the promise?
3. Does the Docker-based `scripts/uat.py` run belong to this proposition now,
   or to a later acceptance?

### 4. `facet-release-verdict-integrity`

Promise: a human-pass verdict is citable only when its artifact digest matches
`SHA256SUMS`, its candidate commit is in `HEAD`, its Tester is not the author,
and its real-agent acceptance is sealed. FAIL and UNPROVEN can never be
reported as PASS.

The Tester's six additions are all present:

1. `scripts/verify-uat-verdict.mjs` plus `docs/releases/uat-verdict-schema.md`;
   the verifier binds candidate commit, artifact SHA-256 and Tester identity.
2. Negative controls for `dependency_missing` and `output_review` (draft 1).
3. Exact `/api/state` secrecy assertion and 401/403/400/404 probes (draft 2).
4. Paired negative controls and the amd64 caveat (draft 3).
5. The verifier's own tests cover: tampered artifact (FAIL 1), missing or
   tampered verdict (FAIL 1), author Tester (UNPROVEN 2), unfinished acceptance
   (UNPROVEN 2), and both elevation refusals.
6. The Tester works from a read-only clone and writes only the verdict file;
   `docs/testing/instabox-uat.md` makes that explicit.

Founder decisions:

1. Who is the accountable non-author Tester for the first release, and which
   identity string is authoritative for the author comparison?
2. Is `candidate.artifact_sha256` the SHA-256 of `SHA256SUMS` (binds every
   archive) or of one named archive? The verifier defines it as `SHA256SUMS`.
3. May the existing `v0.0.3` prose verdict be re-issued with a machine block,
   or must it stay uncitable because no block was recorded at the time?

## What is still unproven

- No proposition is accepted; every draft has blocking questions above.
- No certifying run has been made. Every run so far is `--exploratory`, which
  always exits 2 and cannot certify anything.
- The media matrix has only run on this Linux amd64 host with local FFmpeg,
  Chromium and composer installs; CI records it UNPROVEN.
- `scripts/uat.py` has not run in CI (no `FACET_RELEASE_DIR` there).
- No human-pass verdict exists for a candidate after this change; the Tester
  run is `docs/testing/instabox-uat.md`, to be executed by a second person.

## What needs the founder

Acceptance of the four propositions (after answering the blocking questions),
the naming of the non-author Tester, and a decision on the amd64 media caveat.
Nothing here releases or tags anything, and this pull request does not merge
itself.

## Dry-run evidence

```text
$ npx release-harness validate
...
  All 8 artifacts are well-formed.
  Draft "facet-cli-core" is valid but not ready to accept -- 3 blockers
  Draft "facet-app-http-security" is valid but not ready to accept -- 2 blockers
  Draft "facet-offline-render-matrix" is valid but not ready to accept -- 3 blockers
  Draft "facet-release-verdict-integrity" is valid but not ready to accept -- 3 blockers
exit 2

$ npx release-harness lifecycle check
  continuous lifecycle  enabled
  accepted contracts    none
  active drafts         4
  [CONTRACT_MISSING] No accepted contract is selected.
exit 2
```

Exploratory runs on this host (Linux amd64, local media runtime):

```text
facet-cli-core                  8/8 passed   exit 2
facet-app-http-security         2/2 passed   exit 2
facet-offline-render-matrix     4/5 passed   exit 2   (uat-offline-container exit 3: no Docker)
facet-release-verdict-integrity 8/8 passed   exit 2
```
