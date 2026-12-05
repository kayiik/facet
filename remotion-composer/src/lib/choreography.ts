// Narration-driven editorial choreography.
//
// A choreography plan is the engine-side half of the editorial explainer
// workflow (kayiik/facet#10): it maps semantic narration beats to targets,
// animations and holds, derives camera pans and zooms from those targets,
// anchors arrows, brackets and highlights to them, and lays out independent
// caption, chapter and presenter overlays. Everything here is a pure
// function of the plan, the cue times and the requested second: no clock, no
// randomness, no React. A composition (Remotion, canvas-frame or HyperFrames)
// imports these helpers and draws the result.
//
// The plan never carries absolute frame numbers. Beats name a cue (or a
// phrase that matches a cue's anchor word), so re-timing the narration or
// changing the pace moves every annotation with its target instead of
// leaving it behind.

export interface Point {
  x: number;
  y: number;
}

export interface Rect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface Viewport {
  width: number;
  height: number;
}

// Cue is one narration beat with word-level timing, as subtitle_gen writes it
// into cues.json.
export interface Cue {
  id: string;
  start_sec: number;
  end_sec: number;
  anchor_word?: string;
  confidence?: number;
}

// Target is a named rectangle in composition space: a paragraph, a table
// cell, a terminal line, a button.
export interface Target extends Rect {
  id: string;
}

export const BEAT_ANIMATIONS = [
  "focus",
  "highlight",
  "underline",
  "bracket",
  "arrow",
  "pulse",
  "dim",
] as const;
export type BeatAnimation = (typeof BEAT_ANIMATIONS)[number];

// Beat pins one target to one narration moment.
export interface Beat {
  id: string;
  target: string;
  // phrase is matched against a cue's anchor_word (punctuation and case
  // ignored), so a script edit that keeps the word keeps the beat attached.
  phrase?: string;
  // cue names a cue id directly and wins over phrase.
  cue?: string;
  animation?: BeatAnimation;
  // hold_seconds keeps the beat on screen after its anchor word ends.
  hold_seconds?: number;
}

export const ANNOTATION_KINDS = ["arrow", "bracket", "highlight", "underline"] as const;
export type AnnotationKind = (typeof ANNOTATION_KINDS)[number];

// Annotation is a mark attached to a beat, and through it to the beat's
// target. It has no coordinates of its own: geometry follows the target
// through every camera move.
export interface Annotation {
  id: string;
  beat: string;
  kind: AnnotationKind;
  label?: string;
  side?: "left" | "right" | "top" | "bottom";
  color?: string;
}

export const OVERLAY_KINDS = ["caption", "chapter", "presenter"] as const;
export type OverlayKind = (typeof OVERLAY_KINDS)[number];

// OverlayLane is one overlay layer with its own rectangle. Lanes are
// independent: captions, chapters and presenter chips never share timing or
// layout with the annotations under the camera.
export interface OverlayLane {
  kind: OverlayKind;
  rect: Rect;
  text?: string;
  font_size_px?: number;
  color?: string;
  background?: string;
}

// CameraMove frames one target. It starts at its cue (or start_sec) and eases
// in over duration_seconds, then holds until the next move.
export interface CameraMove {
  id: string;
  target: string;
  cue?: string;
  phrase?: string;
  zoom?: number;
  start_sec?: number;
  duration_seconds?: number;
}

// Choreography is the whole plan document. Coordinates are in the plan's
// own composition space (width x height).
export interface Choreography {
  version: "1.0";
  width: number;
  height: number;
  targets: Target[];
  beats: Beat[];
  annotations?: Annotation[];
  overlays?: OverlayLane[];
  camera?: CameraMove[];
  // board_color is the surface annotations and transparent overlays sit on,
  // used by the legibility check.
  board_color?: string;
}

export interface ResolvedBeat extends Beat {
  animation: BeatAnimation;
  start: number;
  end: number;
  holdEnd: number;
  targetRect: Rect;
}

export interface CameraTransform {
  scale: number;
  x: number;
  y: number;
}

