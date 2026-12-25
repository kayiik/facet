# Changelog

All notable user-facing changes to Facet, newest first. The format follows
[Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), and versions
follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Each tagged
release also has longer notes in `docs/releases/`; this file is the source for
future release bodies.

Facet is a local-first video studio for CLI coding agents and the Facet App.
Your agent stays in charge of the model and asks before running any tool that
may charge a provider account.

## [Unreleased]

### Removed

- Removed the standalone foot-and-ball contact tool and unused demo bake.
  Replay packages can still verify legacy assertions when supplied.

- Removed the separate release certification lifecycle and milestone fixture
  locks. Release builds still verify manifests, installers, provenance and an
  installed render before preparing a draft for review.

### Added

- 3D scene tools on both the CLI and MCP routes: `scene3d_inspect` checks every declared asset against its real bytes and hash before playback (#166); `scene3d_prepare` fills asset digests from the project and validates playback readiness before writing (#170); and `scene3d_replay` verifies a portable offline replay package, or stages it for replay, refusing corrupt or missing assets before any renderer starts (#177).
- Static prop tools: `prop_create` makes a prop from a program or source file, and `prop_inspect` reads a GLB or mesh record, with optional welding for static meshes (#165, #167).
- Inspect imported motion bakes for duration, root motion, bone mapping, joint limits and contact.
- Adaptive scene cuts with editable landmarks, plus a per-frame extraction
  fallback when a multi-frame select returns nothing.
- A versioned 3D scene format with a validator, and optional 3D authoring
  tools that install independently of the render components.
- Software rendering for machines without a working GPU: Facet probes the
  renderer, applies SwiftShader CPU flags to Chromium, and keeps Windows
  profile and capture bounds isolated.
- Streamed render progress with a heartbeat and stage-named timeouts, so a long
  render reports where it is instead of going silent (#110, #97).
- Free-model detection and a test surface for extension and gateway providers,
  with provider rate limits reported honestly (#101).

### Changed

- `facet wire opencode` targets OpenCode v2. It registers the local MCP server
  and its paid-tool approval rules together and migrates legacy Facet-owned
  settings when rewiring the same config.
- Media runtimes move to Chrome 159, Remotion 4.0.549, Piper 1.9.1 and Compa 0.0.3; Three.js stays at r180 pending a visual baseline review (#162).
- MCP requests accept the legacy `input` alias for `audio_probe`, `scene_detect`, `silence_cutter` and `visual_qa`, and `subtitle_gen` reports its `cues.json` sidecar in artifacts with path, media type, size and SHA-256 (#173).
- Critic review guidance now runs the critic synchronously or with a bounded wait, and reads the review record from disk when a wait times out, stopping cleanly if the record is missing (#174).
- Pinned media runtimes move to FFmpeg and ffprobe 9.1 (from 9.0.2) and Node.js
  24.24.0 (from 24.18.0). CI installs them with `facet install` instead of
  package managers, and installs caption fonts explicitly on Linux.
- HyperFrames 0.10.40 and GSAP 3.15.1 support offline renders.
- GitHub Actions are pinned to commit SHAs, with dependency bumps for checkout,
  setup-go, configure-pages, upload-artifact and download-artifact (#150).

### Fixed

- MCP requests now normalize nested and case-variant keys against each tool's schema, refuse conflicting spellings by field location and both names before confinement or provider calls, and apply path checks case-insensitively (#173).
- `scene3d_prepare` now confines an empty or JSON-null `out_path` to the MCP server root instead of overwriting a draft outside it (#171).
- Replay package verification and staging refuse symlinks that escape the package or recipe tree, before hashing or creating a stage (#177).
- Captions: `font_size` is now pixels at the output height, position options
  are honoured, the documented `font_file` is used, and FFmpeg children get a
  `FONTCONFIG_PATH` so the pinned libass finds installed fonts (#98, #153).
- A single-cut film opens on a settled opening card instead of a flat frame 0
  (#91), and canvas output waits for a seek before sampling, checking frames at
  25% and 75% (#90).
- Output review reports an honest headline with a declared cue tolerance, and
  the frame-0 gate measures contrasting content instead of uniformity alone
  (#92, #99).
- Narration word timings are re-anchored to the measured onset of the first
  word (#93).
- Audio shorter than the video is padded instead of failing with a broken-pipe
  error (#106).
- HyperFrames renders pass the render subcommand in canvas dispatch (#112),
  keep `operation` out of Remotion composer props (#111), and mux requested
  audio without re-encoding the video (#113).
- The toolbox reports actionable Edge TTS network errors, the scaffold honours
  requested size and duration and vendors GSAP with its notice, and components
  resolve from the installed runtime under Facet's home.
- The installer reports a Node.js install without npm as missing, and
  `install.sh` fails loudly instead of continuing (#82).
- Every CLI command has uniform `--help` output, and search and trim fixes
  keep the default cut's pixel format, match the installed pack, and use
  consistent pin wording.

## [0.1.0] - 2026-12-09

### Fixed

- `canvas_compose` dispatches on the recipe's declared contract (remotion,
  hyperframes or canvas-frame) instead of assuming one runner (#79).
- The opening card is visible in frame 0 when the first cut fades in, so films
  no longer open on a blank frame (#80). Single-cut films still get a blank
  frame 0 as a known limit.
- Bottom captions end at 0.75h on 9:16, clear of the social overlay band
  (#81).
- A release cannot be tagged while an accepted contract lacks a confirmed
  review covering the candidate tree (#82).

### Changed

- Edge TTS synthesis works again after repairing the `speech.config`
  handshake, now covered by an App smoke test (#76).
- A cut without its own source falls back to the request top-level
  `input_path`; top-level audio, captions, subtitle path, width and height
  carry through to Remotion edit decisions (#74, #78).
- Launch-kinetic 0.1.1 and 0.1.2 ship from the recipe registry: GSAP 3.14.2 is
  vendored for offline renders, and the showcase demos pass all twelve
  objective review gates.

See [v0.1.0 notes](docs/releases/v0.1.0-notes.md).

## [0.0.4] - 2026-12-07

### Added

- Three JavaScript recipe contracts: remotion for React/TSX, hyperframes for
  HTML with GSAP installed locally, and canvas-frame for `renderFrame(ctx,
  state)` drawn through Chromium and FFmpeg.
- A recipe marketplace (`facet recipes search|info|install|list|remove|verify`)
  backed by kayiik/facet-recipes and verified by SHA-256, with five starter
  packs.
- Narration-driven choreography: a `cues.json` marker contract, a pace scalar,
  passage renders with `--from`/`--to`, opening posters and multi-aspect
  variants.
- The Director's Review Room: Point-to-Edit, A/B takes and Tweakpane knobs.
- A gflow seam with explicit provider and model selection, music generation and
  a `MediaProvider` plugin seam for other generators.
- Licensed sound effects and reference analysis.

### Changed

- Fast and Studio autonomy modes at intake, with paid-tool consent unchanged.
- Release certification uses release-harness contracts, sealed runs and
  non-AI adjudication (#40).

### Fixed

- All four v0.0.3 App caveats, each covered by a Playwright regression test
  (#46).
- Edge TTS synthesis works behind HTTPS proxies (#43).
- HyperFrames renders offline with a locally pinned GSAP (#45).
- CI tests the CLI bundle on Linux, macOS and Windows (#48).

See [v0.0.4 notes](docs/releases/v0.0.4-notes.md).

## [0.0.3] - 2026-12-05

`v0.0.3` is the first public release after `v0.0.1`. The unpublished `v0.0.2`
draft was retired and replaced by this release so the App conversation-stall fix
ships from day one.

### Added

- The built-in Facet App (`facet-app`): a local browser window that tracks
  projects from Brief through Final, checks tool readiness, configures the
  model and approves or denies paid tools.
- Self-managed media components: `facet setup`, `facet components` and
  `facet install` install and verify pinned, SHA-256-checked copies of FFmpeg,
  Node.js, headless Chromium, Remotion, HyperFrames and optional Piper, or
  reuse supported copies already on the machine.
- One-line user-level installers for Windows, macOS and Linux, with upgrade,
  verify and uninstall, backed by signed build provenance archives.
- Offline render verification on every release: install into a clean
  environment, then render and review a video with no network, plus the
  project site at kayiik.github.io/facet.

### Fixed

- Conversations no longer stall mid-reply: a deadlock stopped streamed replies
  and events reaching the browser, and Stop now cancels a running turn (#12).
- Browser-verified App guardrails cover project reload, keeping the API key out
  of the page and local API responses, blocking unauthenticated or
  cross-origin calls, requiring approval before paid tools, and cancelling
  streamed turns (#11).

See [v0.0.3 notes](docs/releases/v0.0.3-notes.md).

## [0.0.1] - 2026-10-09

### Added

- The Facet Toolkit: the `facet` command with 33 media tools that probe, edit,
  stitch, compose, narrate, caption, generate and review video, an advisory
  catalog of production routes, and an MCP server (`facet mcp`).
- The Facet Bundle: the `facet` skill, a `facet-<pack>` skill for each of seven
  production packs, and the `facet-creative` agent, installed into a CLI with
  `facet wire`.
- One-line installers for Windows, macOS and Linux that keep a per-user runtime
  under `~/.facet`.

[Unreleased]: https://github.com/kayiik/facet/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/kayiik/facet/compare/v0.0.4...v0.1.0
[0.0.4]: https://github.com/kayiik/facet/compare/v0.0.3...v0.0.4
[0.0.3]: https://github.com/kayiik/facet/compare/v0.0.1...v0.0.3
[0.0.1]: https://github.com/kayiik/facet/releases/tag/v0.0.1
