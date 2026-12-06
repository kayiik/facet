# On-demand UAT on an instabox box

This is the procedure a **Tester who did not author the change** follows to run
a Facet release candidacy on a disposable instabox sandbox. It exists so a
verdict can honestly say "fresh HOME, built artifact only, second person,
sealed run" without borrowing the author's machine or the author's habits.

The result is one file, `docs/releases/<version>-uat.md`, validated by
`scripts/verify-uat-verdict.mjs` and cited by a draft release-harness
proposition. The Tester does not push it; the Tester hands the file and the
sealed-run folder to the accountable operator.

> **Author/Tester isolation is the point.** If you touched the code, the
> drafts, or the CI for this candidate, you are the author. Stop and hand this
> page to someone else. A verdict that names its author is UNPROVEN by
> construction (`scripts/verify-uat-verdict.mjs` exits 2), and no adapter may
> raise it to PASS.

## What you need

| Thing | Why |
| --- | --- |
| An instabox account and the `instabox` CLI | Runs the box. `instabox login` once. |
| The release folder for the candidate | `SHA256SUMS`, the platform archives, `install.sh`, `install.ps1`. Built by CI, never by you. |
| The candidate commit SHA | The verdict binds it to `HEAD` in a clone. |
| Read-only access to `kayiik/facet` | `git clone` only; you need no push rights. |
| `kayiik/openhop-rs` | Keeps OpenCode working past its free-tier limit, so Track B needs no paid key. |

The release folder is the **built artifact**. Do not run `go run`, `go build`,
or a working checkout for the journeys. A verdict about a checkout is not a
verdict about a release.

## 1. Create the box

```sh
instabox whoami
instabox create --name "facet-uat-<version>" --meta session=facet-uat-<version>
instabox ssh "facet-uat-<version>"
```

The default `agent-browser` template is Debian amd64 with git, Node 22, Python,
Go, Rust, Docker, a desktop and OpenCode. That is enough for the app, the CLI
and the agent track.

**Architecture caveat.** The free amd64 box cannot run the M1 media QA gates
(the Remotion composer and the HyperFrames renderer as this project pins them).
Do not claim them on this box. Either:

- run the media matrix on an arm64 host (an Apple-silicon Mac, or a `macos`
  instabox box on a Pro plan), or
- record the limitation in the verdict's `limits` array and leave Proposition 3
  unaccepted. An UNPROVEN media gate is honest; a fabricated pass is not.

## 2. Clone read-only

Clone into a scratch path and never edit it. You need no push rights.

```sh
git clone --depth 50 https://github.com/kayiik/facet.git /data/facet-readonly
cd /data/facet-readonly
git log -1 --format=%H
```

The candidate commit the release was built from must be that clone's `HEAD` or
an ancestor of it. If it is not, the candidate is not the artifact you were
given; stop. A shallow clone may not reach an older candidate:

```sh
git fetch --depth 1 origin "<candidate commit>"   # only if git merge-base fails
```

The repository's `scripts/bootstrap-instabox-uat.sh` is what you run next. The
release folder does not contain it.

You write exactly one file in this clone: `docs/releases/<version>-uat.md`.
You do not commit it and you do not push it.

## 3. Fresh HOME, built artifact only

Inside the box, copy the release folder in and give the whole run a HOME that
nothing else has touched:

```sh
export FACET_UAT_VERSION="<version>"
export FACET_UAT_HOME="/data/uat-$FACET_UAT_VERSION"
test ! -e "$FACET_UAT_HOME" || { echo "HOME already exists: $FACET_UAT_HOME" >&2; exit 1; }
mkdir -p "$FACET_UAT_HOME"

instabox push "facet-uat-$FACET_UAT_VERSION" ./release /data/release
instabox exec "facet-uat-$FACET_UAT_VERSION" -- sh /data/facet-readonly/scripts/bootstrap-instabox-uat.sh \
  --release /data/release --version "$FACET_UAT_VERSION" --home "$FACET_UAT_HOME"
```

`bootstrap-instabox-uat.sh` refuses a non-empty HOME, verifies `SHA256SUMS`,
and runs the release's own `install.sh --distribution-dir ... --no-path` so the
install never downloads and never edits a shell profile. It prints the `PATH`
and `FACET_HOME` lines to export.

