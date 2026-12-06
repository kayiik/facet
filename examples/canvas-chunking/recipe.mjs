// Canvas-frame choreography example (kayiik/facet#10).
//
// One persistent document, sequential annotations, one camera move and synced
// captions, all driven by the narration plan in plan.mjs. The renderer is the
// stock canvas-frame contract: `meta` plus `renderFrame(ctx, frameOpts)`.
//
// Art direction lives here, not in the shared runtime. The runtime only
// answers "what is on screen at second t".
import { seekState } from "./lib/choreography.mjs";
import { COLORS, PLAN, WORDS } from "./plan.mjs";

export const meta = {
  id: "canvas-chunking",
  name: "Chunking Explainer (canvas-frame)",
  width: PLAN.width,
  height: PLAN.height,
  fps: 30,
  duration: 18,
  seed: "chunking-choreography-v1",
};

const SANS = "ui-sans-serif, system-ui, -apple-system, 'Segoe UI', sans-serif";
const SERIF = "ui-serif, Georgia, 'Times New Roman', serif";

function roundedRect(ctx, x, y, width, height, radius) {
  const r = Math.min(radius, width / 2, height / 2);
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.lineTo(x + width - r, y);
  ctx.quadraticCurveTo(x + width, y, x + width, y + r);
  ctx.lineTo(x + width, y + height - r);
  ctx.quadraticCurveTo(x + width, y + height, x + width - r, y + height);
  ctx.lineTo(x + r, y + height);
  ctx.quadraticCurveTo(x, y + height, x, y + height - r);
  ctx.lineTo(x, y + r);
  ctx.quadraticCurveTo(x, y, x + r, y);
  ctx.closePath();
}

function textWidth(ctx, text) {
  if (typeof ctx.measureText === "function") return ctx.measureText(text).width;
  return text.length * 10;
}

function drawDocument(ctx, title) {
  const doc = PLAN.targets.find((t) => t.id === "doc");
  const para1 = PLAN.targets.find((t) => t.id === "para1");
  const para2 = PLAN.targets.find((t) => t.id === "para2");
  const boundary = PLAN.targets.find((t) => t.id === "boundary");
  const index = PLAN.targets.find((t) => t.id === "index");

  ctx.fillStyle = "#FFFDF7";
  roundedRect(ctx, doc.x, doc.y, doc.width, doc.height, 10);
  ctx.fill();
  ctx.lineWidth = 3;
  ctx.strokeStyle = COLORS.ink;
  ctx.stroke();

  ctx.fillStyle = COLORS.ink;
  ctx.font = `800 34px ${SERIF}`;
  ctx.textAlign = "left";
  ctx.textBaseline = "top";
  ctx.fillText(title, doc.x + 50, doc.y + 34);

  ctx.fillStyle = "#6B6257";
  ctx.font = `20px ${SANS}`;
  ctx.fillText("retrieval-augmented generation", doc.x + 50, doc.y + 86);

  ctx.fillStyle = COLORS.ink;
  ctx.font = `34px ${SERIF}`;
  const lines1 = ["Documents get long, and long", "documents retrieve badly."];
  lines1.forEach((text, i) => ctx.fillText(text, para1.x, para1.y + i * 52));

  const lines2 = ["Chunk, label, then chunk", "again before you index."];
  lines2.forEach((text, i) => ctx.fillText(text, para2.x, para2.y + i * 52));

  ctx.save();
  ctx.strokeStyle = COLORS.ochre;
  ctx.lineWidth = 3;
  ctx.setLineDash([14, 10]);
  ctx.beginPath();
  ctx.moveTo(boundary.x, boundary.y + 4);
  ctx.lineTo(boundary.x + boundary.width, boundary.y + 4);
  ctx.stroke();
  ctx.restore();

  roundedRect(ctx, index.x, index.y, index.width, index.height, 8);
  ctx.fillStyle = "#F3ECDA";
  ctx.fill();
  ctx.lineWidth = 3;
  ctx.strokeStyle = COLORS.ink;
  ctx.stroke();

  ctx.fillStyle = COLORS.ink;
  ctx.font = `700 24px ${SANS}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText("VECTOR INDEX", index.x + index.width / 2 - 40, index.y + index.height / 2);

  const bars = [3, 5, 4, 7, 5];
  bars.forEach((height, i) => {
    const bx = index.x + index.width - 96 + i * 16;
    const by = index.y + index.height / 2;
    ctx.fillStyle = COLORS.red;
    ctx.fillRect(bx, by - (height * 4) / 2, 8, height * 4);
  });
}

function drawAnnotation(ctx, a) {
  ctx.save();
  ctx.strokeStyle = a.color;
  ctx.fillStyle = a.color;
  ctx.lineWidth = 4;
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  switch (a.kind) {
    case "highlight":
      ctx.globalAlpha = 0.14;
      roundedRect(ctx, a.bbox.x, a.bbox.y, a.bbox.width, a.bbox.height, 8);
      ctx.fill();
      ctx.globalAlpha = 1;
      ctx.lineWidth = 2.5;
      ctx.stroke();
      break;
    case "underline":
      ctx.lineWidth = 6;
      ctx.beginPath();
      ctx.moveTo(a.points[0].x, a.points[0].y);
      ctx.lineTo(a.points[1].x, a.points[1].y);
      ctx.stroke();
      break;
    case "bracket":
      ctx.beginPath();
      a.points.forEach((point, i) => (i === 0 ? ctx.moveTo(point.x, point.y) : ctx.lineTo(point.x, point.y)));
      ctx.stroke();
      break;
    case "arrow":
    default: {
      const from = a.points[0];
      const tip = a.points[a.points.length - 1];
      ctx.beginPath();
      ctx.moveTo(from.x, from.y);
      ctx.lineTo(tip.x, tip.y);
      ctx.stroke();
      const dx = tip.x - from.x;
      const dy = tip.y - from.y;
      const len = Math.hypot(dx, dy) || 1;
      const ux = dx / len;
      const uy = dy / len;
      const base = { x: tip.x - ux * 16, y: tip.y - uy * 16 };
      ctx.beginPath();
      ctx.moveTo(tip.x, tip.y);
      ctx.lineTo(base.x - uy * 8, base.y + ux * 8);
      ctx.lineTo(base.x + uy * 8, base.y - ux * 8);
      ctx.closePath();
      ctx.fill();
      break;
    }
  }
  if (a.label) {
    ctx.font = `700 22px ${SANS}`;
    ctx.textAlign = "left";
    ctx.textBaseline = "bottom";
    ctx.fillText(a.label, a.labelAt.x, a.labelAt.y);
  }
  ctx.restore();
}

function drawChip(ctx, overlay) {
  ctx.save();
  roundedRect(ctx, overlay.rect.x, overlay.rect.y, overlay.rect.width, overlay.rect.height, 999);
  ctx.fillStyle = overlay.background;
  ctx.fill();
  if (overlay.kind === "presenter") {
    ctx.lineWidth = 2;
    ctx.strokeStyle = COLORS.ink;
    ctx.stroke();
  }
  ctx.fillStyle = overlay.color;
  ctx.font = `700 ${overlay.font_size_px}px ${SANS}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText(
    overlay.text || "",
    overlay.rect.x + overlay.rect.width / 2,
    overlay.rect.y + overlay.rect.height / 2,
  );
  ctx.restore();
}

