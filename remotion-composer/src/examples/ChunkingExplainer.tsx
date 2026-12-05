// Chunking explainer: the bounded example from kayiik/facet#10.
//
// A persistent document is annotated in sequence (highlight, underline,
// bracket, arrow), one camera move frames the whole chunking region, and the
// caption, chapter and presenter overlays stay independent of the camera.
// Every time comes from the cue list, so shifting a cue moves its annotation
// with the word it belongs to.
//
// Render directly:
//   remotion still src/examples/ChunkingExplainer.tsx ChunkingExplainer out.png --frame=240
import React from "react";
import {
  AbsoluteFill,
  Composition,
  registerRoot,
  useCurrentFrame,
  useVideoConfig,
} from "remotion";

import {
  Choreography,
  Cue,
  ResolvedAnnotation,
  ResolvedOverlay,
  seekState,
} from "../lib/choreography";

export interface Word {
  word: string;
  startMs: number;
  endMs: number;
  line: number;
}

export interface ChunkingExampleProps {
  width?: number;
  height?: number;
  fps?: number;
  durationSeconds?: number;
}

const BOARD = "#F7F2E7";
const INK = "#1F1D1A";
const MUTED = "#6B6257";
const BLUE = "#2B5B84";
const GREEN = "#3A7D5C";
const OCHRE = "#D99B26";
const RED = "#D6453A";

const T = {
  doc: { id: "doc", x: 120, y: 400, width: 840, height: 930 },
  para1: { id: "para1", x: 170, y: 560, width: 740, height: 160 },
  boundary: { id: "boundary", x: 170, y: 745, width: 740, height: 8 },
  para2: { id: "para2", x: 170, y: 780, width: 740, height: 160 },
  index: { id: "index", x: 360, y: 1010, width: 360, height: 100 },
  chunkRegion: { id: "chunkRegion", x: 150, y: 530, width: 780, height: 620 },
};
const TARGETS = Object.values(T);

// Narration lines. Words are spread evenly across each line's span; a real
// project would take measured word timings from subtitle_gen.
function line(text: string, start: number, end: number, index: number): Word[] {
  const parts = text.split(/\s+/).filter(Boolean);
  const step = (end - start) / parts.length;
  return parts.map((word, i) => ({
    word,
    startMs: Math.round((start + i * step) * 1000),
    endMs: Math.round((start + (i + 1) * step) * 1000),
    line: index,
  }));
}

export const WORDS: Word[] = [
  ...line("Your documents are too long to search well.", 0.2, 2.2, 0),
  ...line("Chunking splits them into small, focused passages.", 2.4, 4.8, 1),
  ...line("Label each passage, then chunk it again.", 5.0, 7.4, 2),
  ...line("Index every chunk for retrieval.", 7.6, 9.8, 3),
  ...line("Small chunks, better answers.", 10.2, 12.2, 4),
  ...line("Read, label, chunk, index.", 12.4, 14.2, 5),
  ...line("That is the whole pipeline.", 14.4, 16.2, 6),
];

function wordAt(word: string): { start: number; end: number } {
  const key = word.toLowerCase().replace(/[^a-z0-9]/g, "");
  const hit = WORDS.find((w) => w.word.toLowerCase().replace(/[^a-z0-9]/g, "") === key);
  if (!hit) throw new Error(`no narration word ${word}`);
  return { start: hit.startMs / 1000, end: hit.endMs / 1000 };
}

const cue = (id: string, word: string): Cue => {
  const { start, end } = wordAt(word);
  return { id, anchor_word: word, start_sec: start, end_sec: end, confidence: 1 };
};

export const CUES: Cue[] = [
  cue("documents", "documents"),
  cue("chunking", "Chunking"),
  cue("passages", "passages."),
  cue("label", "Label"),
  cue("chunk", "chunk"),
  cue("index", "Index"),
];

export const PLAN: Choreography = {
  version: "1.0",
  width: 1080,
  height: 1920,
  board_color: BOARD,
  targets: TARGETS,
  beats: [
    { id: "b_doc", phrase: "documents", target: "doc", animation: "focus" },
    { id: "b_split", phrase: "chunking", target: "doc", animation: "pulse", hold_seconds: 0.3 },
    { id: "b_p1", phrase: "passages", target: "para1", animation: "highlight" },
    { id: "b_p2", phrase: "label", target: "para2", animation: "underline" },
    { id: "b_boundary", phrase: "chunk", target: "boundary", animation: "bracket", hold_seconds: 0.5 },
    { id: "b_index", phrase: "index", target: "index", animation: "arrow", hold_seconds: 0.5 },
  ],
  annotations: [
    { id: "a_p1", beat: "b_p1", kind: "highlight", label: "passage", color: BLUE },
    { id: "a_p2", beat: "b_p2", kind: "underline", label: "label", color: GREEN },
    { id: "a_boundary", beat: "b_boundary", kind: "bracket", side: "right", label: "chunk boundary", color: OCHRE },
    { id: "a_index", beat: "b_index", kind: "arrow", side: "left", label: "index", color: RED },
  ],
  overlays: [
    { kind: "chapter", rect: { x: 90, y: 140, width: 430, height: 56 }, text: "01 · CHUNKING", font_size_px: 28, color: BOARD, background: INK },
    { kind: "presenter", rect: { x: 740, y: 1370, width: 250, height: 64 }, text: "Builder · Facet", font_size_px: 30, color: INK, background: "#FFFDF7" },
    { kind: "caption", rect: { x: 90, y: 1520, width: 900, height: 140 }, font_size_px: 44, color: INK },
  ],
  camera: [
    { id: "cam_chunk", phrase: "chunk", target: "chunkRegion", zoom: 1.3, duration_seconds: 1.2 },
  ],
};