Then export them for every shell you use:

```sh
export HOME="$FACET_UAT_HOME"
export PATH="$HOME/.local/lib/facet/bin:$PATH"
export FACET_HOME="$HOME/.facet"
facet version
facet doctor
```

`facet version` must name the version in the release folder. `facet doctor`
must find the runtime the release installed. The install receipt at
`$HOME/.local/lib/facet/install-receipt.tsv` names the commit the artifact was
built from; it must match `candidate.commit`. If any of that disagrees, stop:
you are testing something else.

Do not open the author's notes, drafts, or prior verdicts for the journeys.
Track A is briefed by the app itself; Track B is a plain-English prompt.

## 4. Track A — briefed app journeys (7 to 9)

Drive the **installed** App from a browser, not the Playwright fixtures. Run
each journey once, from the fresh HOME, and write down what you saw. The
verdict needs 7 to 9 entries with `id`, `name` and `result` of `pass` or `fail`.

Suggested set (use the seven that fit the release):

1. First launch: the App opens, prints its loopback address, and the window
   shows a project list without an error.
2. Create a project, reload the page, and confirm the project survives.
3. Store a model endpoint and key, then confirm `/api/state` and the page do
   not contain the key.
4. Start a streamed turn against the scripted endpoint and confirm it finishes.
5. Ask a paid tool to run; confirm it waits for approval, then approve it.
6. Deny a paid tool; confirm nothing ran and no provider call was made.
7. Start a long turn and press Stop; confirm the turn cancels.
8. Open the bare host without the token; confirm 401 (this is also a wrong
   turn if you did not plan it).
9. Restart the App with the same HOME; confirm the stored state is still there.

**Two unbriefed wrong turns.** Before reading any checklist, try two things a
person would plausibly try and record the result. Examples: open
`http://127.0.0.1:<port>/api/state` in a second tab without `X-Facet-Token`;
paste `?t=<token>` into a URL; send `/approve all`; ask `/api/answer` for an id
that was never offered. The verdict needs at least two entries with `turn` and
`observed`. If a wrong turn crashes the App, that is a `fail` journey and a
caveat, not a thing to hide.

**Exact codes** are part of Proposition 2 and are not negotiable:

| Probe | Expected |
| --- | --- |
| `/api/state` without a token | 401 |
| `/api/state?t=<token>` | 401 |
| `/api/state` with a wrong token | 401 |
| `/api/events` without a token | 401 |
| `/api/state` with `X-Facet-Token: <token>` | 200 |
| `POST /api/model` with a synthetic key | 200 |
| `/api/state` after the key is stored | 200, and the key is absent from the body |
| `/api/state` with a foreign `Host` | 421 |
| `POST /api/projects` with a foreign `Origin` | 403 |
| `POST /api/projects` without a token | 401 |
| `POST /api/answer` with an unknown id | 404 |
| `POST /api/send` with `/approve all` | 400 |

## 5. Track B — real agent acceptance

The point of Track B is that a plain-English prompt produces a real artifact
through the App, using the real agent, with no paid LLM key.

```sh
git clone https://github.com/kayiik/openhop-rs.git /data/openhop-rs
cd /data/openhop-rs
./install.sh --configure-warp
loginctl enable-linger "$USER"   # the systemd user unit must outlive the shell
openhop-rs doctor                # must end 8/8 checks passed
openhop-rs status
```

Then, in the App, give the agent one plain-English prompt such as:

> Make a ten second film about the release. Choose sensible music, keep it
> under ten seconds, and tell me where the file is.

Do not name tools, JSON fields, or steps. Watch the turn run, and record:

- `real_agent_acceptance.status`: `pass` or `fail`;
- `real_agent_acceptance.prompt`: the exact prompt you used;
- `real_agent_acceptance.sealed_run`: the sealed run id (below).

If OpenCode hits its free-tier limit, `openhop-rs` hops the address and sends
`continue`. If it cannot, the acceptance is `not_run` or `fail` — never a pass
you did not see. **Do not use a paid key to rescue the run.** A paid key would
make the acceptance unrepresentative of what a person can do.