function activePage(words, t) {
  const ms = t * 1000;
  const current = words.find((w) => ms >= w.startMs && ms < w.endMs);
  if (current) return { line: current.line, active: current };
  const next = words.find((w) => ms < w.startMs);
  if (next) return { line: next.line, active: null };
  const last = words[words.length - 1];
  return { line: last ? last.line : 0, active: null };
}

function drawCaption(ctx, overlay, words, t) {
  if (!overlay || words.length === 0) return;
  const page = activePage(words, t);
  const lineWords = words.filter((w) => w.line === page.line);
  const gap = 10;
  const widths = lineWords.map((w) => textWidth(ctx, w.word));
  const total = widths.reduce((sum, w) => sum + w, 0) + gap * Math.max(0, lineWords.length - 1);
  let x = overlay.rect.x + (overlay.rect.width - total) / 2;
  const y = overlay.rect.y + overlay.rect.height / 2;

  ctx.save();
  ctx.font = `${overlay.font_size_px}px ${SANS}`;
  ctx.textAlign = "left";
  ctx.textBaseline = "middle";
  lineWords.forEach((word, i) => {
    const lit = page.active !== null && word.startMs === page.active.startMs;
    if (lit) {
      const pad = 6;
      ctx.fillStyle = COLORS.ink;
      roundedRect(ctx, x - pad, y - overlay.font_size_px * 0.72, widths[i] + pad * 2, overlay.font_size_px * 1.44, 6);
      ctx.fill();
    }
    ctx.fillStyle = lit ? COLORS.board : overlay.color;
    ctx.fillText(word.word, x, y);
    x += widths[i] + gap;
  });
  ctx.restore();
}

export function renderFrame(ctx, { t, width, height, props = {}, cues = [] }) {
  const state = seekState(PLAN, cues, t, { viewport: { width: PLAN.width, height: PLAN.height } });
  const scale = Math.min(width / PLAN.width, height / PLAN.height);
  const offsetX = (width - PLAN.width * scale) / 2;
  const offsetY = (height - PLAN.height * scale) / 2;

  ctx.save();
  ctx.fillStyle = COLORS.board;
  ctx.fillRect(0, 0, width, height);
  ctx.translate(offsetX, offsetY);
  ctx.scale(scale, scale);

  ctx.save();
  ctx.translate(state.camera.x, state.camera.y);
  ctx.scale(state.camera.scale, state.camera.scale);
  drawDocument(ctx, props.title || "RAG NOTES");
  ctx.restore();

  for (const annotation of state.annotations) drawAnnotation(ctx, annotation);

  for (const overlay of state.overlays) {
    if (overlay.kind === "caption") continue;
    drawChip(ctx, overlay);
  }
  const caption = state.overlays.find((overlay) => overlay.kind === "caption");
  drawCaption(ctx, caption, Array.isArray(props.words) && props.words.length > 0 ? props.words : WORDS, t);

  ctx.restore();
}