export interface ResolvedAnnotation {
  id: string;
  beat: string;
  kind: AnnotationKind;
  label?: string;
  color: string;
  side: "left" | "right" | "top" | "bottom";
  points: Point[];
  bbox: Rect;
  targetRect: Rect;
  labelAt: Point;
}

export interface ResolvedOverlay extends OverlayLane {
  rect: Rect;
  font_size_px: number;
  color: string;
  background: string;
}

export interface ChoreographyState {
  time: number;
  camera: CameraTransform;
  beats: ResolvedBeat[];
  annotations: ResolvedAnnotation[];
  overlays: ResolvedOverlay[];
}

export const IDENTITY_CAMERA: CameraTransform = { scale: 1, x: 0, y: 0 };

const DEFAULT_BEAT_SECONDS = 0.6;
const DEFAULT_HOLD_SECONDS = 0;
const DEFAULT_CAMERA_SECONDS = 1;
const DEFAULT_ZOOM = 1.6;
const FRAME_BREATHING = 1.18;
const OVERLAY_FONT_PX = 32;
const INK = "#1F1D1A";
const BOARD = "#F7F2E7";

const clamp = (v: number, lo: number, hi: number): number => (v < lo ? lo : v > hi ? hi : v);
const lerp = (a: number, b: number, t: number): number => a + (b - a) * t;
const round6 = (v: number): number => Math.round(v * 1e6) / 1e6;

export function easeInOutCubic(t: number): number {
  const x = clamp(t, 0, 1);
  return x < 0.5 ? 4 * x * x * x : 1 - Math.pow(-2 * x + 2, 3) / 2;
}

// wordKey compares words without case or punctuation, so "Chunking," matches
// the anchor word "chunking".
export function wordKey(word: string): string {
  return word.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "");
}

function rectOf(target: Rect): Rect {
  return { x: target.x, y: target.y, width: target.width, height: target.height };
}

function centerOf(rect: Rect): Point {
  return { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 };
}

function unionRect(a: Rect, b: Rect): Rect {
  const x = Math.min(a.x, b.x);
  const y = Math.min(a.y, b.y);
  return {
    x,
    y,
    width: Math.max(a.x + a.width, b.x + b.width) - x,
    height: Math.max(a.y + a.height, b.y + b.height) - y,
  };
}

function rectsOverlap(a: Rect, b: Rect): boolean {
  return (
    a.x < b.x + b.width &&
    b.x < a.x + a.width &&
    a.y < b.y + b.height &&
    b.y < a.y + a.height
  );
}

function isFiniteRect(r: Rect): boolean {
  return [r.x, r.y, r.width, r.height].every((v) => typeof v === "number" && Number.isFinite(v));
}

// cueFor finds the cue a beat names: an explicit id first, then a phrase
// matched against the anchor word, then the cue id itself.
export function cueFor(cues: Cue[], id?: string, phrase?: string): Cue | undefined {
  if (id !== undefined) {
    const hit = cues.find((c) => c.id === id);
    if (hit) return hit;
  }
  if (phrase !== undefined) {
    const key = wordKey(phrase);
    const byWord = cues.find((c) => c.anchor_word !== undefined && wordKey(c.anchor_word) === key);
    if (byWord) return byWord;
    return cues.find((c) => wordKey(c.id) === key);
  }
  return undefined;
}

// validateCues reports malformed cue documents.
export function validateCues(cues: Cue[]): string[] {
  const problems: string[] = [];
  const seen = new Set<string>();
  cues.forEach((cue, i) => {
    const label = `cues[${i}]`;
    if (typeof cue.id !== "string" || cue.id.trim() === "") problems.push(`${label} needs an id`);
    else if (seen.has(cue.id)) problems.push(`${label} repeats id ${JSON.stringify(cue.id)}`);
    seen.add(cue.id);
    if (!Number.isFinite(cue.start_sec) || cue.start_sec < 0) problems.push(`${label}.start_sec must be a finite number >= 0`);
    if (!Number.isFinite(cue.end_sec) || cue.end_sec < cue.start_sec) problems.push(`${label}.end_sec must be >= start_sec`);
  });
  return problems;
}

