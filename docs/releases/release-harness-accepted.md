# Release-harness acceptance for Wave 4 (#40)

This pull request adopts `@xibodev/release-harness@3.0.0-beta.1`. On
2026-12-06 the founder accepted all four propositions exactly as recommended in
chat; the acceptance events are recorded in `.release-harness/accepted/`, and
each contract is named by its own digest. `#40` stays open until the Tester's
certifying run and human-pass verdict exist.

| Proposition | Contract digest | Assertions |
| --- | --- | --- |
| `facet-cli-core` | `5a10487cbf5503710a6b925a2eb4eba37db19acbbfe8f19c614eb579b767e0c3` | 8 |
| `facet-app-http-security` | `7e6d3e9813efb673e23930cc4fd535566c766be923ce3595ea2e3c9256fc5983` | 2 |
| `facet-offline-render-matrix` | `dea952cb202edfb4bd72bd7a65862c36706ee86ffbf1398036f95596df0c2ef3` | 4 |
| `facet-release-verdict-integrity` | `0a9f1704f29e5f3d81bc3abad0efd457a5697138aa35f49194d8a71d1e30250f` | 8 |

Every contract file is immutable and named by its SHA-256. To change a promise,
edit the draft and accept again; that produces a new contract and leaves this
one intact.

## What is sealed

One subject per proposition, each run under the harness's `cli` kind, each
printing one receipt with its exit code, stdout hash, stderr hash and artifact
hashes:

| Subject | File | What it seals |
| --- | --- | --- |
| `facet` | `scripts/harness/facet-cli.mjs` | the built CLI's version, help, doctor, components |
| `app` | `scripts/harness/app-http.mjs` | the built App's ephemeral-port lifecycle and the exact 401/403/400/404/421 probes |
| `render` | `scripts/harness/render-matrix.mjs` | fresh-HOME render, MP4 SHA-256, duration, frames, fps, plus three negative controls |
| `uat` | `scripts/harness/suite.mjs` | `scripts/uat.py` in a network-less container (deferred; see limits) |
| `app-smoke` | `scripts/harness/suite.mjs` | `tests/app/smoke.spec.mjs` |
| `cli` | `scripts/harness/suite.mjs` | `tests/cli` |
| `verdict` | `scripts/verify-uat-verdict.mjs` | the human-pass verdict bindings |
| `gate` | `scripts/release-gate.mjs` | FAIL 1 and UNPROVEN 2 can never become PASS |

The receipt is the evidence. A subject that cannot run on the host exits 3 and
the harness reports it UNPROVEN; it never exits 0 to make a run look green.

## Founder decisions, as accepted

### 1. `facet-cli-core`

Promise: the built `facet` answers its documented commands, refuses a missing
component with a reason a person can act on, refuses bytes that do not match an
embedded pin, and refuses an invalid composition before rendering.

- First candidate: the commit that ships in the next patch release, v0.0.4,
  named once built.
- Platform matrix: linux/amd64, darwin/arm64, windows/amd64.
- `dependency_missing` control: the `facet install` refusal. A missing renderer
  discovered at render time is out of scope.
- Pin coverage: the pin-mismatch fixture covers the platform of each run; other
  platforms are covered by their own runs.

Negative controls in the proposition: `dependency-missing` (exit 1, names the
missing pinned file), `pin-mismatch` (exit 1, names the pinned and observed
SHA-256), `invalid-render` (empty scene list refused), `invalid-output-review`
(a non-video refused).

### 2. `facet-app-http-security`

Promise: the App on loopback refuses unauthenticated, query-token,
cross-origin and foreign-Host requests, keeps a stored model key out of
`/api/state` and the page, and refuses bulk approval.

- Secrecy evidence: a synthetic key. A real provider key is out of scope.
- Contract codes: 401, 403, 400, 404 and 421, including 421 for a foreign Host.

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

### 3. `facet-offline-render-matrix`

Promise: a fresh HOME renders the same two-second composition offline, reports
its MP4 SHA-256, duration, frame size and frame rate, and refuses a mismatched
pin, an invalid composition and a non-video review input.

