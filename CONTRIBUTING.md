# Contributing to Facet

Start with the smallest project that reproduces the behavior you want to
change. For a bug, include the operating system, architecture, `facet version`,
steps and expected result. Use synthetic inputs or media you can share.
For a feature, describe the user journey and how a reviewer can tell it works.
Read the [code of conduct](CODE_OF_CONDUCT.md) and use the
[private reporting guidance](SECURITY.md) for security concerns.

## Work locally

Use Go 1.26, Node.js 24, Python 3.12, FFmpeg and FFprobe. Run commands from
the repository root. Install the locked dependencies for the tests you run.

```sh
npm ci
npm ci --prefix remotion-composer
go test -short ./...
node --test "bin/*.test.js" "scripts/*.test.mjs"
python3 -m unittest discover -s scripts -p "test_*.py"
```

To build the App on Linux or macOS without changing your agent configuration,
run `NO_WIRE=1 scripts/dev.sh`. On Windows use `./scripts/dev.ps1 -NoWire`.
The development build downloads the pinned kernel and media dependencies.
See [Development](README.md#development) for integration test settings.

## Show what changed

- Add a regression test that fails on the old behavior. Cover refusal and
  cancellation when changing a provider or approval flow.
- For rendering changes, give the recipe and runtime versions, duration,
  frame size, frame rate and audio result. Check frames across the whole
  clip, including the first and last shots.
- List the commands you ran, what passed, and any skips or untested hosts.
  Keep provider calls and paid operations out of routine tests.
- Review the diff for tokens, local project paths, private media and generated
  files. Keep release credentials and private fixtures off the branch.

A pull request should explain the user-visible effect, the fix, and the
evidence that would let someone reproduce it. Follow the
[release checklist](docs/releases/release-checklist.md) before proposing a
tag. A passing development test does not certify a release artifact.