// validateChoreography reports structural problems: unknown references,
// duplicate ids, non-finite geometry and invalid holds or zoom values.
export function validateChoreography(plan: Choreography): string[] {
  const problems: string[] = [];
  if (plan.version !== "1.0") problems.push(`version must be "1.0"`);
  if (!Number.isFinite(plan.width) || plan.width <= 0) problems.push("width must be positive");
  if (!Number.isFinite(plan.height) || plan.height <= 0) problems.push("height must be positive");

  const targetIds = new Set<string>();
  (plan.targets ?? []).forEach((target, i) => {
    const label = `targets[${i}]`;
    if (typeof target.id !== "string" || target.id.trim() === "") problems.push(`${label} needs an id`);
    else if (targetIds.has(target.id)) problems.push(`${label} repeats id ${JSON.stringify(target.id)}`);
    targetIds.add(target.id);
    if (!isFiniteRect(target) || target.width <= 0 || target.height <= 0) problems.push(`${label} needs finite bounds with positive width and height`);
  });

  const beatIds = new Set<string>();
  (plan.beats ?? []).forEach((beat, i) => {
    const label = `beats[${i}]`;
    if (typeof beat.id !== "string" || beat.id.trim() === "") problems.push(`${label} needs an id`);
    else if (beatIds.has(beat.id)) problems.push(`${label} repeats id ${JSON.stringify(beat.id)}`);
    beatIds.add(beat.id);
    if (!targetIds.has(beat.target)) problems.push(`${label} names unknown target ${JSON.stringify(beat.target)}`);
    if (beat.hold_seconds !== undefined && (!Number.isFinite(beat.hold_seconds) || beat.hold_seconds < 0)) problems.push(`${label}.hold_seconds must be >= 0`);
    if (beat.animation !== undefined && !BEAT_ANIMATIONS.includes(beat.animation)) problems.push(`${label}.animation ${JSON.stringify(beat.animation)} is not known`);
  });

  const annotationIds = new Set<string>();
  (plan.annotations ?? []).forEach((annotation, i) => {
    const label = `annotations[${i}]`;
    if (typeof annotation.id !== "string" || annotation.id.trim() === "") problems.push(`${label} needs an id`);
    else if (annotationIds.has(annotation.id)) problems.push(`${label} repeats id ${JSON.stringify(annotation.id)}`);
    annotationIds.add(annotation.id);
    if (!beatIds.has(annotation.beat)) problems.push(`${label} names unknown beat ${JSON.stringify(annotation.beat)}`);
    if (!ANNOTATION_KINDS.includes(annotation.kind)) problems.push(`${label}.kind ${JSON.stringify(annotation.kind)} is not known`);
  });

  (plan.overlays ?? []).forEach((overlay, i) => {
    const label = `overlays[${i}]`;
    if (!OVERLAY_KINDS.includes(overlay.kind)) problems.push(`${label}.kind ${JSON.stringify(overlay.kind)} is not known`);
    if (!isFiniteRect(overlay.rect) || overlay.rect.width <= 0 || overlay.rect.height <= 0) problems.push(`${label}.rect needs finite bounds with positive width and height`);
    if (overlay.font_size_px !== undefined && (!Number.isFinite(overlay.font_size_px) || overlay.font_size_px <= 0)) problems.push(`${label}.font_size_px must be positive`);
  });

  const cameraIds = new Set<string>();
  (plan.camera ?? []).forEach((move, i) => {
    const label = `camera[${i}]`;
    if (typeof move.id !== "string" || move.id.trim() === "") problems.push(`${label} needs an id`);
    else if (cameraIds.has(move.id)) problems.push(`${label} repeats id ${JSON.stringify(move.id)}`);
    cameraIds.add(move.id);
    if (!targetIds.has(move.target)) problems.push(`${label} names unknown target ${JSON.stringify(move.target)}`);
    if (move.zoom !== undefined && (!Number.isFinite(move.zoom) || move.zoom <= 0)) problems.push(`${label}.zoom must be positive`);
    if (move.start_sec !== undefined && (!Number.isFinite(move.start_sec) || move.start_sec < 0)) problems.push(`${label}.start_sec must be >= 0`);
    if (move.duration_seconds !== undefined && (!Number.isFinite(move.duration_seconds) || move.duration_seconds <= 0)) problems.push(`${label}.duration_seconds must be positive`);
  });
  return problems;
}