- Media gates run on an arm64 host. The free amd64 instabox box cannot run the
  pinned Remotion and HyperFrames gates and is not used to claim them.
- Promise: decoded equality plus duration, dimensions, frame count and fps.
  Bit-identical MP4 SHA-256 across FFmpeg builds is not required.
- The Docker `scripts/uat.py` run is deferred to a later acceptance and is a
  limit of this one. The sealed subject remains available for that later run.

### 4. `facet-release-verdict-integrity`

Promise: a human-pass verdict is citable only when its artifact digest matches
`SHA256SUMS`, its candidate commit is in `HEAD`, its Tester is not the author,
and its real-agent acceptance is sealed. FAIL and UNPROVEN can never be
reported as PASS.

- Accountable non-author Tester: the Tester agent,
  `agent-716c1e0a-a1b5-400a-b87f-feb2a7d104ef`.
- Authoritative identity string:
  `Tester (agent-716c1e0a-a1b5-400a-b87f-feb2a7d104ef)`.
- `candidate.artifact_sha256` is the SHA-256 of the release folder's
  `SHA256SUMS`.
- The v0.0.3 prose verdict stays uncitable: no machine block was recorded at
  the time, and re-issuing it would be a new verdict, not a repair.

The verifier requires `--author` (or a committed `authors` list), accepts
exactly one ` ```uat-verdict ` block, and exits 0 PASS / 1 FAIL / 2 UNPROVEN.
`scripts/release-gate.mjs` forwards those codes and refuses any request to
report PASS for 1 or 2. Tests cover tampered artifact (1), missing verdict (1),
author Tester (2), unfinished acceptance (2) and both elevation refusals.

## What is still unproven

- No certifying run exists. Every run in CI is `--exploratory`, which always
  exits 2 and cannot certify anything.
- No human-pass verdict exists for v0.0.4. The Tester runs
  `docs/testing/instabox-uat.md` from a read-only clone.
- The media matrix has not run on arm64 yet.
- `scripts/uat.py` has not run in CI and is deferred to a later acceptance.
- The lifecycle baseline review is not confirmed; `release-harness lifecycle
  check` exits 2 with `[CONTRACT_MISSING]` until the operator selects and
  confirms a baseline review.

## Tester handoff

The Tester receives:

1. the four contract digests above;
2. the v0.0.4 release candidate commit SHA;
3. the built artifact folder with `SHA256SUMS` and its SHA-256;
4. the sealed run chain from the certifying runs.

`#40` closes only after the certifying run and the human-pass verdict exist.
Nothing here tags, releases or merges itself.

## Dry-run evidence

```text
$ npx release-harness validate
  All 10 artifacts are well-formed.
  Draft "facet-app-http-security" is ready to accept.
  Draft "facet-cli-core" is ready to accept.
  Draft "facet-offline-render-matrix" is ready to accept.
  Draft "facet-release-verdict-integrity" is ready to accept.
exit 0

$ npx release-harness accept --draft <name> --by "founder (@kayiik)" ...
  <digest>.contract.json
exit 0  (four times)

$ npx release-harness doctor
  Can anything be certified right now?
    yes -- 0a9f1704f29e… against binding "ci"
    yes -- 0a9f1704f29e… against binding "example"
    yes -- 5a10487cbf55… against binding "ci"
    yes -- 5a10487cbf55… against binding "example"
    yes -- 7e6d3e9813ef… against binding "ci"
    yes -- 7e6d3e9813ef… against binding "example"
    yes -- dea952cb202e… against binding "ci"
    yes -- dea952cb202e… against binding "example"
exit 0

$ npx release-harness lifecycle check
  accepted contracts    4
  [CONTRACT_MISSING] No accepted contract is selected.
exit 2
```

Exploratory runs on this host (Linux amd64, local media runtime):

```text
facet-cli-core                  8/8 passed   exit 2
facet-app-http-security         2/2 passed   exit 2
facet-offline-render-matrix     4/4 passed   exit 2
facet-release-verdict-integrity 8/8 passed   exit 2
```
