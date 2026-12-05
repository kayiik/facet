import { writeFileSync } from "node:fs";

// Generate mono signed 16-bit PCM. A seeded noise source makes each take reproducible.
export function foley(kind, seconds, seed = 1) {
  const rate = 44100;
  const count = Math.round(rate * seconds);
  const wav = Buffer.alloc(44 + count * 2);
  wav.write("RIFF");
  wav.writeUInt32LE(wav.length - 8, 4);
  wav.write("WAVEfmt ", 8);
  wav.writeUInt32LE(16, 16);
  wav.writeUInt16LE(1, 20);
  wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(rate, 24);
  wav.writeUInt32LE(rate * 2, 28);
  wav.writeUInt16LE(2, 32);
  wav.writeUInt16LE(16, 34);
  wav.write("data", 36);
  wav.writeUInt32LE(count * 2, 40);
  let smooth = 0;
  for (let i = 0; i < count; i++) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    const noise = seed / 2147483648 - 1;
    const t = i / rate,
      u = i / count,
      phase = 2 * Math.PI * t;
    smooth += 0.08 * (noise - smooth);
    let sample;
    switch (kind) {
      case "whoosh":
        sample = smooth * 3 * Math.sin(Math.PI * u) ** 2;
        break;
      case "pin_pop":
        sample = Math.exp(-12 * u) * Math.sin(phase * (1300 - 450 * u));
        break;
      case "chime":
        sample =
          Math.exp(-4 * u) *
          (0.6 * Math.sin(phase * 880) + 0.3 * Math.sin(phase * 2220));
        break;
      case "stamp":
        sample = Math.exp(-14 * u) * (0.8 * Math.sin(phase * 80) + 0.2 * noise);
        break;
      case "click":
        sample =
          Math.exp(-60 * u) * (0.6 * noise + 0.4 * Math.sin(phase * 3400));
        break;
      case "paper_rustle":
        sample =
          (noise - smooth) * Math.sin(phase * 9) ** 4 * Math.sin(Math.PI * u);
        break;
      default:
        throw Error("unknown foley kind");
    }
    const fade = Math.min(1, i / 12, (count - 1 - i) / 100);
    wav.writeInt16LE(
      Math.round(26000 * fade * Math.max(-1, Math.min(1, sample))),
      44 + 2 * i,
    );
  }
  return wav;
}

export function run(r) {
  writeFileSync(r.output, foley(r.kind, r.duration, r.seed));
}