const FONT_SANS = "ui-sans-serif, system-ui, -apple-system, 'Segoe UI', sans-serif";
const FONT_SERIF = "ui-serif, Georgia, 'Times New Roman', serif";

const Paragraph: React.FC<{
  rect: { x: number; y: number; width: number; height: number };
  lines: string[];
  color: string;
}> = ({ rect, lines, color }) => (
  <div
    style={{
      position: "absolute",
      left: rect.x,
      top: rect.y,
      width: rect.width,
      height: rect.height,
      fontFamily: FONT_SERIF,
      fontSize: 34,
      lineHeight: 1.55,
      color,
    }}
  >
    {lines.map((text) => (
      <div key={text}>{text}</div>
    ))}
  </div>
);

const DocumentCard: React.FC = () => (
  <>
    <div
      style={{
        position: "absolute",
        left: T.doc.x,
        top: T.doc.y,
        width: T.doc.width,
        height: T.doc.height,
        background: "#FFFDF7",
        border: `3px solid ${INK}`,
        borderRadius: 10,
        boxShadow: "10px 12px 0 rgba(31,29,26,0.12)",
      }}
    />
    <div style={{ position: "absolute", left: T.doc.x + 50, top: T.doc.y + 34, fontFamily: FONT_SERIF, fontWeight: 800, fontSize: 34, letterSpacing: 2, color: INK }}>
      RAG NOTES
    </div>
    <div style={{ position: "absolute", left: T.doc.x + 50, top: T.doc.y + 86, fontFamily: FONT_SANS, fontSize: 20, letterSpacing: 1, color: MUTED }}>
      retrieval-augmented generation
    </div>
    <Paragraph rect={T.para1} color={INK} lines={["Documents get long, and long", "documents retrieve badly."]} />
    <Paragraph rect={T.para2} color={INK} lines={["Chunk, label, then chunk", "again before you index."]} />
    <div
      style={{
        position: "absolute",
        left: T.boundary.x,
        top: T.boundary.y,
        width: T.boundary.width,
        borderTop: `3px dashed ${OCHRE}`,
      }}
    />
    <div
      style={{
        position: "absolute",
        left: T.index.x,
        top: T.index.y,
        width: T.index.width,
        height: T.index.height,
        border: `3px solid ${INK}`,
        borderRadius: 8,
        background: "#F3ECDA",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        gap: 10,
        fontFamily: FONT_SANS,
        fontWeight: 700,
        fontSize: 24,
        letterSpacing: 1,
        color: INK,
      }}
    >
      VECTOR INDEX
      {[3, 5, 4, 7, 5].map((h, i) => (
        <span key={i} style={{ display: "inline-block", width: 8, height: h * 4, background: RED, borderRadius: 2 }} />
      ))}
    </div>
  </>
);

function arrowHead(a: ResolvedAnnotation): string {
  const [from, tip] = [a.points[0], a.points[a.points.length - 1]];
  const dx = tip.x - from.x;
  const dy = tip.y - from.y;
  const len = Math.hypot(dx, dy) || 1;
  const ux = dx / len;
  const uy = dy / len;
  const base = { x: tip.x - ux * 16, y: tip.y - uy * 16 };
  const left = { x: base.x - uy * 8, y: base.y + ux * 8 };
  const right = { x: base.x + uy * 8, y: base.y - ux * 8 };
  return `${tip.x},${tip.y} ${left.x},${left.y} ${right.x},${right.y}`;
}

const AnnotationMark: React.FC<{ a: ResolvedAnnotation }> = ({ a }) => {
  switch (a.kind) {
    case "highlight":
      return (
        <g>
          <rect x={a.bbox.x} y={a.bbox.y} width={a.bbox.width} height={a.bbox.height} rx={8} fill={`${a.color}1f`} stroke={a.color} strokeWidth={2.5} />
        </g>
      );
    case "underline":
      return <line x1={a.points[0].x} y1={a.points[0].y} x2={a.points[1].x} y2={a.points[1].y} stroke={a.color} strokeWidth={6} strokeLinecap="round" />;
    case "bracket":
      return <polyline points={a.points.map((p) => `${p.x},${p.y}`).join(" ")} fill="none" stroke={a.color} strokeWidth={4} strokeLinejoin="round" />;
    case "arrow":
    default:
      return (
        <g>
          <line x1={a.points[0].x} y1={a.points[0].y} x2={a.points[a.points.length - 1].x} y2={a.points[a.points.length - 1].y} stroke={a.color} strokeWidth={4} strokeLinecap="round" />
          <polygon points={arrowHead(a)} fill={a.color} />
        </g>
      );
  }
};

