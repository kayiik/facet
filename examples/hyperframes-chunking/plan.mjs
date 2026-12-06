// Chunking plan for the canvas-frame example (kayiik/facet#10).
//
// The plan carries no frame numbers: every beat names a narration phrase and
// the cue list turns it into seconds. Re-timing the voice or changing the
// pace moves the annotation with the word it belongs to.

export const VIEWPORT = { width: 1080, height: 1920 };

const BOARD = "#F7F2E7";
const INK = "#1F1D1A";
const BLUE = "#2B5B84";
const GREEN = "#3A7D5C";
const OCHRE = "#D99B26";
const RED = "#D6453A";

export const COLORS = { board: BOARD, ink: INK, blue: BLUE, green: GREEN, ochre: OCHRE, red: RED };

// Narration lines. Words are spread evenly across each line's span; a real
// project takes measured timings from subtitle_gen's words file instead.
function line(text, start, end, index) {
  const parts = text.split(/\s+/).filter(Boolean);
  const step = (end - start) / parts.length;
  return parts.map((word, i) => ({
    word,
    startMs: Math.round((start + i * step) * 1000),
    endMs: Math.round((start + (i + 1) * step) * 1000),
    line: index,
  }));
}

export const WORDS = [
  ...line("Your documents are too long to search well.", 0.2, 2.2, 0),
  ...line("Chunking splits them into small, focused passages.", 2.4, 4.8, 1),
  ...line("Label each passage, then chunk it again.", 5.0, 7.4, 2),
  ...line("Index every chunk for retrieval.", 7.6, 9.8, 3),
  ...line("Small chunks, better answers.", 10.2, 12.2, 4),
  ...line("Read, label, chunk, index.", 12.4, 14.2, 5),
  ...line("That is the whole pipeline.", 14.4, 16.2, 6),
];

function wordAt(text) {
  const key = text.toLowerCase().replace(/[^a-z0-9]/g, "");
  const hit = WORDS.find((w) => w.word.toLowerCase().replace(/[^a-z0-9]/g, "") === key);
  if (!hit) throw new Error(`no narration word ${text}`);
  return { start_sec: hit.startMs / 1000, end_sec: hit.endMs / 1000 };
}

const cue = (id, word) => ({ id, anchor_word: word, ...wordAt(word), confidence: 1 });

export const CUES = [
  cue("documents", "documents"),
  cue("chunking", "Chunking"),
  cue("passages", "passages."),
  cue("label", "Label"),
  cue("chunk", "chunk"),
  cue("index", "Index"),
];

const TARGETS = [
  { id: "doc", x: 120, y: 400, width: 840, height: 930 },
  { id: "para1", x: 170, y: 560, width: 740, height: 160 },
  { id: "boundary", x: 170, y: 745, width: 740, height: 8 },
  { id: "para2", x: 170, y: 780, width: 740, height: 160 },
  { id: "index", x: 360, y: 1010, width: 360, height: 100 },
  { id: "chunkRegion", x: 150, y: 530, width: 780, height: 620 },
];

export const PLAN = {
  version: "1.0",
  width: VIEWPORT.width,
  height: VIEWPORT.height,
  board_color: BOARD,
  targets: TARGETS,
  beats: [
    { id: "b_doc", phrase: "documents", target: "doc", animation: "focus" },
    { id: "b_split", phrase: "chunking", target: "doc", animation: "pulse", hold_seconds: 0.3 },
    { id: "b_p1", phrase: "passages", target: "para1", animation: "highlight" },
    { id: "b_p2", phrase: "label", target: "para2", animation: "underline" },
    { id: "b_boundary", phrase: "chunk", target: "chunkRegion", animation: "bracket", hold_seconds: 0.5 },
    { id: "b_index", phrase: "index", target: "index", animation: "arrow", hold_seconds: 0.5 },
  ],
  annotations: [
    { id: "a_p1", beat: "b_p1", kind: "highlight", label: "passage", color: BLUE },
    { id: "a_p2", beat: "b_p2", kind: "underline", label: "label", color: GREEN },
    { id: "a_boundary", beat: "b_boundary", kind: "bracket", side: "right", label: "chunk", color: OCHRE },
    { id: "a_index", beat: "b_index", kind: "arrow", side: "left", label: "index", color: RED },
  ],
  overlays: [
    {
      kind: "chapter",
      rect: { x: 90, y: 140, width: 430, height: 56 },
      text: "01 · CHUNKING",
      font_size_px: 28,
      color: BOARD,
      background: INK,
    },
    {
      kind: "presenter",
      rect: { x: 740, y: 1370, width: 250, height: 64 },
      text: "Builder · Facet",
      font_size_px: 30,
      color: INK,
      background: "#FFFDF7",
    },
    {
      kind: "caption",
      rect: { x: 90, y: 1520, width: 900, height: 140 },
      font_size_px: 44,
      color: INK,
    },
  ],
  camera: [
    { id: "cam_chunk", phrase: "chunk", target: "chunkRegion", zoom: 1.3, duration_seconds: 1.2 },
  ],
};
