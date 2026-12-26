# Facet

Facet is an audiovisual toolbox for terminal agents. Ask your agent to edit
footage, animate a scene, add narration or captions, or review a finished video.
Recipes give it ready-made scenes to start from.

## Install

Open your agent CLI and ask:

> Install Facet from https://github.com/kayiik/facet and connect it to this CLI
> so I can use it in any project. Keep approvals for paid tools and check that
> you can find a Facet recipe before you finish.

Facet has built-in setup for Claude Code, Codex, GitHub Copilot CLI, OpenCode v2
and Compa. Other agents can call the CLI directly or use the MCP server and
skill through their own setup.

[Installation and agent setup](docs/installation.md) ·
[OpenCode v2 walkthrough](docs/opencode.md) ·
[Published downloads](https://github.com/kayiik/facet/releases/latest)

## Use

Start an agent session in the folder where you want the result. Ask for
what you want to see:

> Use Facet to make an eight-second silent video of a paper village popping
> open. Find an existing papercraft recipe and save the MP4 in this project.

Your agent can find and install the recipe itself. User-level setup and installed
packs carry across projects, so you can open a fresh session in a different
folder and ask for a miniature 3D flythrough.

[Recipe examples](https://kayiik.github.io/facet/recipes.html) ·
[Local CLI walkthrough](docs/quickstart.md) ·
[Installation reference](docs/installation.md) ·
[Product scope](docs/agent-first.md)

## Development

See [Contributing](CONTRIBUTING.md), the [code of conduct](CODE_OF_CONDUCT.md) and [private reporting guidance](SECURITY.md).

Go 1.26, Node.js and Python 3.12. FFmpeg for the tool tests.

```sh
go build ./...
go test -short ./...
node --test "bin/*.test.js" "scripts/*.test.mjs"
python -m unittest discover -s scripts -p "test_*.py"
```

`scripts/dev.ps1` (Windows) and `scripts/dev.sh` build `facet` and
`facet-app` into `build/dev`, laid out like an installed runtime
(`bin/facet`, `bin/facet-app`, `kernel/compa-kernel`): the composer is
linked to this checkout and HyperFrames is installed with `facet install`.
This repo does not build Compa, so the dev scripts fetch the pinned
`compa-kernel` the release ships (SHA-256 verified, see
`scripts/fetch-compa-kernel.py`; run it alone with
`python3 scripts/fetch-compa-kernel.py --out build/dev`, or set
`FACET_APP_KERNEL` to your own). Then `build/dev/bin/facet-app --no-browser`
starts the App. They wire the build into Claude Code and OpenCode unless
you pass `-NoWire` (`NO_WIRE=1`).

The App is `cmd/facet-app`, with its packages in `internal/app`: `kernel`
(the agent engine, implemented with Compa's web channel and a stdio hook),
`toolkit` (runs `facet` for the App's own screens, only tools that cannot
charge and are read-only or local), `journeys` (projects, technical review
and review decisions) and `window` (the page and its API, on `127.0.0.1`
with a per-run token). It reaches Facet only through the `facet` command.
Its integration tests need a `compa-kernel` and a `facet`; without them they
are skipped:

```sh
FACET_APP_KERNEL=/path/to/compa-kernel FACET_APP_FACET=/path/to/facet go test ./internal/app/...
```

The small [App browser smoke suite](tests/app/README.md) also needs the
built `facet-app`. It uses the real products with a local scripted model
and provider, never a real API key. Run it with `npm run test:app`; manual
CI runs include it on Linux/Chromium. Normal PR/push runs are unchanged.

A release is both products for Windows, macOS and Linux on amd64 and arm64.
Build and check one from a clean checkout, into an empty folder outside it,
and install from it (here for Linux on amd64; `--targets` takes any of the
six):

```sh
python scripts/build-release.py --out "$HOME/facet-release" --targets linux/amd64
python scripts/verify-release.py --directory "$HOME/facet-release" --smoke
sh install.sh --mode core --distribution-dir "$HOME/facet-release"
```

The end-to-end test installs such a release with its own `install.sh` into a
clean Ubuntu container, wired into OpenCode with the default components, and
then, with no network, has OpenCode load the wiring and `facet` render and
review a video. It needs Docker and a linux build for Docker's architecture:

```sh
python scripts/uat.py --release "$HOME/facet-release"
```

The Release workflow builds every target from a `vX.Y.Z` tag on `main`,
installs the result on each platform, runs the end-to-end test, attests its
build provenance and drafts the GitHub release.

## License

Facet is licensed under
[AGPL-3.0-or-later](https://github.com/kayiik/facet/blob/main/LICENSE). See
[THIRD_PARTY_NOTICES.md](https://github.com/kayiik/facet/blob/main/THIRD_PARTY_NOTICES.md)
for third-party notices.