const Overlay: React.FC<{ o: ResolvedOverlay }> = ({ o }) => {
  if (o.kind === "caption") return null;
  return (
    <div
      style={{
        position: "absolute",
        left: o.rect.x,
        top: o.rect.y,
        width: o.rect.width,
        height: o.rect.height,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        borderRadius: 999,
        background: o.background,
        color: o.color,
        fontFamily: FONT_SANS,
        fontWeight: 700,
        fontSize: o.font_size_px,
        letterSpacing: 1,
        border: o.kind === "presenter" ? `2px solid ${INK}` : "none",
      }}
    >
      {o.text}
    </div>
  );
};

const CaptionLane: React.FC<{ words: Word[]; nowMs: number; overlay: ResolvedOverlay }> = ({ words, nowMs, overlay }) => {
  const active = words.filter((w) => nowMs >= w.startMs && nowMs < w.endMs);
  const current = active[0];
  const page = current ? words.filter((w) => w.line === current.line) : [];
  if (!current) return null;
  return (
    <div
      style={{
        position: "absolute",
        left: overlay.rect.x,
        top: overlay.rect.y,
        width: overlay.rect.width,
        height: overlay.rect.height,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        gap: 10,
        flexWrap: "wrap",
        fontFamily: FONT_SANS,
        fontSize: overlay.font_size_px,
        color: overlay.color,
      }}
    >
      {page.map((w) => {
        const lit = nowMs >= w.startMs && nowMs < w.endMs;
        return (
          <span
            key={`${w.line}-${w.startMs}`}
            style={{
              padding: "2px 6px",
              borderRadius: 6,
              background: lit ? INK : "transparent",
              color: lit ? BOARD : INK,
            }}
          >
            {w.word}
          </span>
        );
      })}
    </div>
  );
};

export const ChunkingExplainer: React.FC<ChunkingExampleProps> = () => {
  const frame = useCurrentFrame();
  const { fps, width, height } = useVideoConfig();
  const t = frame / fps;
  const nowMs = t * 1000;
  const state = seekState(PLAN, CUES, t, { viewport: { width: PLAN.width, height: PLAN.height } });
  const scale = Math.min(width / PLAN.width, height / PLAN.height);
  const caption = state.overlays.find((o) => o.kind === "caption");

  return (
    <AbsoluteFill style={{ background: BOARD }}>
      <div
        style={{
          position: "absolute",
          left: 0,
          top: 0,
          width: PLAN.width,
          height: PLAN.height,
          transform: `scale(${scale})`,
          transformOrigin: "0 0",
        }}
      >
        {/* Camera layer: the persistent document only. */}
        <div
          style={{
            position: "absolute",
            inset: 0,
            transform: `translate(${state.camera.x}px, ${state.camera.y}px) scale(${state.camera.scale})`,
            transformOrigin: "0 0",
          }}
        >
          <DocumentCard />
        </div>

        {/* Annotation layer: geometry is already in screen space. */}
        <svg width={PLAN.width} height={PLAN.height} style={{ position: "absolute", inset: 0, pointerEvents: "none" }}>
          {state.annotations.map((a) => (
            <g key={a.id}>
              <AnnotationMark a={a} />
              {a.label ? (
                <text x={a.labelAt.x} y={a.labelAt.y} fontFamily={FONT_SANS} fontWeight={700} fontSize={22} fill={a.color}>
                  {a.label}
                </text>
              ) : null}
            </g>
          ))}
        </svg>

        {/* Independent overlay lanes. */}
        {state.overlays.map((o, i) => (
          <Overlay key={`${o.kind}-${i}`} o={o} />
        ))}
        {caption ? <CaptionLane words={WORDS} nowMs={nowMs} overlay={caption} /> : null}
      </div>
    </AbsoluteFill>
  );
};

const ChunkingComposition: React.FC = () => (
  <Composition
    id="ChunkingExplainer"
    component={ChunkingExplainer}
    width={1080}
    height={1920}
    fps={30}
    durationInFrames={540}
    defaultProps={{}}
    calculateMetadata={({ props }) => {
      const p = props as ChunkingExampleProps;
      const fps = p.fps ?? 30;
      const durationSeconds = p.durationSeconds ?? 18;
      return {
        width: p.width ?? 1080,
        height: p.height ?? 1920,
        fps,
        durationInFrames: Math.round(durationSeconds * fps),
      };
    }}
  />
);

// A standalone entry, so the example renders without the stock Root:
//   remotion still src/examples/ChunkingExplainer.tsx ChunkingExplainer out.png --frame=240
registerRoot(ChunkingComposition);