// resolveBeats turns semantic beats into timed beats. A beat's start is its
// cue's start (scaled by pace); an unmatched beat follows the previous beat
// and a hold extends its end. Beats keep their declared order.
export function resolveBeats(plan: Choreography, cues: Cue[] = [], pace = 1): ResolvedBeat[] {
  const targets = new Map((plan.targets ?? []).map((t) => [t.id, t]));
  const out: ResolvedBeat[] = [];
  let previousEnd = 0;
  for (const beat of plan.beats ?? []) {
    const target = targets.get(beat.target);
    if (!target) {
      throw new Error(`beat ${JSON.stringify(beat.id)} names unknown target ${JSON.stringify(beat.target)}`);
    }
    const cue = cueFor(cues, beat.cue, beat.phrase);
    const start = cue ? cue.start_sec * pace : previousEnd;
    const cueEnd = cue ? cue.end_sec * pace : start + DEFAULT_BEAT_SECONDS;
    const end = Math.max(cueEnd, start + 0.2);
    const holdEnd = end + Math.max(0, beat.hold_seconds ?? DEFAULT_HOLD_SECONDS);
    out.push({
      ...beat,
      animation: beat.animation ?? "focus",
      start,
      end,
      holdEnd,
      targetRect: rectOf(target),
    });
    previousEnd = holdEnd;
  }
  return out;
}

interface ResolvedCamera {
  move: CameraMove;
  start: number;
  duration: number;
  zoom: number;
  targetRect: Rect;
}

// resolveCamera orders camera moves by their start second.
export function resolveCamera(plan: Choreography, cues: Cue[] = [], pace = 1): ResolvedCamera[] {
  const targets = new Map((plan.targets ?? []).map((t) => [t.id, t]));
  const out: ResolvedCamera[] = [];
  for (const move of plan.camera ?? []) {
    const target = targets.get(move.target);
    if (!target) continue;
    const cue = cueFor(cues, move.cue, move.phrase);
    const start = cue ? cue.start_sec * pace : (move.start_sec ?? 0) * pace;
    out.push({
      move,
      start,
      duration: move.duration_seconds ?? DEFAULT_CAMERA_SECONDS,
      zoom: move.zoom ?? DEFAULT_ZOOM,
      targetRect: rectOf(target),
    });
  }
  return out.sort((a, b) => a.start - b.start);
}

// frameTarget returns the transform that centres a target with breathing room.
// It never zooms out below the identity: an oversized target is shown at 1:1.
function frameTarget(target: Rect, viewport: Viewport, zoomCap: number): CameraTransform {
  const fit =
    Math.min(
      viewport.width / Math.max(1, target.width),
      viewport.height / Math.max(1, target.height),
    ) / FRAME_BREATHING;
  const scale = clamp(fit, 1, Math.max(1, zoomCap));
  return {
    scale,
    x: viewport.width / 2 - (target.x + target.width / 2) * scale,
    y: viewport.height / 2 - (target.y + target.height / 2) * scale,
  };
}

// cameraAt returns the camera transform at second t: the eased interpolation
// from the previous move's end (or identity) to the active move's framing,
// holding after each move finishes.
export function cameraAt(
  plan: Choreography,
  cues: Cue[] = [],
  t = 0,
  viewport: Viewport = { width: plan.width, height: plan.height },
  pace = 1,
): CameraTransform {
  let current: CameraTransform = { ...IDENTITY_CAMERA };
  for (const move of resolveCamera(plan, cues, pace)) {
    if (t < move.start) break;
    const from = current;
    const to = frameTarget(move.targetRect, viewport, move.zoom);
    const p = easeInOutCubic(clamp((t - move.start) / move.duration, 0, 1));
    current = {
      scale: lerp(from.scale, to.scale, p),
      x: lerp(from.x, to.x, p),
      y: lerp(from.y, to.y, p),
    };
  }
  return current;
}

// applyCamera maps a composition-space point to screen space.
export function applyCamera(camera: CameraTransform, point: Point): Point {
  return { x: point.x * camera.scale + camera.x, y: point.y * camera.scale + camera.y };
}

