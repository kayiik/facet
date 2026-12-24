#!/usr/bin/env python3
"""Regenerate the #126 motion-bake fixture with pinned BoneDry 0.2.0.

    BONEDRY=/path/to/bonedry python3 fixtures/motion-bake/generate.py

Steps, all deterministic and offline once BoneDry is installed
(`facet install bonedry` puts it under the runtime dependencies):

1. Isolate the prepared kick clip from fixtures/human-motion/hero.gltf
   (BoneDry's load_anim takes a clip's first animation, and only GLB).
2. Axis-rotate it into BoneDry's biped convention. The fixture rig is
   lateral-X / forward-+Z with root "hips"; BoneDry's biped is
   lateral-Z / forward-+X with root "pelvis". Without the rotation
   (x, y, z) -> (z, y, -x) the retargeted bake is turned 90 degrees
   and the plant foot lands half a metre from the prepared position.
3. Retarget onto BoneDry's partner biped with kick.bd, strict lint.
4. Convert the exported .glb to text .gltf (embedded base64 buffer)
   so the committed bake is reviewable and hashable like hero.gltf.
5. Bake Facet's contact correction into
   retargeted-kick-contact-locked.gltf: the raw bake's plant foot
   slides 0.062 m, so every joint's translation keys gain the
   per-key root offset that pins foot_L and rests it at 0.05 m.
   This mirrors scene3d.BakeContactLock (the Go test regenerates
   the file byte-for-byte and measures the delivered action);
   the raw retargeted-kick.gltf stays as the failing control.
6. Render side-by-side.svg: prepared kick vs retargeted kick with
   Facet's contact lock applied, sampled at the same times.
7. Write manifest.json with provenance and SHA-256 per asset.

The Go test in internal/scene3d/motion_test.go is the authority on
the measured values; this script only produces the inputs.
"""
import base64
import hashlib
import json
import math
import os
import struct
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
HERO = os.path.join(REPO, "fixtures", "human-motion", "hero.gltf")


def pack_glb(gltf, buf):
    gltf = dict(gltf)
    gltf["buffers"] = [{"byteLength": len(buf)}]
    js = json.dumps(gltf).encode()
    js += b" " * ((4 - len(js) % 4) % 4)
    binp = bytes(buf) + b"\x00" * ((4 - len(buf) % 4) % 4)
    return (
        struct.pack("<III", 0x46546C67, 2, 12 + 8 + len(js) + 8 + len(binp))
        + struct.pack("<II", len(js), 0x4E4F534A)
        + js
        + struct.pack("<II", len(binp), 0x004E4942)
        + binp
    )


def unpack_glb(data):
    ln = struct.unpack("<I", data[12:16])[0]
    gltf = json.loads(data[20 : 20 + ln])
    off = 20 + ln
    bln = struct.unpack("<I", data[off : off + 4])[0]
    return gltf, data[off + 8 : off + 8 + bln]


def qmul(a, b):
    x1, y1, z1, w1 = a
    x2, y2, z2, w2 = b
    return (
        w1 * x2 + x1 * w2 + y1 * z2 - z1 * y2,
        w1 * y2 - x1 * z2 + y1 * w2 + z1 * x2,
        w1 * z2 + x1 * y2 - y1 * x2 + z1 * w2,
        w1 * w2 - x1 * x2 - y1 * y2 - z1 * z2,
    )


def prepared_kick_glb():
    """Hero kick clip only, axis-rotated into BoneDry convention."""
    gltf = json.load(open(HERO))
    buf = bytearray(base64.b64decode(gltf["buffers"][0]["uri"].split(",", 1)[1]))

    def accessor(i):
        a = gltf["accessors"][i]
        bv = gltf["bufferViews"][a["bufferView"]]
        comp = {"SCALAR": 1, "VEC3": 3, "VEC4": 4}[a["type"]]
        base = bv.get("byteOffset", 0) + a.get("byteOffset", 0)
        vals = [
            list(struct.unpack_from("<" + "f" * comp, buf, base + k * 4 * comp))
            for k in range(a["count"])
        ]
        return comp, base, vals

    def write(i, vals):
        comp, base, _ = accessor(i)
        for k, v in enumerate(vals):
            struct.pack_into("<" + "f" * comp, buf, base + k * 4 * comp, *v)

    s = math.sin(math.pi / 4)
    r, ri = (0, s, 0, s), (0, -s, 0, s)  # rotation about Y: (x,y,z)->(z,y,-x)
    rot_v = lambda v: [v[2], v[1], -v[0]]
    rot_q = lambda q: list(qmul(r, qmul(q, ri)))
    for node in gltf["nodes"]:
        if "translation" in node:
            node["translation"] = rot_v(node["translation"])
        if "rotation" in node:
            node["rotation"] = rot_q(node["rotation"])
        node.pop("mesh", None)
        node.pop("skin", None)
    gltf["animations"] = [a for a in gltf["animations"] if a["name"] == "kick"]
    for anim in gltf["animations"]:
        for ch in anim["channels"]:
            out = anim["samplers"][ch["sampler"]]["output"]
            _, _, vals = accessor(out)
            if ch["target"]["path"] == "translation":
                write(out, [rot_v(v) for v in vals])
            elif ch["target"]["path"] == "rotation":
                write(out, [rot_q(v) for v in vals])
    for key in ("meshes", "skins", "materials"):
        gltf.pop(key, None)
    return pack_glb(gltf, buf)