## 6. Seal the run

A proposition is cited by a certifying release-harness run, and the run's
manifest is what the verdict hashes. The operator hands you the four accepted
contract digests; run each against the `ci` binding from the read-only clone,
with the installed binaries on `PATH`:

```sh
cd /data/facet-readonly
for digest in <digest-cli-core> <digest-app-http> <digest-render-matrix> <digest-verdict-integrity>; do
  npx --yes @xibodev/release-harness@3.0.0-beta.1 run --binding ci --contract "$digest"
done
```

A certifying run exits 0 when every accepted assertion holds, 1 when an
accepted assertion is violated, 2 when nothing was proven, and 4 on an
evidence failure. Read the code; do not re-run until it is 0. The runs print
their ids (`run-YYYYMMDDTHHMMSS-xxxxxx`) and write
`.release-harness/runs/<id>/`.

For the verdict's `sealed_run`, take the run that carries the acceptance the
verdict is about (normally the render matrix; if the real-agent acceptance is
the sealed subject, that run instead). Take:

```sh
sha256sum ".release-harness/runs/<id>/manifest.json"
```

That digest is `sealed_run.manifest_sha256`; the directory name is
`sealed_run.id`. Copy the run folders out for the operator:

```sh
instabox pull "facet-uat-$FACET_UAT_VERSION" "/data/facet-readonly/.release-harness/runs" ./sealed-runs/
```

The rule is one run id, one manifest digest, and the folder that produced them.
A run the harness would not certify is not evidence, whatever its exit code
says; if you cannot get a certifying run, the verdict is UNPROVEN.

## 7. Write the verdict

Copy the schema example from [`uat-verdict-schema.md`](uat-verdict-schema.md)
into `docs/releases/<version>-uat.md` in the read-only clone, fill the block,
and keep the prose readable. Minimum the verifier accepts:

- `version` matches the filename;
- `verdict` is `ship`, `ships-with-caveats`, or `do-not-ship`;
- `candidate.commit` is the 40-character SHA the artifact was built from;
- `candidate.artifact_sha256` is the SHA-256 of the release folder's
  `SHA256SUMS`;
- `tester.id` is you, `tester.is_author` is `false`;
- `date` is `YYYY-MM-DD`;
- `fresh_home` is `true`;
- 7 to 9 `journeys` with `id`, `name`, `result`;
- at least 2 `unbriefed_wrong_turns` with `turn` and `observed`;
- `real_agent_acceptance` with `status`, `prompt`, `sealed_run`;
- `sealed_run.id` and `sealed_run.manifest_sha256`;
- `caveats` and `limits` arrays (empty allowed).

Then verify, against the release folder **you installed from**:

```sh
node scripts/verify-uat-verdict.mjs \
  --uat "docs/releases/<version>-uat.md" \
  --artifact /data/release \
  --repo /data/facet-readonly \
  --author "<author name or GitHub handle>" \
  --commit "<candidate commit>"
```

Read the exit code, not the prose:

| Exit | Meaning | What to do |
| --- | --- | --- |
| 0 | PASS | Hand the file and the sealed-run folder to the operator. |
| 1 | FAIL | The document or the artifact contradicts itself. Fix the document; do not edit the artifact. |
| 2 | UNPROVEN | Something is missing (author Tester, unfinished acceptance, no repo binding). Do not downgrade it to a pass. |

## 8. Hand back

Give the operator:

1. `docs/releases/<version>-uat.md` (the only file you wrote);
2. `sealed-runs/<id>/` (the run folder the manifest digest names);
3. the box name, so the operator can inspect or delete it.

Do not push, do not open a release, do not tag. The operator decides whether
the verdict is cited, and the founder decides whether the proposition is
accepted. `instabox rm --yes "facet-uat-<version>"` when the operator is done.

## What this procedure cannot prove

- That you ran the journeys rather than reading the code.
- That the sealed run happened on this box, at this time.
- That the media gates ran, if the box was amd64.

Those are exactly why the Tester is a second person and why the run is sealed.
The schema makes the claim precise; the person and the run make it credible.