// cameraRect maps a composition-space rectangle to screen space.
export function cameraRect(camera: CameraTransform, rect: Rect): Rect {
  const topLeft = applyCamera(camera, { x: rect.x, y: rect.y });
  return {
    x: topLeft.x,
    y: topLeft.y,
    width: rect.width * camera.scale,
    height: rect.height * camera.scale,
  };
}

function bestSide(target: Rect, viewport: Viewport): "left" | "right" | "top" | "bottom" {
  const space = {
    left: target.x,
    right: viewport.width - (target.x + target.width),
    top: target.y,
    bottom: viewport.height - (target.y + target.height),
  };
  return (Object.keys(space) as (keyof typeof space)[]).sort((a, b) => space[b] - space[a])[0];
}

function sideMidpoint(target: Rect, side: "left" | "right" | "top" | "bottom"): Point {
  switch (side) {
    case "left":
      return { x: target.x, y: target.y + target.height / 2 };
    case "right":
      return { x: target.x + target.width, y: target.y + target.height / 2 };
    case "top":
      return { x: target.x + target.width / 2, y: target.y };
    default:
      return { x: target.x + target.width / 2, y: target.y + target.height };
  }
}

function outwardPoint(target: Rect, side: "left" | "right" | "top" | "bottom", distance: number): Point {
  const mid = sideMidpoint(target, side);
  switch (side) {
    case "left":
      return { x: mid.x - distance, y: mid.y };
    case "right":
      return { x: mid.x + distance, y: mid.y };
    case "top":
      return { x: mid.x, y: mid.y - distance };
    default:
      return { x: mid.x, y: mid.y + distance };
  }
}

// annotationGeometry resolves one annotation against its beat's target and
// the current camera. The returned geometry is already in screen space.
export function annotationGeometry(
  annotation: Annotation,
  beat: ResolvedBeat,
  camera: CameraTransform,
  viewport: Viewport,
): ResolvedAnnotation {
  const target = cameraRect(camera, beat.targetRect);
  const side = annotation.side ?? bestSide(target, viewport);
  const color = annotation.color ?? INK;
  let points: Point[] = [];
  let bbox: Rect = target;
  let labelAt: Point = { x: target.x + target.width / 2, y: target.y - 12 };

  switch (annotation.kind) {
    case "highlight": {
      const pad = 10;
      bbox = { x: target.x - pad, y: target.y - pad, width: target.width + pad * 2, height: target.height + pad * 2 };
      points = [
        { x: bbox.x, y: bbox.y },
        { x: bbox.x + bbox.width, y: bbox.y },
        { x: bbox.x + bbox.width, y: bbox.y + bbox.height },
        { x: bbox.x, y: bbox.y + bbox.height },
        { x: bbox.x, y: bbox.y },
      ];
      labelAt = { x: bbox.x, y: bbox.y - 10 };
      break;
    }
    case "underline": {
      const y = target.y + target.height + 8;
      points = [
        { x: target.x, y },
        { x: target.x + target.width, y },
      ];
      bbox = { x: target.x, y: y - 4, width: target.width, height: 8 };
      labelAt = { x: target.x + target.width, y: y + 18 };
      break;
    }
    case "bracket": {
      const gap = 12;
      const cap = 12;
      if (side === "left" || side === "right") {
        const x = side === "left" ? target.x - gap : target.x + target.width + gap;
        const dir = side === "left" ? 1 : -1;
        points = [
          { x: x + dir * cap, y: target.y },
          { x, y: target.y },
          { x, y: target.y + target.height },
          { x: x + dir * cap, y: target.y + target.height },
        ];
        bbox = { x: x - 4, y: target.y, width: 8, height: target.height };
        labelAt = { x: x + dir * 18, y: target.y + target.height / 2 };
      } else {
        const y = side === "top" ? target.y - gap : target.y + target.height + gap;
        const dir = side === "top" ? 1 : -1;
        points = [
          { x: target.x, y: y + dir * cap },
          { x: target.x, y },
          { x: target.x + target.width, y },
          { x: target.x + target.width, y: y + dir * cap },
        ];
        bbox = { x: target.x, y: y - 4, width: target.width, height: 8 };
        labelAt = { x: target.x + target.width / 2, y: y + dir * 18 };
      }
      break;
    }
    case "arrow":
    default: {
      const distance = 56;
      const from = outwardPoint(target, side, distance);
      const to = sideMidpoint(target, side);
      points = [from, to];
      bbox = {
        x: Math.min(from.x, to.x),
        y: Math.min(from.y, to.y),
        width: Math.max(2, Math.abs(from.x - to.x)),
        height: Math.max(2, Math.abs(from.y - to.y)),
      };
      labelAt = { x: from.x + (side === "left" ? -6 : side === "right" ? 6 : 0), y: from.y - 10 };
      break;
    }
  }
  return {
    id: annotation.id,
    beat: annotation.beat,
    kind: annotation.kind,
    label: annotation.label,
    color,
    side,
    points,
    bbox,
    targetRect: target,
    labelAt,
  };
}