# --- minimal FK sampler, mirroring internal/scene3d/motion.go ---

def load_motion(path):
    if path.endswith(".glb"):
        return unpack_glb(open(path, "rb").read())
    gltf = json.load(open(path))
    return gltf, base64.b64decode(gltf["buffers"][0]["uri"].split(",", 1)[1])


def sample(gltf, buf, clip, t):
    names = [n.get("name") for n in gltf["nodes"]]
    parent = {}
    for i, n in enumerate(gltf["nodes"]):
        for c in n.get("children", []):
            parent[c] = i

    def accessor(i):
        a = gltf["accessors"][i]
        bv = gltf["bufferViews"][a["bufferView"]]
        comp = {"SCALAR": 1, "VEC3": 3, "VEC4": 4}[a["type"]]
        base = bv.get("byteOffset", 0) + a.get("byteOffset", 0)
        return [
            struct.unpack_from("<" + "f" * comp, buf, base + k * 4 * comp)
            for k in range(a["count"])
        ]

    local = {
        i: (tuple(n.get("translation", (0, 0, 0))), tuple(n.get("rotation", (0, 0, 0, 1))))
        for i, n in enumerate(gltf["nodes"])
    }
    anim = [a for a in gltf["animations"] if a["name"] == clip][0]
    for ch in anim["channels"]:
        sampler = anim["samplers"][ch["sampler"]]
        ts = [x[0] for x in accessor(sampler["input"])]
        vs = accessor(sampler["output"])
        if t <= ts[0]:
            v = vs[0]
        elif t >= ts[-1]:
            v = vs[-1]
        else:
            k = max(i for i in range(len(ts) - 1) if ts[i] <= t)
            f = (t - ts[k]) / (ts[k + 1] - ts[k])
            if ch["target"]["path"] == "rotation":
                a, b = vs[k], vs[k + 1]
                dot = sum(x * y for x, y in zip(a, b))
                if dot < 0:
                    b, dot = tuple(-x for x in b), -dot
                if dot > 0.9995:
                    v = tuple(a[i] + f * (b[i] - a[i]) for i in range(4))
                else:
                    th = math.acos(min(1, dot))
                    v = tuple(
                        (math.sin((1 - f) * th) * a[i] + math.sin(f * th) * b[i])
                        / math.sin(th)
                        for i in range(4)
                    )
                n = math.sqrt(sum(x * x for x in v))
                v = tuple(x / n for x in v)
            else:
                v = tuple(vs[k][i] + f * (vs[k + 1][i] - vs[k][i]) for i in range(3))
        tr, ro = local[ch["target"]["node"]]
        local[ch["target"]["node"]] = (
            (v, ro) if ch["target"]["path"] == "translation" else (tr, v)
        )
    world = {}

    def solve(i):
        if i not in world:
            tr, ro = local[i]
            if i in parent:
                pp, pr = solve(parent[i])
                off = qmul(pr, qmul((tr[0], tr[1], tr[2], 0), (-pr[0], -pr[1], -pr[2], pr[3])))[:3]
                world[i] = (tuple(pp[j] + off[j] for j in range(3)), qmul(pr, ro))
            else:
                world[i] = (tr, ro)
        return world[i]

    return {names[i]: solve(i)[0] for i in range(len(names)) if names[i]}


BONES = [
    ("pelvis", "spine"), ("spine", "chest"), ("chest", "head"),
    ("pelvis", "thigh_L"), ("thigh_L", "shin_L"), ("shin_L", "foot_L"),
    ("pelvis", "thigh_R"), ("thigh_R", "shin_R"), ("shin_R", "foot_R"),
    ("chest", "upper_arm_L"), ("upper_arm_L", "forearm_L"),
    ("chest", "upper_arm_R"), ("upper_arm_R", "forearm_R"),
]
PREPARED_BONES = [
    (a.replace("pelvis", "hips").replace("upper_arm", "upperArm"),
     b.replace("pelvis", "hips").replace("upper_arm", "upperArm"))
    for a, b in BONES
]


