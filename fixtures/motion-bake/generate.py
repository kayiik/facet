#!/usr/bin/env python3
"""Regenerate the motion-bake fixture with pinned BoneDry 0.2.0.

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
5. Write manifest.json with provenance and the asset digest.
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
    manifest = {
        "fixture": "motion-bake",
        "version": 1,
        "rights": {
            "basis": "Prepared kick is the procedurally generated human-motion fixture "
                     "(AGPL-3.0); the retargeted bake is BoneDry 0.2.0 output "
                     "from that fixture. No external asset or mocap material.",
            "provenance": "fixtures/motion-bake/generate.py + kick.bd, "
                          "bonedry 0.2.0",
        },
        "tool": {"name": "bonedry", "version": "0.2.0"},
        "clips": [
            {"id": "kick", "source": "fixtures/human-motion/hero.gltf",
             "duration_seconds": 1.0, "frames": [0, 30], "fps": 30},
            {"id": "kick_retargeted", "source": "retargeted-kick.gltf",
             "duration_seconds": 1.0, "frames": [0, 30], "fps": 30},
        ],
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
        ],
    }
    with open(os.path.join(HERE, "manifest.json"), "w") as f:
        json.dump(manifest, f, indent=2)
        f.write("\n")
    print("wrote retargeted-kick.gltf and manifest.json")


if __name__ == "__main__":
    main()