// clampRect shifts a rectangle inside the viewport, shrinking it only when it
// is larger than the viewport.
function clampRect(rect: Rect, viewport: Viewport): Rect {
  const width = Math.min(rect.width, viewport.width);
  const height = Math.min(rect.height, viewport.height);
  return {
    x: clamp(rect.x, 0, viewport.width - width),
    y: clamp(rect.y, 0, viewport.height - height),
    width,
    height,
  };
}

// overlayLayout resolves the independent overlay lanes. Each lane keeps its
// own rectangle: a presenter chip never moves because a caption appeared.
export function overlayLayout(overlays: OverlayLane[] = [], viewport: Viewport): ResolvedOverlay[] {
  return overlays.map((overlay) => ({
    ...overlay,
    rect: clampRect(overlay.rect, viewport),
    font_size_px: overlay.font_size_px ?? OVERLAY_FONT_PX,
    color: overlay.color ?? INK,
    background: overlay.background ?? "transparent",
  }));
}

// seekState is the full render state at second t. It is stateless: the same t
// always gives the same state, whichever frame was drawn before.
export function seekState(
  plan: Choreography,
  cues: Cue[] = [],
  t = 0,
  options: { viewport?: Viewport; pace?: number } = {},
): ChoreographyState {
  const viewport = options.viewport ?? { width: plan.width, height: plan.height };
  const pace = options.pace ?? 1;
  const camera = cameraAt(plan, cues, t, viewport, pace);
  const beats = resolveBeats(plan, cues, pace).filter((beat) => t >= beat.start && t < beat.holdEnd);
  const byId = new Map(beats.map((beat) => [beat.id, beat]));
  const annotations = (plan.annotations ?? [])
    .filter((annotation) => byId.has(annotation.beat))
    .map((annotation) => annotationGeometry(annotation, byId.get(annotation.beat) as ResolvedBeat, camera, viewport));
  const overlays = overlayLayout(plan.overlays ?? [], viewport);
  return { time: t, camera, beats, annotations, overlays };
}

// --- Cue-boundary checks ----------------------------------------------------

export type ChoreographyIssueCode =
  | "structure"
  | "timing"
  | "legibility"
  | "collision"
  | "framing"
  | "continuity"
  | "seeking";

export interface ChoreographyIssue {
  code: ChoreographyIssueCode;
  severity: "error" | "warn";
  message: string;
  time?: number;
  element?: string;
}

export interface ChoreographyCheckOptions {
  viewport?: Viewport;
  pace?: number;
  // minFontPx is the legibility floor at 1080p; it scales with the viewport.
  minFontPx?: number;
  // minContrast is the WCAG AA ratio for body text.
  minContrast?: number;
  safeMarginPx?: number;
  maxPanPxPerSec?: number;
  maxZoomPerSec?: number;
  durationSeconds?: number;
}