def contact_locked(gltf, buf):
    """Bake the contact correction into a copy of the flat bake.

    Every joint is a sibling under the unanimated scene root with
    world-space translation keys, so adding the per-key offset
    (anchor - foot_L, resting at 0.05 m) to every translation
    channel moves the whole skeleton once. Mirrors
    scene3d.BakeContactLock for this fixture.
    """
    buf = bytearray(buf)
    anim = [a for a in gltf["animations"] if a["name"] == "kick_retargeted"][0]

    def accessor(i):
        a = gltf["accessors"][i]
        bv = gltf["bufferViews"][a["bufferView"]]
        comp = {"SCALAR": 1, "VEC3": 3, "VEC4": 4}[a["type"]]
        base = bv.get("byteOffset", 0) + a.get("byteOffset", 0)
        vals = [
            struct.unpack_from("<" + "f" * comp, buf, base + k * 4 * comp)
            for k in range(a["count"])
        ]
        return base, vals

    # Offsets from the original bake, computed before any key moves.
    anchor = sample(gltf, bytes(buf), "kick_retargeted", 0.0)["foot_L"]
    offsets = {}
    for ch in anim["channels"]:
        sampler = anim["samplers"][ch["sampler"]]
        for (t,) in accessor(sampler["input"])[1]:
            if t not in offsets:
                foot = sample(gltf, bytes(buf), "kick_retargeted", t)["foot_L"]
                offsets[t] = (anchor[0] - foot[0], 0.05 - foot[1],
                              anchor[2] - foot[2])
    for ch in anim["channels"]:
        if ch["target"]["path"] != "translation":
            continue
        sampler = anim["samplers"][ch["sampler"]]
        times = [x[0] for x in accessor(sampler["input"])[1]]
        base, vals = accessor(sampler["output"])
        for k, t in enumerate(times):
            off = offsets[t]
            struct.pack_into(
                "<fff", buf, base + k * 12,
                vals[k][0] + off[0], vals[k][1] + off[1], vals[k][2] + off[2],
            )
    out = dict(gltf)
    out["buffers"] = [{
        "byteLength": len(buf),
        "uri": "data:application/octet-stream;base64,"
        + base64.b64encode(bytes(buf)).decode(),
    }]
    return out


def side_by_side():
    """Prepared kick (left) vs retargeted kick, contact-locked (right).

    Both drawn in their sagittal plane: prepared forward is -Z in the
    fixture's stylised kick, BoneDry forward after axis conversion is
    -X, so each panel plots (forward, height).
    """
    prep_g, prep_b = load_motion(HERO)
    ret_g, ret_b = load_motion(os.path.join(HERE, "retargeted-kick.gltf"))
    times = [0.0, 0.35, 0.55, 1.0]
    # Contact lock offsets for the retargeted plant foot, as Facet
    # applies on import: pin foot_L horizontally, rest it at 0.05 m.
    anchor = sample(ret_g, ret_b, "kick_retargeted", 0.0)["foot_L"]
    panels = []
    for title, gltf, buf, clip, bones, fwd, lock in [
        ("prepared kick (hero.gltf)", prep_g, prep_b, "kick", PREPARED_BONES, 2, False),
        ("retargeted kick (BoneDry, contact-locked)", ret_g, ret_b,
         "kick_retargeted", BONES, 0, True),
    ]:
        figures = []
        for idx, t in enumerate(times):
            poses = sample(gltf, buf, clip, t)
            off = (0, 0, 0)
            if lock:
                foot = poses["foot_L"]
                off = (anchor[0] - foot[0], 0.05 - foot[1], anchor[2] - foot[2])
            lines = []
            for a, b in bones:
                if a not in poses or b not in poses:
                    continue
                pa = tuple(poses[a][i] + off[i] for i in range(3))
                pb = tuple(poses[b][i] + off[i] for i in range(3))
                x1, y1 = 90 + idx * 150 - pa[fwd] * 130, 250 - pa[1] * 130
                x2, y2 = 90 + idx * 150 - pb[fwd] * 130, 250 - pb[1] * 130
                lines.append(
                    f'<line x1="{x1:.0f}" y1="{y1:.0f}" x2="{x2:.0f}" y2="{y2:.0f}" '
                    f'stroke="#224466" stroke-width="3" stroke-linecap="round"/>'
                )
            figures.append(
                "".join(lines)
                + f'<text x="{60 + idx * 150}" y="275" font-size="12">t={t:.2f}s</text>'
            )
        panels.append(
            f'<text x="20" y="24" font-size="15">{title}</text>'
            f'<line x1="10" y1="250" x2="640" y2="250" stroke="#8aa"/>'
            + "".join(figures)
        )
    svg = (
        '<svg xmlns="http://www.w3.org/2000/svg" width="650" height="620" '
        'viewBox="0 0 650 620" font-family="sans-serif">'
        '<rect width="650" height="620" fill="#eef3f8"/>'
        f'<g>{panels[0]}</g><g transform="translate(0,300)">{panels[1]}</g></svg>\n'
    )
    with open(os.path.join(HERE, "side-by-side.svg"), "w") as f:
        f.write(svg)


