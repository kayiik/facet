#!/usr/bin/env python3
"""Prove native media and lifecycle facts for an installed Facet (facet#133).

Run by scripts/smoke-installer.sh and scripts/smoke-installer.ps1 after the
smoke installed the pinned ffmpeg, node and browser components. It:

  * checks `facet components --json` reports those components installed and
    that every optional 3D authoring tool has a usable explanation whether it
    is unavailable on this platform or simply not installed;
  * fetches the pinned Scene Player recipe index and archive from the pinned
    facet-recipes commit, verifies both SHA-256 digests, serves only the
    rewritten index and archive from a loopback-only local server, installs
    scene-player 0.2.0 through that server, stops the server, and runs
    `facet recipes verify scene-player --json`;
  * verifies the portable replay fixture, stages its assets with the installed
    Scene Player recipe through `scene3d_replay`, renders a 1080x1920 1 second
    30 fps skinned clip through `canvas_compose` with a synthetic sine track
    (`audio_mode: replace`) and determinism checking;
  * reads the delivered MP4 with the installed ffprobe and ffmpeg: H.264/AAC
    streams, full decode, two decoded frames at different times with different
    bytes, and mean audio volume above -45 dB.

It leaves the rendered MP4 and project under --project for the caller's
uninstall-preservation check. Prints one-line facts and writes --summary JSON.
"""
import argparse
import hashlib
import http.server
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request

RECIPES_COMMIT = "201c5054c13f4c16eeaf689b4f894dd2b84d0a5e"
INDEX_URL = f"https://raw.githubusercontent.com/kayiik/facet-recipes/{RECIPES_COMMIT}/index.json"
INDEX_SHA256 = "9a8c130406a076b8542365201a53739ad3ab91170e01014662918c25cc61be22"
ARCHIVE_URL = f"https://raw.githubusercontent.com/kayiik/facet-recipes/{RECIPES_COMMIT}/dist/scene-player-0.2.0.zip"
ARCHIVE_SHA256 = "8f057616d610975e314003eb836c4a44ed8c78609a5de3821a3f4b04f3d4cba3"
PACK_ID = "scene-player"
PACK_VERSION = "0.2.0"
RECIPE_ID = "scene-player"
OPTIONAL_TOOLS = ("bonedry", "sculta", "hullyeah")


class SmokeError(Exception):
    pass


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def fetch_pinned(url, expected, label):
    last = None
    for attempt in range(3):
        try:
            request = urllib.request.Request(url, headers={"User-Agent": "facet-smoke/1"})
            with urllib.request.urlopen(request, timeout=60) as response:
                data = response.read()
        except Exception as error:  # network errors are retried; mismatches are not.
            last = error
            if attempt < 2:
                time.sleep(2 * (attempt + 1))
            continue
        got = sha256_bytes(data)
        if got != expected:
            raise SmokeError(f"{label} SHA-256 mismatch: got {got}, want {expected}")
        return data
    raise SmokeError(f"could not fetch {label} from {url}: {last}")