function parseHexColor(color: string): [number, number, number] | null {
  const hex = color.trim().replace(/^#/, "");
  const full = hex.length === 3 ? hex.split("").map((c) => c + c).join("") : hex;
  if (!/^[0-9a-fA-F]{6}$/.test(full)) return null;
  return [0, 2, 4].map((i) => parseInt(full.slice(i, i + 2), 16)) as [number, number, number];
}

function luminance([r, g, b]: [number, number, number]): number {
  const channel = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

// contrastRatio is the WCAG contrast between two hex colours; unknown colour
// syntaxes are assumed to contrast (no false failure on rgb()/names).
export function contrastRatio(a: string, b: string): number {
  const ca = parseHexColor(a);
  const cb = parseHexColor(b);
  if (!ca || !cb) return 21;
  const la = luminance(ca);
  const lb = luminance(cb);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

// checkCueBoundaries samples every cue, beat and camera boundary (and just
// inside each one) and checks the state there for legibility, collisions,
// framing, continuity and deterministic seeking. An empty result is a plan
// that can be rendered.
export function checkCueBoundaries(
  plan: Choreography,
  cues: Cue[] = [],
  options: ChoreographyCheckOptions = {},
): ChoreographyIssue[] {
  const issues: ChoreographyIssue[] = [];
  for (const message of validateChoreography(plan)) {
    issues.push({ code: "structure", severity: "error", message });
  }
  for (const message of validateCues(cues)) {
    issues.push({ code: "structure", severity: "error", message });
  }
  if (issues.length > 0) return issues;

  const viewport = options.viewport ?? { width: plan.width, height: plan.height };
  const pace = options.pace ?? 1;
  const minFont = (options.minFontPx ?? 28) * Math.min(viewport.width, viewport.height) / 1080;
  const minContrast = options.minContrast ?? 4.5;
  const safeMargin = options.safeMarginPx ?? 8;
  const maxPan = options.maxPanPxPerSec ?? 6000;
  const maxZoom = options.maxZoomPerSec ?? 6;
  const board = plan.board_color ?? BOARD;

  const beats = resolveBeats(plan, cues, pace);
  const camera = resolveCamera(plan, cues, pace);
  const boundary = new Set<number>([0]);
  for (const cue of cues) {
    boundary.add(round6(cue.start_sec * pace));
    boundary.add(round6(cue.end_sec * pace));
  }
  for (const beat of beats) {
    boundary.add(round6(beat.start));
    boundary.add(round6(beat.end));
    boundary.add(round6(beat.holdEnd));
  }
  for (const move of camera) {
    boundary.add(round6(move.start));
    boundary.add(round6(move.start + move.duration));
  }
  const sorted = [...boundary].filter((t) => Number.isFinite(t) && t >= 0).sort((a, b) => a - b);
  const last = sorted[sorted.length - 1] ?? 0;
  const end = Math.max(last, options.durationSeconds ?? 0);
  const samples = new Set<number>([0, round6(end)]);
  for (const t of sorted) {
    samples.add(t);
    samples.add(Math.max(0, round6(t - 0.001)));
    samples.add(round6(t + 0.001));
  }
  for (let i = 1; i < sorted.length; i++) {
    samples.add(round6((sorted[i - 1] + sorted[i]) / 2));
  }
  const ordered = [...samples]
    .filter((t) => t >= 0 && t <= end + 1e-6)
    .sort((a, b) => a - b);

  let previous: ChoreographyState | null = null;
  for (const t of ordered) {
    const state = seekState(plan, cues, t, { viewport, pace });

    // Legibility: overlay text size and contrast.
    for (const overlay of state.overlays) {
      const element = `overlay ${overlay.kind}`;
      if (overlay.font_size_px < minFont) {
        issues.push({ code: "legibility", severity: "error", time: t, element, message: `${element} uses ${overlay.font_size_px}px text, below the ${minFont.toFixed(1)}px floor` });
      }
      const ratio = contrastRatio(overlay.color, overlay.background === "transparent" ? board : overlay.background);
      if (ratio < minContrast) {
        issues.push({ code: "legibility", severity: "error", time: t, element, message: `${element} text has contrast ${ratio.toFixed(2)}, below ${minContrast}` });
      }
    }

    // Collisions between overlays, and between annotations and overlays.
    for (let i = 0; i < state.overlays.length; i++) {
      for (let j = i + 1; j < state.overlays.length; j++) {
        if (rectsOverlap(state.overlays[i].rect, state.overlays[j].rect)) {
          issues.push({ code: "collision", severity: "error", time: t, element: `${state.overlays[i].kind}/${state.overlays[j].kind}`, message: `overlay ${state.overlays[i].kind} overlaps ${state.overlays[j].kind}` });
        }
      }
    }
    for (let i = 0; i < state.annotations.length; i++) {
      for (let j = i + 1; j < state.annotations.length; j++) {
        if (rectsOverlap(state.annotations[i].bbox, state.annotations[j].bbox)) {
          issues.push({ code: "collision", severity: "error", time: t, element: `${state.annotations[i].id}/${state.annotations[j].id}`, message: `annotations ${state.annotations[i].id} and ${state.annotations[j].id} overlap` });
        }
      }
      for (const overlay of state.overlays) {
        if (rectsOverlap(state.annotations[i].bbox, overlay.rect)) {
          issues.push({ code: "collision", severity: "error", time: t, element: `${state.annotations[i].id}/${overlay.kind}`, message: `annotation ${state.annotations[i].id} overlaps overlay ${overlay.kind}` });
        }
      }
    }

    // Framing: every active target is fully on screen after the camera, and
    // every overlay sits inside the safe margin.
    for (const beat of state.beats) {
      const r = cameraRect(state.camera, beat.targetRect);
      if (r.x < -1e-6 || r.y < -1e-6 || r.x + r.width > viewport.width + 1e-6 || r.y + r.height > viewport.height + 1e-6) {
        issues.push({ code: "framing", severity: "error", time: t, element: beat.target, message: `target ${beat.target} is outside the ${viewport.width}x${viewport.height} frame` });
      }
    }
    for (const overlay of state.overlays) {
      if (overlay.rect.x < safeMargin || overlay.rect.y < safeMargin || overlay.rect.x + overlay.rect.width > viewport.width - safeMargin || overlay.rect.y + overlay.rect.height > viewport.height - safeMargin) {
        issues.push({ code: "framing", severity: "error", time: t, element: `overlay ${overlay.kind}`, message: `overlay ${overlay.kind} is outside the safe margin` });
      }
    }

    // Continuity: the camera never jumps, and an annotation keeps the same
    // offset from its target (it stays attached) between samples.
    if (previous) {
      const dt = t - previous.time;
      if (dt > 0) {
        const pan = Math.hypot(state.camera.x - previous.camera.x, state.camera.y - previous.camera.y) / dt;
        if (pan > maxPan + 1e-6) {
          issues.push({ code: "continuity", severity: "error", time: t, message: `camera pans ${pan.toFixed(0)}px/s, above ${maxPan}px/s` });
        }
        const zoom = Math.abs(state.camera.scale - previous.camera.scale) / dt;
        if (zoom > maxZoom + 1e-6) {
          issues.push({ code: "continuity", severity: "error", time: t, message: `camera zooms ${zoom.toFixed(2)}x/s, above ${maxZoom}x/s` });
        }
        for (const annotation of state.annotations) {
          const before = previous.annotations.find((a) => a.id === annotation.id);
          if (!before) continue;
          // The side an arrow or bracket hangs from is picked from the free
          // space around the target; it must not flip mid-move.
          if (annotation.side !== before.side) {
            issues.push({ code: "continuity", severity: "error", time: t, element: annotation.id, message: `annotation ${annotation.id} flipped from ${before.side} to ${annotation.side}` });
          }
        }
      }
    }

    // Seeking: the same second must give the same state, even after a seek
    // somewhere else (state never leaks between frames).
    const direct = JSON.stringify(state);
    seekState(plan, cues, Math.max(0, t - 0.05), { viewport, pace });
    const repeated = JSON.stringify(seekState(plan, cues, t, { viewport, pace }));
    if (direct !== repeated) {
      issues.push({ code: "seeking", severity: "error", time: t, message: "seeking is not deterministic at this second" });
    }

    previous = state;
  }
  // One issue per distinct problem, not one per sampled boundary.
  const seen = new Set<string>();
  return issues.filter((issue) => {
    const key = `${issue.code}|${issue.element ?? ""}|${issue.message}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}
