# Release checklist

This is the ordered procedure for cutting a Facet release. The order is the
point: it is the fix for #82. Do not reorder the steps, and do not tag while
step 6 fails.

## The four accepted contracts

| Proposition | Contract digest | Assertions |
| --- | --- | --- |
| `facet-cli-core` | `5a10487cbf5503710a6b925a2eb4eba37db19acbbfe8f19c614eb579b767e0c3` | 8 |
| `facet-app-http-security` | `7e6d3e9813efb673e23930cc4fd535566c766be923ce3595ea2e3c9256fc5983` | 2 |
| `facet-offline-render-matrix` | `dea952cb202edfb4bd72bd7a65862c36706ee86ffbf1398036f95596df0c2ef3` | 4 |
| `facet-release-verdict-integrity` | `0a9f1704f29e5f3d81bc3abad0efd457a5697138aa35f49194d8a71d1e30250f` | 8 |

Full proposition text: `docs/releases/release-harness-accepted.md`. The
contracts are immutable and named by their SHA-256; changing a promise means
accepting a new draft, which produces a new digest — and this checklist, the
gate script and the release workflow must be updated to name it.

## The order

### 1. Freeze the candidate commit

Decide the exact commit that will be tagged. Everything after this step is
about that tree, and any commit on top of it — even a docs-only change —
produces a new source digest and invalidates the reviews from step 4.

### 2. Start one review per accepted contract

From the candidate tree, with the harness CLI installed (`npm ci`, then
`npx --no-install release-harness`; pinned `@xibodev/release-harness`
`3.0.0-beta.1` in `package.json`):

```sh
release-harness review start <name> --base <previous covered head> --contract <digest>
```

`<previous covered head>` is the commit the latest confirmed reviews cover
(find it with `release-harness lifecycle status`, or in the last review
commit). The CLI resolves the exact source identities and the changed paths;
it does not infer semantic impact. Name the review after the release and the
contract, as the v0.0.4 reviews were named, e.g.
`v0.1.0-<candidate>-facet-cli-core`.

### 3. Author facts and impact

For each review, inspect the changed evidence and record, in the review file:

- factual observations under `facts` (observed, with the evidence source);
- one impact entry for **every** accepted assertion of that contract;
- one impact entry for every exact `requires` identity (currently none);
- advisory possible binding changes, and any unresolved questions.

An implementation change is a fact. "The proposition remains appropriate" is
a semantic judgment and belongs under impact/conclusion, never under `facts`.
Conclude `reuse_contract`, `rebind`, `reauthor`, or `block`. Only
`reuse_contract` (or a `rebind` that does not affect source) can clear the
gate; anything else stops the release.

Validate each review before going further:

```sh
release-harness review validate <name>
```

### 4. The operator confirms each review

```sh
release-harness review confirm <name> --by "<operator>"
```

`reuse_contract` requires attributable operator confirmation. An agent cannot
confirm on the operator's behalf, and "looks good", silence, or validation
passing is not confirmation. The confirmation is recorded in
`.release-harness/reviews/confirmed/<digest>.confirmation.json`, attributed
to the operator who took responsibility.

### 5. Commit the reviews in the candidate commit

The review files (`.release-harness/reviews/<name>.review.json` and the
confirmed copies under `.release-harness/reviews/confirmed/`) must be
committed **in the candidate commit itself**, before the tag. The shipped
source tree has to contain its own covering review: that is the whole of #82.

Committing the review files does not itself invalidate coverage: the source
digest excludes `.release-harness/reviews/` (verified: `2ae8915` and `cb94579`
share source digest `82a2470bdd4d…` although `cb94579` adds twelve review
files). Any other change does invalidate it.

Do not hand-edit a review file to force a pass, and do not backdate a review.
If the candidate moves after step 4 — a fix, a rebase, a docs touch-up — the
reviews no longer cover it: start again at step 2 with the new head as the
candidate (precedent: #69 re-confirmed all four reviews at `9db5cea` after a
docs-only change).

### 6. Run the gate locally — it must exit 0

```sh
bash scripts/release-lifecycle-check.sh
```

This runs `release-harness lifecycle check --contract <digest>` for every
accepted contract. Exit 0 for all four is required. If any exits 2, stop:
do not tag. The usual causes are `REVIEW_STALE` (the review does not cover
the current tree — go back to step 2), a missing review, or an unconfirmed
review (go back to step 4).

### 7. Tag, then push the tag

```sh
git tag vX.Y.Z <candidate-commit>
git push origin vX.Y.Z
```

The tag version must match `package.json`'s version (the release workflow
checks this). Only now does the release exist as a release.

### 8. Let the release workflow verify and stage

Pushing the tag starts `.github/workflows/release.yml`. Its first job,
`lifecycle`, re-runs the same gate (`scripts/release-lifecycle-check.sh`) on
the tagged tree and fails the release before building anything if coverage is
missing. The workflow then builds, smokes, runs UAT, and stages the files on
a draft release, which the operator publishes.

## Dry run

Before tagging a real release, prove the gate works both ways:

- **Local, failing path:** run `bash scripts/release-lifecycle-check.sh` at
  a commit with no covering review and confirm it exits non-zero.
- **Local, passing path:** run it at the candidate after step 5 and confirm
  it exits 0 for all four contracts.
- **Workflow dry run:** `gh workflow run release.yml` (workflow_dispatch)
  runs the same gate and build on the current branch without tagging,
  attesting, or drafting anything.

## Why this order exists (#82)

v0.0.4 was tagged at `2ae8915` ("make release archives reproducible") with no
review covering that tree. At that commit all four contracts exited 2:

```text
[REVIEW_STALE] Review source "primary" does not cover current source.
```

The confirmed baseline reviews only landed afterwards, in `cb94579`
("confirm four baseline lifecycle reviews for 2ae8915", PR #66), where the
same checks exit 0. The published tag could not be rewritten, so the shipped
v0.0.4 tree never contained its own covering review. Steps 5–7 make that
sequence impossible: the review is in the tree before the tag names it, and
step 8 re-checks it on the tagged tree.

## What is not enforced, and where

CI (`.github/workflows/ci.yml`) deliberately does **not** assert lifecycle
coverage on every push or PR. Any source change invalidates coverage by
design, and reviews are re-confirmed per release candidate by the operator,
not per commit — a CI gate would go red on every product PR and could only be
cleared by an operator confirmation of a tree that is not yet final. The
enforcement points are step 6 (local, before tagging) and the release
workflow's `lifecycle` job (on the tag, before building).