def main():
    bonedry = os.environ.get("BONEDRY", "bonedry")
    version = subprocess.run(
        [bonedry, "--version"], capture_output=True, text=True
    ).stdout.strip()
    if version != "bonedry 0.2.0":
        sys.exit(f"need pinned bonedry 0.2.0, got {version!r} from {bonedry}")
    with tempfile.TemporaryDirectory() as tmp:
        with open(os.path.join(tmp, "prepared-kick.glb"), "wb") as f:
            f.write(prepared_kick_glb())
        script = open(os.path.join(HERE, "kick.bd")).read()
        run = subprocess.run(
            [bonedry, "eval", "--strict", "--json", "-e", script,
             "--out", os.path.join(tmp, "retargeted-kick.glb")],
            cwd=tmp, capture_output=True, text=True,
        )
        if run.returncode != 0:
            sys.exit(f"bonedry eval failed: {run.stderr.strip()}")
        print(run.stdout.strip())
        gltf, buf = unpack_glb(open(os.path.join(tmp, "retargeted-kick.glb"), "rb").read())
    gltf["buffers"] = [{
        "byteLength": len(buf),
        "uri": "data:application/octet-stream;base64,"
        + base64.b64encode(buf).decode(),
    }]
    bake = os.path.join(HERE, "retargeted-kick.gltf")
    with open(bake, "w") as f:
        json.dump(gltf, f, indent=1)
        f.write("\n")
    locked = os.path.join(HERE, "retargeted-kick-contact-locked.gltf")
    with open(locked, "w") as f:
        json.dump(contact_locked(gltf, buf), f, indent=1)
        f.write("\n")
    side_by_side()
    manifest = {
        "fixture": "motion-bake",
        "version": 1,
        "rights": {
            "basis": "Prepared kick is the procedurally generated #121 fixture "
                     "(AGPL-3.0); the retargeted bake is BoneDry 0.2.0 output "
                     "from that fixture. No external asset or mocap material.",
            "provenance": "fixtures/motion-bake/generate.py + kick.bd, "
                          "bonedry 0.2.0 (pinned by facet#123)",
        },
        "tool": {"name": "bonedry", "version": "0.2.0"},
        "clips": [
            {"id": "kick", "source": "fixtures/human-motion/hero.gltf",
             "duration_seconds": 1.0, "frames": [0, 30], "fps": 30},
            {"id": "kick_retargeted", "source": "retargeted-kick.gltf",
             "duration_seconds": 1.0, "frames": [0, 30], "fps": 30},
            {"id": "kick_retargeted_contact_locked",
             "source": "retargeted-kick-contact-locked.gltf",
             "duration_seconds": 1.0, "frames": [0, 30], "fps": 30},
        ],
        "contact_lock": {
            "joint": "foot_L", "window_seconds": [0, 1.0],
            "ground_y": 0.05, "tolerance_m": 0.02,
            "method": "scene3d.BakeContactLock: per-key root offset "
                      "baked into every joint translation channel; "
                      "raw bake retained as failing control",
        },
        "bone_mapping": {
            "hips": "pelvis", "upperArm_L": "upper_arm_L",
            "upperArm_R": "upper_arm_R",
            "unmapped_prepared": ["neck", "hand_L", "hand_R", "toe_L", "toe_R"],
            "extra_in_bake": ["tail_1", "tail_2"],
        },
        "assets": [
            {"id": "retargeted-kick", "path": "retargeted-kick.gltf",
             "kind": "animation",
             "sha256": hashlib.sha256(open(bake, "rb").read()).hexdigest()},
            {"id": "retargeted-kick-contact-locked",
             "path": "retargeted-kick-contact-locked.gltf",
             "kind": "animation",
             "sha256": hashlib.sha256(open(locked, "rb").read()).hexdigest()},
            {"id": "side-by-side", "path": "side-by-side.svg",
             "kind": "sample",
             "sha256": hashlib.sha256(
                 open(os.path.join(HERE, "side-by-side.svg"), "rb").read()
             ).hexdigest()},
        ],
    }
    with open(os.path.join(HERE, "manifest.json"), "w") as f:
        json.dump(manifest, f, indent=2)
        f.write("\n")
    print("wrote retargeted-kick.gltf, retargeted-kick-contact-locked.gltf, side-by-side.svg, manifest.json")


if __name__ == "__main__":
    main()