def host_target():
    if os.name == "nt":
        arch = (os.environ.get("PROCESSOR_ARCHITEW6432") or os.environ.get("PROCESSOR_ARCHITECTURE") or "").lower()
        return "windows/" + {"amd64": "amd64", "x86_64": "amd64", "arm64": "arm64"}.get(arch, arch or "unknown")
    system = {"linux": "linux", "darwin": "darwin"}.get(sys.platform, sys.platform)
    machine = os.uname().machine.lower()
    return system + "/" + {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64"}.get(machine, machine)


# Optional authoring tools whose pinned releases ship no build for a host.
# Their status must be "unavailable" with an explanation naming the host.
UNSUPPORTED_OPTIONAL_TOOLS = {
    "bonedry": {"windows/arm64"},
    "sculta": {"darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
    "hullyeah": {"darwin/amd64", "windows/arm64"},
}


def read_receipt(root):
    receipt = {}
    path = root / "install-receipt.tsv"
    if path.is_file():
        for line in path.read_text(encoding="utf-8").splitlines():
            fields = line.split("\t")
            if fields:
                receipt.setdefault(fields[0], fields[1] if len(fields) > 1 else "")
    return receipt


def facet_env(home):
    env = os.environ.copy()
    env["HOME"] = str(home)
    if os.name == "nt":
        env["USERPROFILE"] = str(home)
    # Isolate the smoke from any caller-supplied Facet state overrides.
    for key in ("FACET_HOME", "FACET_APP_HOME", "COMPA_HOME", "FACET_RECIPES_REGISTRY_URL"):
        env.pop(key, None)
    # A proxy must never intercept the loopback recipe server.
    for key in ("NO_PROXY", "no_proxy"):
        parts = [part.strip() for part in env.get(key, "").split(",") if part.strip()]
        for host in ("127.0.0.1", "localhost"):
            if host not in parts:
                parts.append(host)
        env[key] = ",".join(parts)
    return env


def run(command, args, *, cwd=None, timeout=120, env=None):
    full = [str(command), *[str(arg) for arg in args]]
    try:
        proc = subprocess.run(
            full, cwd=str(cwd) if cwd else None, env=env,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout,
        )
    except FileNotFoundError as error:
        raise SmokeError(f"{command} not found: {error}")
    except subprocess.TimeoutExpired:
        raise SmokeError(f"{os.path.basename(str(command))} timed out after {timeout}s")
    return proc.returncode, proc.stdout.decode("utf-8", "replace"), proc.stderr.decode("utf-8", "replace")


def failure_detail(out, err):
    """Describe a failed command from its JSON envelope and both streams."""
    parts = []
    out = out.strip()
    err = err.strip()
    if out:
        try:
            envelope = json.loads(out)
        except ValueError:
            parts.append(f"stdout: {out[-1500:]}")
        else:
            error = envelope.get("error") if isinstance(envelope, dict) else None
            if isinstance(error, dict):
                message = f"error {error.get('code', '')}: {error.get('message', '')}".strip()
                parts.append(message)
                details = error.get("details")
                if isinstance(details, dict):
                    for key in ("stderr", "output", "error"):
                        value = details.get(key)
                        if isinstance(value, str) and value.strip():
                            parts.append(f"{key}: {value.strip()[-1500:]}")
                if not details:
                    parts.append(f"envelope: {out[-1500:]}")
            else:
                parts.append(f"stdout: {out[-1500:]}")
    if err:
        parts.append(f"stderr: {err[-1500:]}")
    return " | ".join(parts) or "(no output)"


def run_checked(label, command, args, **options):
    code, out, err = run(command, args, **options)
    if code != 0:
        raise SmokeError(f"{label} exited {code}: {failure_detail(out, err)}")
    return out, err


def run_envelope(label, facet, args, **options):
    code, out, err = run(facet, args, **options)
    if code != 0:
        raise SmokeError(f"{label} exited {code}: {failure_detail(out, err)}")
    try:
        envelope = json.loads(out)
    except ValueError:
        raise SmokeError(f"{label} printed no JSON envelope: {out[-500:]}")
    if envelope.get("ok") is not True:
        error = envelope.get("error") or {}
        raise SmokeError(f"{label} returned ok=false: {error.get('code', '')} {error.get('message', '')}".strip())
    if not isinstance(envelope.get("result"), dict):
        raise SmokeError(f"{label} returned no result object")
    return envelope


def read_components(facet, env):
    envelope = run_envelope("facet components --json", facet, ["components", "--json"], env=env, timeout=120)
    components = {item.get("id"): item for item in envelope["result"].get("components", [])}
    return components


def check_components(components, host):
    for component_id in ("ffmpeg", "node", "browser"):
        component = components.get(component_id)
        if component is None:
            raise SmokeError(f"facet components did not report {component_id}")
        if component.get("state") != "installed":
            raise SmokeError(
                f"{component_id} is {component.get('state')!r}, not installed beside facet: {component.get('detail', '')}"
            )
        path = component.get("path") or ""
        if not path or not Path(path).is_file():
            raise SmokeError(f"{component_id} installed path is missing: {path!r}")
    optional = {}
    for component_id in OPTIONAL_TOOLS:
        component = components.get(component_id)
        if component is None:
            raise SmokeError(f"facet components did not report optional tool {component_id}")
        state = component.get("state")
        detail = (component.get("detail") or "").strip()
        unsupported = host in UNSUPPORTED_OPTIONAL_TOOLS[component_id]
        if unsupported:
            if state != "unavailable":
                raise SmokeError(
                    f"optional tool {component_id} is {state!r} on {host}, want unavailable with an explanation"
                )
            if "Facet has no" not in detail or "pinned release ships no build for this host" not in detail or host not in detail:
                raise SmokeError(f"unavailable optional tool {component_id} lacks a usable explanation: {detail!r}")
        elif state == "unavailable":
            raise SmokeError(f"optional tool {component_id} is unavailable on supported host {host}: {detail!r}")
        elif state == "missing":
            if "facet install" not in detail and "install with --force" not in detail:
                raise SmokeError(f"missing optional tool {component_id} lacks an install hint: {detail!r}")
        elif state not in ("installed", "system"):
            raise SmokeError(f"optional tool {component_id} has unexpected state {state!r}: {detail!r}")
        optional[component_id] = {
            "state": state,
            "detail": detail,
            "found": component.get("found"),
            "version": component.get("version"),
            "path": component.get("path"),
        }
    return optional


def install_pinned_recipe(facet, project, env):
    index_bytes = fetch_pinned(INDEX_URL, INDEX_SHA256, "pinned recipe index")
    archive_bytes = fetch_pinned(ARCHIVE_URL, ARCHIVE_SHA256, "pinned scene-player archive")
    index = json.loads(index_bytes.decode("utf-8"))
    packs = index.get("packs")
    if not isinstance(packs, list):
        raise SmokeError("pinned recipe index has no packs list")
    pack = next((item for item in packs if item.get("id") == PACK_ID), None)
    if pack is None:
        raise SmokeError("pinned recipe index does not list scene-player")
    if pack.get("version") != PACK_VERSION:
        raise SmokeError(f"pinned recipe index lists scene-player {pack.get('version')!r}, want {PACK_VERSION}")
    if str(pack.get("sha256", "")).lower() != ARCHIVE_SHA256:
        raise SmokeError("pinned recipe index scene-player sha256 does not match the pinned archive")

    archive_name = "scene-player-0.2.0.zip"

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            path = urllib.parse.urlsplit(self.path).path
            if path == "/index.json":
                body, content_type = self.server.index_bytes, "application/json"
            elif path == "/" + archive_name:
                body, content_type = self.server.archive_bytes, "application/zip"
            else:
                self.send_response(404)
                self.end_headers()
                return
            self.send_response(200)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, fmt, *args):
            return

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = None
    try:
        port = server.server_address[1]
        rewritten_index = dict(index)
        rewritten_pack = dict(pack)
        rewritten_pack["archive_url"] = f"http://127.0.0.1:{port}/{archive_name}"
        rewritten_index["packs"] = [rewritten_pack if item.get("id") == PACK_ID else item for item in packs]
        server.index_bytes = json.dumps(rewritten_index).encode("utf-8")
        server.archive_bytes = archive_bytes
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        out, err = run_checked(
            "facet recipes install scene-player",
            facet,
            ["recipes", "install", "--registry", f"http://127.0.0.1:{port}/index.json",
             "--version", PACK_VERSION, PACK_ID],
            cwd=project, env=env, timeout=120,
        )
        if f"{PACK_ID} {PACK_VERSION}" not in out:
            raise SmokeError(f"facet recipes install did not report {PACK_ID} {PACK_VERSION}: {out.strip()}")
    finally:
        server.shutdown()
        server.server_close()
        if thread is not None:
            thread.join(timeout=5)
    print(f"smoke-media: installed {PACK_ID} {PACK_VERSION} from pinned loopback registry "
          f"(index {INDEX_SHA256[:12]}..., archive {ARCHIVE_SHA256[:12]}...)")
    return out.strip(), err.strip()


def verify_recipe(facet, home, env):
    envelope = run_envelope(
        "facet recipes verify scene-player --json", facet,
        ["recipes", "verify", RECIPE_ID, "--json"], env=env, timeout=60,
    )
    result = envelope["result"]
    if result.get("ok") is not True or result.get("pack") != PACK_ID or result.get("version") != PACK_VERSION:
        raise SmokeError(f"recipe verify did not verify {PACK_ID} {PACK_VERSION}: {json.dumps(result)[:500]}")
    if result.get("problems"):
        raise SmokeError(f"recipe verify reported problems: {result['problems']}")
    expected_dir = home / ".facet" / "recipes" / f"{PACK_ID}@{PACK_VERSION}"
    if result.get("dir") and Path(result["dir"]).resolve() != expected_dir.resolve():
        raise SmokeError(f"recipe verify checked {result['dir']!r}, not {expected_dir}")
    checks = result.get("checks") or []
    required = ("receipt present", "archive SHA-256 matches the pin", f"recipe {RECIPE_ID} parses")
    missing = [name for name in required if name not in checks]
    if missing:
        raise SmokeError(f"recipe verify checks are incomplete (missing {missing}): {checks}")
    return checks


def raw_frame(ffmpeg, output, seconds, width, height):
    proc = subprocess.run(
        [str(ffmpeg), "-v", "error", "-i", str(output), "-ss", str(seconds), "-map", "0:v:0",
         "-frames:v", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "-"],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120,
    )
    if proc.returncode != 0 or len(proc.stdout) != width * height * 3:
        detail = proc.stderr.decode("utf-8", "replace").strip()[-500:]
        raise SmokeError(f"ffmpeg decoded no full frame at {seconds}s: {detail}")
    return proc.stdout


def inspect_and_decode(ffmpeg, ffprobe, output, width, height, total_frames):
    if not output.is_file():
        raise SmokeError(f"rendered output is missing: {output}")
    code, out, err = run(ffprobe, ["-v", "error", "-show_format", "-show_streams", "-of", "json", output], timeout=60)
    if code != 0:
        raise SmokeError(f"ffprobe exited {code}: {err.strip()[-1000:]}")
    try:
        facts = json.loads(out)
    except ValueError:
        raise SmokeError("ffprobe printed invalid JSON")
    streams = facts.get("streams") or []
    video = next((stream for stream in streams if stream.get("codec_type") == "video"), None)
    audio = next((stream for stream in streams if stream.get("codec_type") == "audio"), None)
    if video is None or audio is None:
        raise SmokeError("rendered file lacks a video or audio stream")
    if video.get("codec_name") != "h264" or video.get("width") != width or video.get("height") != height:
        raise SmokeError(f"unexpected video stream: {video.get('codec_name')} {video.get('width')}x{video.get('height')}")
    if video.get("avg_frame_rate") != "30/1":
        raise SmokeError(f"unexpected frame rate: {video.get('avg_frame_rate')!r}")
    if audio.get("codec_name") != "aac":
        raise SmokeError(f"unexpected audio codec: {audio.get('codec_name')!r}")
    try:
        duration = float(facts.get("format", {}).get("duration"))
    except (TypeError, ValueError):
        raise SmokeError("ffprobe reported no duration")
    if not math.isfinite(duration) or not 0.9 <= duration <= 1.2:
        raise SmokeError(f"unexpected duration: {duration}")
    code, _, err = run(ffmpeg, ["-v", "error", "-xerror", "-i", output, "-map", "0:v:0", "-map", "0:a:0", "-f", "null", "-"], timeout=120)
    if code != 0:
        raise SmokeError(f"ffmpeg full decode failed ({code}): {err.strip()[-1000:]}")

    first = raw_frame(ffmpeg, output, 0.1, width, height)
    later = raw_frame(ffmpeg, output, 0.6, width, height)
    frame_hashes = [sha256_bytes(first), sha256_bytes(later)]
    if frame_hashes[0] == frame_hashes[1]:
        raise SmokeError("decoded frames at 0.1s and 0.6s are identical; the skinned clip did not move")

    proc = subprocess.run(
        [str(ffmpeg), "-hide_banner", "-nostats", "-i", str(output), "-map", "0:a:0", "-vn",
         "-af", "volumedetect", "-f", "null", "-"],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120,
    )
    if proc.returncode != 0:
        raise SmokeError("ffmpeg volumedetect failed on the rendered soundtrack")
    match = re.search(r"mean_volume:\s*(-?\d+(?:\.\d+)?|-inf)\s*dB", proc.stderr.decode("utf-8", "replace"))
    if not match or match.group(1) == "-inf":
        raise SmokeError("ffmpeg volumedetect reported no measurable volume")
    mean_volume_db = float(match.group(1))
    if not math.isfinite(mean_volume_db) or mean_volume_db < -45:
        raise SmokeError(f"mean audio volume {mean_volume_db} dB is below -45 dB")

    return {
        "duration": duration,
        "bytes": output.stat().st_size,
        "sha256": sha256_file(output),
        "video": {
            "codec": video.get("codec_name"),
            "width": video.get("width"),
            "height": video.get("height"),
            "avg_frame_rate": video.get("avg_frame_rate"),
            "pix_fmt": video.get("pix_fmt"),
        },
        "audio": {
            "codec": audio.get("codec_name"),
            "sample_rate": audio.get("sample_rate"),
            "channels": audio.get("channels"),
        },
        "full_decode": True,
        "total_frames_expected": total_frames,
        "decoded_frame_sha256": frame_hashes,
        "decoded_frames_differ": True,
        "mean_volume_db": mean_volume_db,
        "min_mean_volume_db": -45,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--facet", required=True, type=Path)
    parser.add_argument("--home", required=True, type=Path)
    parser.add_argument("--root", required=True, type=Path)
    parser.add_argument("--fixture", required=True, type=Path)
    parser.add_argument("--project", required=True, type=Path)
    parser.add_argument("--summary", type=Path)
    args = parser.parse_args(argv)

    facet = args.facet.resolve()
    home = args.home.resolve()
    root = args.root.resolve()
    fixture = args.fixture.resolve()
    project = args.project.resolve()
    env = facet_env(home)

    host = host_target()
    receipt = read_receipt(root)
    executable_target = receipt.get("target") or host
    components = read_components(facet, env)
    optional = check_components(components, executable_target)

    project.mkdir(parents=True, exist_ok=True)
    install_pinned_recipe(facet, project, env)
    recipe_checks = verify_recipe(facet, home, env)
    recipe_dir = home / ".facet" / "recipes" / f"{PACK_ID}@{PACK_VERSION}" / RECIPE_ID
    recipe_manifest = recipe_dir / "recipe.json"
    if not recipe_manifest.is_file():
        raise SmokeError(f"installed recipe manifest is missing: {recipe_manifest}")
    manifest = json.loads(recipe_manifest.read_text(encoding="utf-8"))
    if manifest.get("id") != RECIPE_ID or manifest.get("version") != PACK_VERSION or manifest.get("contract") != "canvas-frame":
        raise SmokeError("installed scene-player manifest disagrees with the pinned recipe")

    package_path = fixture / "package.json"
    if not package_path.is_file():
        raise SmokeError(f"portable replay fixture is missing: {package_path}")
    artifacts = project / "artifacts"
    narration = project / "narration"
    renders = project / "renders"
    for directory in (artifacts, narration, renders):
        directory.mkdir(parents=True, exist_ok=True)
    stage_dir = project / "stage-replay"
    if stage_dir.exists():
        raise SmokeError(f"staging directory already exists: {stage_dir}")

    replay_request = {
        "package_path": str(package_path),
        "recipe_dir": str(recipe_dir),
        "stage_dir": str(stage_dir),
    }
    replay_input = artifacts / "replay.json"
    replay_input.write_text(json.dumps(replay_request, indent=2) + "\n", encoding="utf-8")
    replay_envelope = run_envelope(
        "facet tools run scene3d_replay", facet,
        ["tools", "run", "scene3d_replay", "--input", str(replay_input)],
        cwd=project, env=env, timeout=180,
    )
    if replay_envelope.get("execution", {}).get("network") is not False:
        raise SmokeError("scene3d_replay did not report a local, network-free execution")
    replay = replay_envelope["result"]
    if replay.get("verified") is not True or replay.get("staged") is not True:
        raise SmokeError("scene3d_replay did not verify and stage the portable package")
    if replay.get("playback_ready") is not True:
        raise SmokeError("scene3d_replay did not report playback_ready")
    if replay.get("replay_deterministic") is not True:
        raise SmokeError("scene3d_replay reported non-deterministic replay")
    contact = replay.get("contact") or {}
    if contact.get("clean") is not True or contact.get("deterministic") is not True:
        raise SmokeError(f"scene3d_replay contact check failed: {contact.get('problems')}")
    ready_clips = [clip for clip in replay.get("clips") or [] if clip.get("playback_ready") is True]
    if not ready_clips:
        raise SmokeError("scene3d_replay reported no playback-ready skinned clip")
    renders_spec = replay.get("renders") or []
    clip_spec = next((item for item in renders_spec if item.get("kind") == "clip" and item.get("asset_id") == "motion"), None)
    if clip_spec is None:
        raise SmokeError("scene3d_replay returned no skinned clip render specification")
    if Path(replay.get("stage_dir", "")).resolve() != stage_dir.resolve():
        raise SmokeError(f"scene3d_replay staged into {replay.get('stage_dir')!r}, not {stage_dir}")

    ffmpeg = root / "dependencies" / "ffmpeg" / "bin" / ("ffmpeg.exe" if os.name == "nt" else "ffmpeg")
    ffprobe = root / "dependencies" / "ffmpeg" / "bin" / ("ffprobe.exe" if os.name == "nt" else "ffprobe")
    if not ffmpeg.is_file() or not ffprobe.is_file():
        raise SmokeError(f"pinned ffmpeg/ffprobe are missing under {ffmpeg.parent}")
    tone = narration / "tone.wav"
    run_checked(
        "ffmpeg synthetic tone", ffmpeg,
        ["-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=523:sample_rate=48000:duration=1",
         "-ac", "2", str(tone)],
        timeout=60,
    )

    width, height, fps, duration, total_frames = 1080, 1920, 30, 1, 30
    output = renders / "skinned.mp4"
    render_request = {
        "operation": "render",
        "recipe_dir": str(stage_dir),
        "width": width,
        "height": height,
        "fps": fps,
        "duration": duration,
        "props": clip_spec.get("props") or {"model": "assets/motion.glb", "clip": "kick", "scale": "preserve", "look": "cyan-grid"},
        "audio_mode": "replace",
        "audio_path": str(tone),
        "determinism_check": True,
        "timeout_seconds": 180,
        "output_path": str(output),
    }
    render_input = artifacts / "render.json"
    render_input.write_text(json.dumps(render_request, indent=2) + "\n", encoding="utf-8")
    render_envelope = run_envelope(
        "facet tools run canvas_compose", facet,
        ["tools", "run", "canvas_compose", "--input", str(render_input)],
        cwd=project, env=env, timeout=330,
    )
    if render_envelope.get("execution", {}).get("network") is not False:
        raise SmokeError("canvas_compose did not report a local, network-free execution")
    render = render_envelope["result"]
    if render.get("ok") is not True or render.get("contract") != "canvas-frame" or render.get("recipe") != RECIPE_ID:
        raise SmokeError(f"canvas_compose rendered the wrong route: {render.get('contract')!r} {render.get('recipe')!r}")
    if render.get("audio_mode") != "replace":
        raise SmokeError(f"canvas_compose reported audio_mode {render.get('audio_mode')!r}, want replace")
    if (render.get("width"), render.get("height"), render.get("fps"), render.get("duration"),
            render.get("total_frames"), render.get("rendered_frames")) != (width, height, fps, duration, total_frames, total_frames):
        raise SmokeError("canvas_compose render facts disagree with the request")
    if Path(render.get("output", "")).resolve() != output.resolve():
        raise SmokeError(f"canvas_compose reported output {render.get('output')!r}, not {output}")
    determinism = render.get("determinism_check") or {}
    if determinism.get("passed") is not True or not determinism.get("frames") or not all(
            item.get("match") is True for item in determinism.get("frames", [])):
        raise SmokeError("canvas_compose determinism check did not pass")
    frame_hashes = render.get("frame_hashes") or []
    if len(frame_hashes) != total_frames:
        raise SmokeError(f"canvas_compose reported {len(frame_hashes)} frame hashes, want {total_frames}")
    distinct_frames = {item.get("sha256") for item in frame_hashes}
    if len(distinct_frames) < 10:
        raise SmokeError(f"the skinned clip has only {len(distinct_frames)} distinct frames; no real motion")
    poster = render.get("poster_check") or {}
    if poster.get("settled") is not True or not (poster.get("distinct_colors") or 0) > 1:
        raise SmokeError(f"the skinned clip poster is blank or unsettled: {poster}")

    media = inspect_and_decode(ffmpeg, ffprobe, output, width, height, total_frames)
    summary = {
        "facet": str(facet),
        "host": host,
        "executable_target": receipt.get("target"),
        "revision": receipt.get("commit"),
        "components": {
            component_id: {
                "state": components[component_id].get("state"),
                "found": components[component_id].get("found"),
                "path": components[component_id].get("path"),
            }
            for component_id in ("ffmpeg", "node", "browser")
        },
        "optional_tools": optional,
        "recipe": {
            "pack": PACK_ID, "version": PACK_VERSION, "sha256": ARCHIVE_SHA256,
            "recipe_dir": str(recipe_dir), "checks": recipe_checks,
        },
        "replay": {
            "verified": True, "staged": True, "replay_deterministic": True,
            "contact_clean": True, "poses": len(replay.get("poses") or []),
            "ready_clips": [clip.get("id") for clip in ready_clips],
            "stage_dir": str(stage_dir),
        },
        "render": {
            "output": str(output),
            "contract": render.get("contract"),
            "recipe": render.get("recipe"),
            "audio_mode": render.get("audio_mode"),
            "width": width, "height": height, "fps": fps, "duration": duration,
            "total_frames": total_frames,
            "distinct_frame_hashes": len(distinct_frames),
            "determinism_frames": len(determinism.get("frames") or []),
            "poster_check": poster,
            "media": media,
        },
    }
    if args.summary:
        args.summary.parent.mkdir(parents=True, exist_ok=True)
        args.summary.write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")

    print("smoke-media: components ffmpeg, node, browser installed beside facet")
    for component_id in OPTIONAL_TOOLS:
        item = optional[component_id]
        print(f"smoke-media: optional tool {component_id}: state={item['state']} detail={item['detail']}")
    print(f"smoke-media: recipe {PACK_ID} {PACK_VERSION} verified ({len(recipe_checks)} checks)")
    print(f"smoke-media: scene3d_replay verified, staged, deterministic, contact_clean, "
          f"playback_ready_clips={','.join(summary['replay']['ready_clips'])}")
    print(f"smoke-media: skinned render {width}x{height} {fps}fps {total_frames} frames "
          f"h264/aac sha256={media['sha256']} distinct_frames={len(distinct_frames)} "
          f"determinism_frames={len(determinism.get('frames') or [])} "
          f"mean_volume_db={media['mean_volume_db']:.2f} decoded_frames_differ={media['decoded_frames_differ']}")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except SmokeError as error:
        print(f"smoke-media: {error}", file=sys.stderr)
        sys.exit(1)
