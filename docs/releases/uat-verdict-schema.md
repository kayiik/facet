# UAT verdict schema

A release verdict is a person's account of running the shipped artifact. Until
2026 the account was prose only, so a reader had to trust that the prose named
the right commit and the right bytes. This schema adds one machine-readable
block to the same Markdown file, and `scripts/verify-uat-verdict.mjs` binds the
three things a reader would otherwise have to trust.

The prose stays the document. The block is what a tool can check.

## Where the block lives

`docs/releases/v<version>-uat.md`. The verifier takes the version from the
filename, so `v0.0.4-uat.md` must carry `"version": "0.0.4"`. There is exactly
one fenced ` ```uat-verdict ` block; a second block, or a block that does not
parse as JSON, is a FAIL.

The verifier also needs `--author` (or an `authors` list committed in the
block) to compare the Tester against the people who made the change. Without
either, the result is UNPROVEN.

## The block

```uat-verdict
{
  "version": "0.0.4",
  "verdict": "ships-with-caveats",
  "candidate": {
    "commit": "0123456789abcdef0123456789abcdef01234567",
    "artifact_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  },
  "tester": { "id": "A Person Who Did Not Author The Change", "is_author": false },
  "date": "2026-12-06",
  "fresh_home": true,
  "journeys": [
    { "id": "1", "name": "Install and first launch", "result": "pass" }
  ],
  "unbriefed_wrong_turns": [
    { "turn": "opened the host without the token", "observed": "401 with a readable page" }
  ],
  "real_agent_acceptance": {
    "status": "pass",
    "prompt": "Make a ten second film about the release.",
    "sealed_run": "run-20261206T120000-abcd"
  },
  "sealed_run": {
    "id": "run-20261206T120000-abcd",
    "manifest_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  },
  "caveats": ["No Windows host in this run."],
  "limits": ["The M1 QA gates did not run on the amd64 box."]
}
```

### Fields

| Field | Meaning | Verifier rule |
| --- | --- | --- |
| `version` | The release version, without `v`. | Must match the filename. |
| `verdict` | `ship`, `ships-with-caveats` or `do-not-ship`. | `do-not-ship` cannot be cited as acceptance (FAIL). |
| `candidate.commit` | The source commit the artifact was built from. | 40-character sha1, present in the repository and an ancestor of `HEAD`. |
| `candidate.artifact_sha256` | SHA-256 of the release folder's `SHA256SUMS`. | 64-character sha256; must equal the computed digest of the artifact folder, and every file named in `SHA256SUMS` must match. |
| `tester.id` | The person who ran the journey. | Non-empty, and must not equal `--author` or any entry in `authors`. |
| `tester.is_author` | The Tester's own declaration. | Must be `false`; `true` or absent is UNPROVEN. |
| `date` | The day the journey ran. | `YYYY-MM-DD`. |
| `fresh_home` | Whether the journey started from an empty HOME. | Must be `true`. |
| `journeys` | Seven to nine briefed app journeys. | Each needs `id`, `name` and `result` of `pass` or `fail`; any `fail` is a FAIL. |
| `unbriefed_wrong_turns` | At least two wrong turns the Tester tried without being told. | At least two entries with `turn` and `observed`. |
| `real_agent_acceptance` | One plain-English prompt the agent had to satisfy. | `status` must be `pass` (or `not_run` for UNPROVEN), and `prompt` and `sealed_run` must be non-empty. |
| `sealed_run.id` | The release-harness run that produced the sealed evidence. | Non-empty. |
| `sealed_run.manifest_sha256` | SHA-256 of that run's manifest. | 64-character sha256. |
| `caveats` | What a reader must know before trusting the ship verdict. | An array, possibly empty. |
| `limits` | What this run did not cover. | An array, possibly empty. |

## Why the artifact digest is `SHA256SUMS`

The verdict names one digest. Hashing the folder would make the value depend on
directory order; hashing one archive would ignore the other archives. Hashing
`SHA256SUMS` binds every file the release itself names, in one short value, and
`SHA256SUMS` travels with the release.

## The three bindings

The verifier is offline and read-only. Given files, it answers.

1. **Source.** `candidate.commit` must resolve in `--repo` and be `HEAD` or an
   ancestor of it. A commit that is not in the clone is a FAIL, not an
   UNPROVEN: the verdict names source the repository does not have.
2. **Bytes.** The artifact folder must contain `SHA256SUMS`; every listed file
   that is present must match, and every listed file must be present. The
   digest of `SHA256SUMS` must equal `candidate.artifact_sha256`. A mismatched
   file, a missing file, or a wrong digest is a FAIL.
3. **Person.** `tester.id` must differ from `--author` and from every entry in
   `authors`. A Tester who is the author is UNPROVEN — the verifier will not
   attribute a human pass to the person who made the change. Omitting
   `--author`, with no committed `authors` list in the verdict, is also
   UNPROVEN: without an author identity the comparison cannot be made, and an
   uncheckable claim is never a pass.

## Exit codes, and why they cannot be improved

The verifier follows the release-harness convention:

| Exit | Status | Meaning |
| --- | --- | --- |
| 0 | PASS | Every binding held and the verdict ships. |
| 1 | FAIL | The document or the artifact contradicts itself. |
| 2 | UNPROVEN | Something needed to establish the claim was absent or unusable. |

`scripts/release-gate.mjs` forwards these codes and refuses any request to
report PASS for 1 or 2. The invariant is that **FAIL and UNPROVEN can never
become PASS**, by an agent, an adapter, or a wrapper. The unit tests in
`scripts/verify-uat-verdict.test.mjs` and `scripts/release-gate.test.mjs` cover
the tampered artifact, the missing document, the author Tester, the unfinished
acceptance, and both elevation refusals.

## What is deliberately not checked

The verifier cannot know whether the Tester actually ran the journey, whether
the agent prompt was answered rather than recited, or whether the sealed run
happened on the claimed machine. Those are the things a second person and a
sealed run are for. The schema makes the claim precise; it does not make the
claim true.

The historical `docs/releases/v0.0.3-uat.md` stays prose only. Its artifact and
commit are no longer available locally, so a block added today could not be
honestly bound. Re-issuing it would be a new verdict, not a repair.
