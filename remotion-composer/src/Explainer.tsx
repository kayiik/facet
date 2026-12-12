import {
  AbsoluteFill,
  Audio,
  Freeze,
  Img,
  OffthreadVideo,
  Sequence,
  interpolate,
  spring,
  useCurrentFrame,
  useVideoConfig,
} from "remotion";
import { TextCard } from "./components/TextCard";
import { StatCard } from "./components/StatCard";
import { CalloutBox } from "./components/CalloutBox";
import { ComparisonCard } from "./components/ComparisonCard";
import { BarChart } from "./components/charts/BarChart";
import { LineChart } from "./components/charts/LineChart";
import { PieChart } from "./components/charts/PieChart";
import { KPIGrid } from "./components/charts/KPIGrid";
import { ProgressBar } from "./components/ProgressBar";
import { CAPTION_EDGE, CAPTION_SAFE_BOTTOM, CaptionOverlay, WordCaption } from "./components/CaptionOverlay";
import { SectionTitle } from "./components/SectionTitle";
import { StatReveal } from "./components/StatReveal";
import { HeroTitle } from "./components/HeroTitle";
import { AnimeScene } from "./components/AnimeScene";
import type { CameraMotion } from "./components/AnimeScene";
import { TerminalScene } from "./components/TerminalScene";
import type { TerminalStep } from "./components/TerminalScene";
import { ScreenshotScene } from "./components/ScreenshotScene";
import type { ScreenshotStep } from "./components/ScreenshotScene";
import { ProviderChip } from "./components/ProviderChip";
import { resolveAsset } from "./lib/resolveAsset";
import { resolveCue, resolveCueEnd, type CueMap } from "./lib/cues";
import type { ParticleType } from "./components/ParticleOverlay";
import { resolveTheme, type ThemeConfig } from "./themes";
import { TransitionFrame, type TransitionKind } from "./transitions";
import { duckMultiplier, type DuckConfig } from "./audio";
import { Stage } from "./stage";

// Transitions. A cut's `transition` is the move INTO the next cut. The next cut
// still starts at its own in_seconds; the outgoing cut keeps rendering beneath
// it for `transition_duration` seconds while the incoming cut animates in. So
// every cut's in/out times stay exactly where they were authored, and the
// last cut never needs a transition.

// ---------------------------------------------------------------------------
// Animated Background — Gradient Mesh + Floating Orbs
// ---------------------------------------------------------------------------

// Parse hex color to RGB components
function hexToRgb(hex: string): { r: number; g: number; b: number } {
  const clean = hex.replace("#", "");
  const bigint = parseInt(clean.length === 3
    ? clean.split("").map(c => c + c).join("")
    : clean, 16);
  return { r: (bigint >> 16) & 255, g: (bigint >> 8) & 255, b: bigint & 255 };
}

// Detect if a color is "light" (for choosing grid/overlay treatment)
function isLightColor(hex: string): boolean {
  const { r, g, b } = hexToRgb(hex);
  return (r * 299 + g * 587 + b * 114) / 1000 > 128;
}

// Scrim painted behind a hero title. It has to wash *away* from the theme's
// text color: a dark scrim under a light theme's dark text drops the pair to
// ~3.4:1, which is the same legibility bug in reverse.
function heroScrim(theme: ThemeConfig): string {
  const { r, g, b } = hexToRgb(
    isLightColor(theme.backgroundColor) ? "#FFFFFF" : "#0F172A"
  );
  return (
    `radial-gradient(ellipse at center, rgba(${r},${g},${b},0.35) 0%, ` +
    `rgba(${r},${g},${b},0.55) 100%)`
  );
}

// Darken/lighten a color by mixing toward black or white
function shiftColor(hex: string, amount: number): string {
  const { r, g, b } = hexToRgb(hex);
  const clamp = (v: number) => Math.max(0, Math.min(255, Math.round(v)));
  if (amount < 0) {
    // Darken
    const f = 1 + amount;
    return `rgb(${clamp(r * f)}, ${clamp(g * f)}, ${clamp(b * f)})`;
  }
  // Lighten
  return `rgb(${clamp(r + (255 - r) * amount)}, ${clamp(g + (255 - g) * amount)}, ${clamp(b + (255 - b) * amount)})`;
}

const AnimatedBackground: React.FC<{ theme: ThemeConfig }> = ({ theme }) => {
  const frame = useCurrentFrame();
  const { fps, durationInFrames } = useVideoConfig();

  const bg = theme.backgroundColor;
  const primary = theme.primaryColor;
  const accent = theme.accentColor;
  const surface = theme.surfaceColor;
  const light = isLightColor(bg);

  // Slow-moving gradient angles
  const angle1 = 135 + Math.sin(frame / (fps * 8)) * 30;

  // Build gradient from theme colors instead of hardcoded dark blue
  const { r: bgR, g: bgG, b: bgB } = hexToRgb(bg);
  const { r: priR, g: priG, b: priB } = hexToRgb(primary);
  const { r: accR, g: accG, b: accB } = hexToRgb(accent);

  const gradient = `
    radial-gradient(ellipse at ${30 + Math.sin(frame / (fps * 10)) * 20}% ${40 + Math.cos(frame / (fps * 8)) * 20}%,
      rgba(${priR}, ${priG}, ${priB}, 0.15) 0%, transparent 60%),
    radial-gradient(ellipse at ${70 + Math.cos(frame / (fps * 7)) * 20}% ${60 + Math.sin(frame / (fps * 9)) * 25}%,
      rgba(${accR}, ${accG}, ${accB}, 0.1) 0%, transparent 55%),
    linear-gradient(${angle1}deg, ${bg} 0%, ${shiftColor(bg, light ? -0.05 : 0.05)} 40%, ${surface} 70%, ${bg} 100%)
  `;

  // Floating orbs — derived from theme chart colors with low opacity
  const orbColors = theme.chartColors.slice(0, 5);
  const orbOpacity = light ? 0.06 : 0.08;
  const orbs = [
    { x: 20, y: 30, size: 300, color: orbColors[0] || primary, speedX: 7, speedY: 11 },
    { x: 70, y: 60, size: 250, color: orbColors[1] || accent, speedX: 9, speedY: 8 },
    { x: 40, y: 80, size: 200, color: orbColors[2] || primary, speedX: 13, speedY: 6 },
    { x: 80, y: 20, size: 350, color: orbColors[3] || accent, speedX: 11, speedY: 14 },
    { x: 10, y: 70, size: 180, color: orbColors[4] || primary, speedX: 8, speedY: 10 },
  ];

  // Grid and overlay colors adapt to light vs dark backgrounds
  const gridColor = light ? "rgba(0,0,0,0.03)" : "rgba(255,255,255,0.02)";
  const fadeColor = light
    ? `rgba(${bgR},${bgG},${bgB},0.2)`
    : `rgba(${bgR},${bgG},${bgB},0.4)`;

  return (
    <AbsoluteFill style={{ background: gradient }}>
      {/* Floating glow orbs */}
      {orbs.map((orb, i) => {
        const ox = orb.x + Math.sin(frame / (fps * orb.speedX)) * 15;
        const oy = orb.y + Math.cos(frame / (fps * orb.speedY)) * 12;
        const { r, g, b } = hexToRgb(orb.color);
        return (
          <div
            key={i}
            style={{
              position: "absolute",
              left: `${ox}%`,
              top: `${oy}%`,
              width: orb.size,
              height: orb.size,
              borderRadius: "50%",
              background: `rgba(${r}, ${g}, ${b}, ${orbOpacity})`,
              filter: `blur(${orb.size * 0.4}px)`,
              transform: "translate(-50%, -50%)",
              willChange: "transform",
            }}
          />
        );
      })}

      {/* Subtle grid overlay */}
      <div
        style={{
          position: "absolute",
          inset: 0,
          backgroundImage: `
            linear-gradient(${gridColor} 1px, transparent 1px),
            linear-gradient(90deg, ${gridColor} 1px, transparent 1px)
          `,
          backgroundSize: "60px 60px",
          opacity: 0.5 + Math.sin(frame / (fps * 20)) * 0.2,
        }}
      />

      {/* Top gradient fade for depth */}
      <div
        style={{
          position: "absolute",
          top: 0,
          left: 0,
          right: 0,
          height: "30%",
          background: `linear-gradient(to bottom, ${fadeColor}, transparent)`,
        }}
      />
    </AbsoluteFill>
  );
};

// ---------------------------------------------------------------------------
// Types — aligned with edit_decisions artifact schema
// ---------------------------------------------------------------------------

interface Cut {
  id: string;
  source?: string;
  in_seconds: number;
  out_seconds: number;
  // Audio-marker cue id: the cut starts and ends at the cue's times, scaled
  // by pace, falling back to in/out_seconds when the cue is missing.
  cue?: string;
  type?: string;
  // "image" or "video" when the source's extension doesn't say which it is.
  media_kind?: "image" | "video";
  // Component-specific props
  text?: string;
  stat?: string;
  subtitle?: string;
  callout_type?: "info" | "warning" | "tip" | "quote";
  title?: string;
  // Video source trim — seek to this point in the source before playback.
  // Defaults to 0 (play from beginning). Use this instead of in_seconds for source trimming.
  source_in_seconds?: number;
  // Comparison props
  leftLabel?: string;
  rightLabel?: string;
  leftValue?: string;
  rightValue?: string;
  // Chart props
  chartData?: any[];
  chartSeries?: any[];
  chartColors?: string[];
  chartAnimation?: string;
  donut?: boolean;
  centerLabel?: string;
  centerValue?: string;
  showGrid?: boolean;
  showValues?: boolean;
  showLegend?: boolean;
  showMarkers?: boolean;
  xLabel?: string;
  yLabel?: string;
  columns?: 2 | 3 | 4;
  // Progress bar props
  progress?: number;
  progressLabel?: string;
  progressColor?: string;
  progressAnimation?: string;
  progressSegments?: any[];
  // Hero title props (when used as scene, not overlay)
  heroSubtitle?: string;
  // Styling overrides
  backgroundColor?: string;
  cardBackgroundColor?: string; // Inner card surface (comparison); defaults to theme.surfaceColor
  backgroundImage?: string; // AI-generated or stock image rendered behind the component
  backgroundVideo?: string; // Video clip rendered behind the component (takes priority over backgroundImage)
  backgroundVideoStart?: number; // Seek position in seconds for background video (default 0)
  backgroundOverlay?: number; // Opacity of dark overlay on backgroundImage/backgroundVideo (0-1, default 0.55)
  color?: string;
  accentColor?: string;
  fontSize?: number;
  // Animation & transitions
  animation?: string;
  transition?: TransitionKind;
  transition_duration?: number;
  // Anime scene props (type: "anime_scene")
  images?: string[];
  particles?: ParticleType;
  particleColor?: string;
  particleCount?: number;
  particleIntensity?: number;
  vignette?: boolean;
  lightingFrom?: string;
  lightingTo?: string;
  // Terminal scene props (type: "terminal_scene")
  steps?: TerminalStep[];
  terminalTitle?: string;
  prompt?: string;
  // Screenshot scene props (type: "screenshot_scene")
  screenshotSteps?: ScreenshotStep[];
  screenshotSize?: { width: number; height: number };
  cursorStartAt?: [number, number];
  // section_title / stat_reveal / provider_chip used as full-frame cuts
  providers?: string[];
  cycleSeconds?: number;
  label?: string;
  position?: string;
}

interface Overlay {
  type: "section_title" | "stat_reveal" | "hero_title" | "provider_chip";
  in_seconds: number;
  out_seconds: number;
  text?: string;
  subtitle?: string;
  accentColor?: string;
  position?: string;
  // provider_chip
  providers?: string[];
  cycleSeconds?: number;
  label?: string;
}

interface AudioLayer {
  src: string;
  volume?: number;
}

interface AudioConfig {
  narration?: AudioLayer;
  music?: AudioLayer & {
    fadeInSeconds?: number;
    fadeOutSeconds?: number;
    /** Start playback from this offset in seconds (skip quiet intros). */
    offsetSeconds?: number;
    /** Loop the music if it's shorter than the video duration. */
    loop?: boolean;
    /** Lower the music while narration speaks. */
    duck?: DuckConfig;
  };
  sfx?: { src: string; atSeconds: number; volume?: number }[];
}

export interface CaptionsConfig {
  words: WordCaption[];
  wordsPerPage?: number;
  highlightColor?: string;
  position?: "bottom" | "center" | "top";
  fontSize?: number;
  // Lowest edge a bottom caption may reach, as a share of frame height.
  // Defaults to 0.75 on vertical frames (clear of the social overlay band)
  // and 0.95 on landscape frames.
  safeAreaBottom?: number;
}

export interface ExplainerProps {
  [key: string]: unknown;
  cuts: Cut[];
  overlays?: Overlay[];
  captions?: CaptionsConfig;
  audio?: AudioConfig;
  // Audio-marker cues by beat id, and the pace scalar applied to them
  // (default 1.0). A cut naming a cue renders at the cue's times.
  cues?: CueMap;
  pace?: number;
}

// ---------------------------------------------------------------------------
// Image Extensions
// ---------------------------------------------------------------------------

const IMAGE_EXTENSIONS = [".png", ".jpg", ".jpeg", ".bmp", ".tiff", ".tif", ".webp"];
const VIDEO_EXTENSIONS = [".mp4", ".mov", ".webm", ".avi", ".mkv"];

function isImage(source: string): boolean {
  const lower = source.toLowerCase();
  return IMAGE_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

function isVideo(source: string): boolean {
  const lower = source.toLowerCase();
  return VIDEO_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

// ---------------------------------------------------------------------------
// Cinematic vignette overlay
// ---------------------------------------------------------------------------

const Vignette: React.FC = () => (
  <AbsoluteFill
    style={{
      background:
        "radial-gradient(ellipse at center, transparent 50%, rgba(0,0,0,0.6) 100%)",
      pointerEvents: "none",
    }}
  />
);

// ---------------------------------------------------------------------------
// Enhanced Image Scene — spring physics, parallax, variety
// ---------------------------------------------------------------------------

const ImageScene: React.FC<{ src: string; animation?: string }> = ({
  src,
  animation,
}) => {
  const frame = useCurrentFrame();
  const { fps, durationInFrames } = useVideoConfig();

  // Smooth spring fade-in
  const fadeIn = spring({ frame, fps, config: { damping: 18, stiffness: 80 } });

  // Fade-out for crossfade effect
  const fadeOutStart = durationInFrames - 8;
  const fadeOut = interpolate(frame, [fadeOutStart, durationInFrames], [1, 0.3], {
    extrapolateLeft: "clamp",
    extrapolateRight: "clamp",
  });

  let scale = 1;
  let translateX = 0;
  let translateY = 0;
  const anim = animation || "zoom-in";

  // Progress with easing — smoother than linear
  const progress = interpolate(frame, [0, durationInFrames], [0, 1], {
    extrapolateLeft: "clamp",
    extrapolateRight: "clamp",
  });

  if (anim === "zoom-in") {
    scale = 1 + progress * 0.18;
  } else if (anim === "zoom-out") {
    scale = 1.18 - progress * 0.18;
  } else if (anim === "pan-left") {
    translateX = interpolate(progress, [0, 1], [40, -40]);
    scale = 1.15;
  } else if (anim === "pan-right") {
    translateX = interpolate(progress, [0, 1], [-40, 40]);
    scale = 1.15;
  } else if (anim === "ken-burns" || anim === "ken-burns-slow-zoom") {
    // Cinematic Ken Burns: gentle zoom + diagonal drift
    scale = 1 + progress * 0.22;
    translateX = interpolate(progress, [0, 1], [0, -25]);
    translateY = interpolate(progress, [0, 1], [0, -15]);
  } else if (anim === "parallax") {
    // Subtle parallax — foreground moves faster
    translateY = interpolate(progress, [0, 1], [15, -15]);
    scale = 1.1;
  }
  // "static" or "none" → just display

  return (
    <AbsoluteFill style={{ overflow: "hidden", background: "#0F172A" }}>
      <Img
        src={resolveAsset(src)}
        style={{
          width: "100%",
          height: "100%",
          objectFit: "cover",
          opacity: fadeIn * fadeOut,
          transform: `scale(${scale}) translate(${translateX}px, ${translateY}px)`,
          willChange: "transform, opacity",
        }}
      />
      <Vignette />
    </AbsoluteFill>
  );
};

// ---------------------------------------------------------------------------
// Enhanced Video Scene
// ---------------------------------------------------------------------------

const VideoScene: React.FC<{
  src: string;
  startFrom?: number;
  transitionIn?: string;
  transitionOut?: string;
  transitionDuration?: number;
  sceneDurationSeconds: number;
  backgroundColor?: string;
}> = ({
  src,
  startFrom = 0,
  transitionIn,
  transitionOut,
  transitionDuration,
  sceneDurationSeconds,
  backgroundColor = "#0F172A",
}) => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();
  const durationInFrames = Math.max(1, Math.round(sceneDurationSeconds * fps));

  const hardIn = ["cut", "none"].includes((transitionIn || "").toLowerCase());
  const hardOut = ["cut", "none"].includes((transitionOut || "").toLowerCase());
  const transitionFrames = Math.max(
    1,
    Math.round((transitionDuration ?? 8 / fps) * fps),
  );
  const fadeIn = hardIn
    ? 1
    : interpolate(frame, [0, transitionFrames], [0, 1], {
        extrapolateLeft: "clamp",
        extrapolateRight: "clamp",
      });
  const fadeOutStart = Math.max(0, durationInFrames - transitionFrames);
  const fadeOut = hardOut
    ? 1
    : interpolate(frame, [fadeOutStart, durationInFrames], [1, 0], {
        extrapolateLeft: "clamp",
        extrapolateRight: "clamp",
      });

  return (
    <AbsoluteFill style={{ background: backgroundColor }}>
      <OffthreadVideo
        src={resolveAsset(src)}
        startFrom={Math.round(startFrom * fps)}
        style={{
          width: "100%",
          height: "100%",
          objectFit: "cover",
          opacity: fadeIn * fadeOut,
        }}
        muted
      />
      <Vignette />
    </AbsoluteFill>
  );
};

// ---------------------------------------------------------------------------
// Scene renderer — maps cut type / source to the right component
// ---------------------------------------------------------------------------

// Background image layer — renders an AI-generated/stock image behind data components
const BackgroundImageLayer: React.FC<{
  src: string;
  overlayOpacity?: number;
  children: React.ReactNode;
}> = ({ src, overlayOpacity = 0.55, children }) => {
  const frame = useCurrentFrame();
  const { fps, durationInFrames } = useVideoConfig();

  // Subtle ken-burns on the background
  const progress = interpolate(frame, [0, durationInFrames], [0, 1], {
    extrapolateLeft: "clamp",
    extrapolateRight: "clamp",
  });
  const bgScale = 1 + progress * 0.08;

  return (
    <AbsoluteFill style={{ overflow: "hidden" }}>
      {/* Background image with subtle zoom */}
      <Img
        src={resolveAsset(src)}
        style={{
          width: "100%",
          height: "100%",
          objectFit: "cover",
          transform: `scale(${bgScale})`,
          willChange: "transform",
        }}
      />
      {/* Dark overlay for readability */}
      <AbsoluteFill
        style={{
          background: `rgba(15, 23, 42, ${overlayOpacity})`,
        }}
      />
      {/* Component content on top */}
      {children}
    </AbsoluteFill>
  );
};

// Background video layer — plays a looping video behind component content with dark overlay
const BackgroundVideoLayer: React.FC<{
  src: string;
  startFrom?: number;
  overlayOpacity?: number;
  children: React.ReactNode;
}> = ({ src, startFrom = 0, overlayOpacity = 0.55, children }) => {
  const { fps } = useVideoConfig();

  return (
    <AbsoluteFill style={{ overflow: "hidden" }}>
      {/* Background video */}
      <OffthreadVideo
        src={resolveAsset(src)}
        startFrom={Math.round(startFrom * fps)}
        style={{
          width: "100%",
          height: "100%",
          objectFit: "cover",
        }}
        muted
      />
      {/* Dark overlay for readability */}
      <AbsoluteFill
        style={{
          background: `rgba(15, 23, 42, ${overlayOpacity})`,
        }}
      />
      {/* Component content on top */}
      {children}
    </AbsoluteFill>
  );
};

// The film opens on its first cut, so the opening card has to be visible in
// frame 0: every scene animates its content in from opacity 0 (springs keyed
// to the cut's local frame), which leaves frame 0 a single flat colour — the
// platform poster frame — and fails output_review's dead_air_and_poster gate
// (frame 0 more than 95% uniform). The first cut therefore starts its local
// clock `lead` frames in: its entrance is already settled at frame 0, while
// the cut still starts and ends at its authored times and the transition into
// the next cut is untouched.
//
// `lead` covers the longest entrance in the composer (a comparison card's
// staggered indicator, ~52 frames; a hero title's per-character stagger,
// 1.2 frames a character plus settle).
//
// A first cut that ends well before the film does simply starts its clock
// `lead` frames in, capped so the local clock never reaches the
// composition's final fade-out zone (charts, section titles and media fade
// out in the last ~15 frames, keyed to the composition duration).
//
// A first cut that runs to the end of the film — the single-cut case —
// cannot use that cap: cutFrames ≈ durationInFrames, so the cap leaves a
// lead of 0 and frame 0 is flat again (#91). It gets a real lead instead,
// and its local clock is warped (see the render below): local time runs
// from `lead` at frame 0 to durationInFrames at the cut's end, so the
// entrance is settled in the poster frame, every timed reveal still
// happens in order, and the final fade-out lands in the film's last
// frames rather than `lead` frames early. The lead is capped at half the
// film (and clear of the fade-out zone) so very short films still move.
function openingClock(
  cut: Cut,
  fps: number,
  durationInFrames: number,
  cutFrames: number,
  from: number,
): { lead: number; warpToEnd: boolean } {
  let lead = 60;
  if (cut.type === "hero_title" && cut.text) {
    const chars = cut.text.replace(/\s+/g, " ").trim().length;
    lead = Math.max(lead, Math.ceil(chars * 1.2) + 25);
  }
  const fadeOutMargin = Math.max(15, Math.ceil(fps * 0.5));
  if (from + cutFrames >= durationInFrames - fadeOutMargin) {
    return {
      lead: Math.min(lead, Math.floor(durationInFrames / 2), Math.max(0, durationInFrames - fadeOutMargin - 1)),
      warpToEnd: true,
    };
  }
  return {
    lead: Math.min(lead, Math.max(0, durationInFrames - fadeOutMargin - cutFrames)),
    warpToEnd: false,
  };
}

// sceneBackground is the colour a staged scene paints behind its content:
// transparent over a background image, or where it would match the animated
// backdrop, so the backdrop shows.
function sceneBackground(cut: Cut, theme: ThemeConfig): string {
  const rawBg = (cut.backgroundImage || cut.backgroundVideo) ? "transparent" : (cut.backgroundColor || theme.surfaceColor);
  return (rawBg === theme.backgroundColor || rawBg === "#0F172A" || rawBg === "#0f172a") ? "transparent" : rawBg;
}

const SceneRenderer: React.FC<{ cut: Cut; theme: ThemeConfig; openCard?: boolean }> = ({ cut, theme, openCard }) => {
  // Wrap component with background video or image if specified
  const maybeWrapWithBg = (element: React.ReactElement) => {
    if (cut.backgroundVideo) {
      return (
        <BackgroundVideoLayer
          src={cut.backgroundVideo}
          startFrom={cut.backgroundVideoStart ?? 0}
          overlayOpacity={cut.backgroundOverlay ?? 0.55}
        >
          {element}
        </BackgroundVideoLayer>
      );
    }
    if (cut.backgroundImage) {
      return (
        <BackgroundImageLayer
          src={cut.backgroundImage}
          overlayOpacity={cut.backgroundOverlay ?? 0.55}
        >
          {element}
        </BackgroundImageLayer>
      );
    }
    return element;
  };

  // Resolve the scene element based on cut type, then wrap with backgroundImage if set
  // Use transparent bg so the animated gradient background shows through
  // When no explicit backgroundColor on the cut, inherit from theme.
  // The opening card renders over the animated backdrop instead of a flat
  // field, so frame 0 is a real poster (see openingClock): a flat card
  // background plus small text stays more than 95% uniform.
  const bgColor = openCard ? "transparent" : sceneBackground(cut, theme);
  const textColor = cut.color || theme.textColor;
  const accent = cut.accentColor || theme.accentColor;

  // Explicit component types — use theme-derived defaults for colors
  if (cut.type === "text_card" && cut.text) {
    return maybeWrapWithBg(
      <TextCard text={cut.text} fontSize={cut.fontSize} color={textColor} backgroundColor={bgColor} />
    );
  }
  if (cut.type === "stat_card" && cut.stat) {
    return maybeWrapWithBg(
      <StatCard stat={cut.stat} subtitle={cut.subtitle} accentColor={accent} color={textColor} backgroundColor={bgColor} />
    );
  }
  if (cut.type === "callout" && cut.text) {
    return maybeWrapWithBg(
      <CalloutBox
        text={cut.text} type={cut.callout_type} title={cut.title}
        borderColor={accent} backgroundColor={cut.backgroundColor || theme.surfaceColor}
        textColor={textColor} containerBackgroundColor={bgColor}
      />
    );
  }
  if (cut.type === "comparison" && cut.leftLabel && cut.rightLabel && cut.leftValue && cut.rightValue) {
    return maybeWrapWithBg(
      <ComparisonCard
        leftLabel={cut.leftLabel} rightLabel={cut.rightLabel}
        leftValue={cut.leftValue} rightValue={cut.rightValue}
        title={cut.title} backgroundColor={bgColor} textColor={textColor}
        cardBackgroundColor={cut.cardBackgroundColor || theme.surfaceColor}
      />
    );
  }
  if (cut.type === "hero_title" && cut.text) {
    return maybeWrapWithBg(
      <HeroTitle
        title={cut.text}
        subtitle={cut.heroSubtitle || cut.subtitle}
        accentColor={accent}
        textColor={textColor}
        subtitleColor={theme.mutedTextColor}
        scrimBackground={heroScrim(theme)}
      />
    );
  }
  if (cut.type === "terminal_scene" && cut.steps) {
    return maybeWrapWithBg(
      <TerminalScene
        title={cut.terminalTitle || "Terminal"}
        steps={cut.steps as TerminalStep[]}
        prompt={cut.prompt}
        accentColor={accent}
        backgroundColor={bgColor || theme.backgroundColor}
      />
    );
  }
  if (cut.type === "screenshot_scene" && cut.backgroundImage && cut.screenshotSteps) {
    return (
      <ScreenshotScene
        backgroundImage={cut.backgroundImage}
        backgroundSize={cut.screenshotSize}
        steps={cut.screenshotSteps as ScreenshotStep[]}
        accentColor={accent}
        cursorStartAt={cut.cursorStartAt}
      />
    );
  }

  // --- Chart types — use theme.chartColors as default palette ---
  if (cut.type === "bar_chart" && cut.chartData) {
    return maybeWrapWithBg(
      <BarChart
        data={cut.chartData} title={cut.title} colors={cut.chartColors || theme.chartColors}
        animationStyle={(cut.chartAnimation as any) || "grow-up"}
        showGrid={cut.showGrid} showValues={cut.showValues} backgroundColor={bgColor}
        textColor={textColor}
      />
    );
  }
  if (cut.type === "line_chart" && cut.chartSeries) {
    return maybeWrapWithBg(
      <LineChart
        series={cut.chartSeries} title={cut.title} colors={cut.chartColors || theme.chartColors}
        animationStyle={(cut.chartAnimation as any) || "draw"}
        showGrid={cut.showGrid} showMarkers={cut.showMarkers} showLegend={cut.showLegend}
        xLabel={cut.xLabel} yLabel={cut.yLabel} backgroundColor={bgColor}
        textColor={textColor}
      />
    );
  }
  if (cut.type === "pie_chart" && cut.chartData) {
    return maybeWrapWithBg(
      <PieChart
        data={cut.chartData} title={cut.title} colors={cut.chartColors || theme.chartColors}
        animationStyle={(cut.chartAnimation as any) || "expand"}
        donut={cut.donut} centerLabel={cut.centerLabel} centerValue={cut.centerValue}
        showLegend={cut.showLegend} backgroundColor={bgColor}
        textColor={textColor}
      />
    );
  }
  if (cut.type === "kpi_grid" && cut.chartData) {
    return maybeWrapWithBg(
      <KPIGrid
        metrics={cut.chartData} title={cut.title} columns={cut.columns}
        colors={cut.chartColors || theme.chartColors} animationStyle={(cut.chartAnimation as any) || "count-up"}
        backgroundColor={bgColor}
        textColor={textColor}
      />
    );
  }
  if (cut.type === "progress_bar" && cut.progress !== undefined) {
    return maybeWrapWithBg(
      <AbsoluteFill
        style={{
          background: bgColor || theme.surfaceColor,
          display: "flex", alignItems: "center", justifyContent: "center",
          padding: "80px 120px",
        }}
      >
        {cut.title && (
          <div style={{
            position: "absolute", top: 120, fontSize: 48, fontWeight: 700,
            color: textColor, textAlign: "center", width: "100%",
          }}>
            {cut.title}
          </div>
        )}
        <ProgressBar
          progress={cut.progress} label={cut.progressLabel}
          color={cut.progressColor || accent}
          animationStyle={(cut.progressAnimation as any) || "fill"}
          segments={cut.progressSegments} backgroundColor={cut.backgroundColor || theme.surfaceColor}
        />
      </AbsoluteFill>
    );
  }

  // --- Anime scene (multi-image crossfade + particles) ---
  if (cut.type === "anime_scene" && cut.images && cut.images.length > 0) {
    return (
      <AnimeScene
        images={cut.images}
        animation={(cut.animation as CameraMotion) || "ken-burns"}
        particles={cut.particles}
        particleColor={cut.particleColor}
        particleCount={cut.particleCount}
        particleIntensity={cut.particleIntensity}
        backgroundColor={cut.backgroundColor}
        vignette={cut.vignette ?? true}
        lightingFrom={cut.lightingFrom}
        lightingTo={cut.lightingTo}
        sceneDurationSeconds={cut.out_seconds - cut.in_seconds}
      />
    );
  }

  // --- Full-frame versions of the overlay types ---
  if (cut.type === "section_title" && cut.text) {
    return maybeWrapWithBg(
      <AbsoluteFill style={{ backgroundColor: bgColor }}>
        <SectionTitle
          title={cut.text}
          subtitle={cut.subtitle}
          accentColor={accent}
          textColor={textColor}
          position={(cut.position as any) || "center"}
          scale={2.4}
          shadow={false}
        />
      </AbsoluteFill>,
    );
  }
  if (cut.type === "stat_reveal" && cut.text) {
    return maybeWrapWithBg(
      <AbsoluteFill style={{ backgroundColor: bgColor }}>
        <StatReveal
          stat={cut.text}
          label={cut.subtitle}
          accentColor={accent}
          textColor={textColor}
          position={(cut.position as any) || "center"}
        />
      </AbsoluteFill>,
    );
  }
  if (cut.type === "provider_chip" && cut.providers && cut.providers.length > 0) {
    return maybeWrapWithBg(
      <AbsoluteFill style={{ backgroundColor: bgColor }}>
        <ProviderChip
          providers={cut.providers}
          cycleSeconds={cut.cycleSeconds}
          position={(cut.position as any) || "bottom-right"}
          accentColor={cut.accentColor}
          label={cut.label}
        />
      </AbsoluteFill>,
    );
  }

  // --- Media cuts (image / video) ---
  const animation = cut.animation;
  const kind = cut.type === "image" || cut.type === "video" ? cut.type : cut.media_kind;
  const source = cut.source ?? "";

  if (source && (kind === "video" || (!kind && isVideo(source)))) {
    return maybeWrapWithBg(
      <VideoScene
        src={source}
        startFrom={cut.source_in_seconds ?? 0}
        transitionIn="cut"
        transitionOut="cut"
        transitionDuration={cut.transition_duration}
        sceneDurationSeconds={cut.out_seconds - cut.in_seconds}
        backgroundColor={cut.backgroundColor}
      />,
    );
  }

  if (source) {
    return maybeWrapWithBg(<ImageScene src={source} animation={animation} />);
  }

  // The contract refuses a cut that reaches here; render nothing rather than
  // invent content.
  return null;
};

// ---------------------------------------------------------------------------
// Overlay renderer
// ---------------------------------------------------------------------------

const OverlayRenderer: React.FC<{ overlay: Overlay; theme: ThemeConfig }> = ({
  overlay,
  theme,
}) => {
  if (overlay.type === "section_title") {
    return (
      <SectionTitle
        title={overlay.text ?? ""}
        subtitle={overlay.subtitle}
        accentColor={overlay.accentColor || theme.accentColor}
        textColor={theme.textColor}
        position={(overlay.position as any) || "top-left"}
      />
    );
  }
  if (overlay.type === "stat_reveal") {
    return (
      <StatReveal
        stat={overlay.text ?? ""}
        label={overlay.subtitle}
        accentColor={overlay.accentColor || theme.accentColor}
        textColor={theme.textColor}
        position={(overlay.position as any) || "bottom-right"}
      />
    );
  }
  if (overlay.type === "hero_title") {
    return (
      <HeroTitle
        title={overlay.text ?? ""}
        subtitle={overlay.subtitle}
        accentColor={overlay.accentColor || theme.accentColor}
        textColor={theme.textColor}
        subtitleColor={theme.mutedTextColor}
        scrimBackground={heroScrim(theme)}
      />
    );
  }
  if (overlay.type === "provider_chip" && overlay.providers) {
    return (
      <ProviderChip
        providers={overlay.providers as string[]}
        cycleSeconds={overlay.cycleSeconds}
        position={(overlay.position as any) || "bottom-right"}
        accentColor={overlay.accentColor}
        label={overlay.label}
      />
    );
  }
  return null;
};

// ---------------------------------------------------------------------------
// Main composition
// ---------------------------------------------------------------------------

// Media and screenshot scenes size themselves to the real frame; every other
// scene type is laid out on the fixed-size Stage.
const FULL_FRAME_TYPES = new Set(["screenshot_scene", "anime_scene", "image", "video"]);

// Scene types whose layout reaches the bottom of the canvas: with captions on,
// they are laid out clear of the caption band, over a full-frame wash of their
// own background. Centred cards never reach the band and keep the full canvas.
const BAND_TYPES = new Set(["bar_chart", "line_chart", "pie_chart", "kpi_grid", "progress_bar", "terminal_scene"]);

function isFullFrame(cut: Cut): boolean {
  return !cut.type || FULL_FRAME_TYPES.has(cut.type);
}

export const Explainer: React.FC<ExplainerProps> = (props) => {
  const { cuts, overlays, captions, audio, cues, pace } = props;
  const { fps, durationInFrames, width, height } = useVideoConfig();
  const frame = useCurrentFrame();
  const portrait = height > width;

  const theme = resolveTheme(props as Record<string, unknown>);

  // Captions get a band of their own: staged scenes are laid out beside it,
  // so a chart's axis or a card's last line never sits under a caption.
  const captionsOn = Boolean(captions && captions.words.length > 0);
  const captionPosition = captions?.position ?? "bottom";
  const captionSize = captions?.fontSize ?? Math.round(Math.min(width, height) * (portrait ? 0.06 : 0.039));
  // The band is measured from the frame edge the captions anchor to: for a
  // bottom caption that is the gap below the safe-area line plus the pill,
  // so staged scenes stay clear of both the captions and the overlay band
  // under them; for a top caption it is the old edge-anchored band.
  const captionSafeBottom =
    captions?.safeAreaBottom ?? (portrait ? CAPTION_SAFE_BOTTOM : 1 - CAPTION_EDGE);
  const captionBand = captionsOn && captionPosition !== "center"
    ? Math.round(height * (captionPosition === "bottom" ? 1 - captionSafeBottom : CAPTION_EDGE) + captionSize * 1.4 + 28 + height * 0.02)
    : 0;
  const reserveTop = captionPosition === "top" ? captionBand : 0;
  const reserveBottom = captionPosition === "bottom" ? captionBand : 0;

  return (
    <AbsoluteFill style={{ background: theme.backgroundColor, fontFamily: theme.bodyFont }}>
      {/* Layer 0: Animated gradient background — driven by theme */}
      <AnimatedBackground theme={theme} />

      {/* Layer 1: Visual scenes, each animating in over the one before it */}
      {cuts.map((cut, i) => {
        // A cut naming a cue renders at the cue's times, scaled by pace;
        // without a cue (or with a missing one) the authored times stand.
        const from = Math.round(resolveCue(cues, cut.cue, cut.in_seconds, pace ?? 1) * fps);
        const end = Math.round(resolveCueEnd(cues, cut.cue, cut.out_seconds, pace ?? 1) * fps);
        const prev = i > 0 ? cuts[i - 1] : undefined;
        const enterKind = prev?.transition;
        const enterFrames =
          enterKind && enterKind !== "cut"
            ? Math.max(1, Math.round((prev?.transition_duration ?? theme.transitionDuration) * fps))
            : 0;
        const linger =
          cut.transition && cut.transition !== "cut" && i < cuts.length - 1
            ? Math.max(1, Math.round((cut.transition_duration ?? theme.transitionDuration) * fps))
            : 0;
        // The first cut opens the film: its entrance is already settled at
        // frame 0 (see openingClock) and it renders over the animated
        // backdrop instead of a flat card field, so the poster frame carries
        // the opening card. Later cuts are untouched.
        const isFirst = i === 0;
        const seqFrames = Math.max(1, end - from + linger);
        const opening = isFirst
          ? openingClock(cut, fps, durationInFrames, seqFrames, from)
          : { lead: 0, warpToEnd: false };
        const lead = opening.lead;
        // Warped local clock for a first cut that runs to the end (#91):
        // `lead` at the cut's first frame, durationInFrames at its end, so
        // the scene clock stays out of the final fade-out zone until the
        // film's own last frames. Freeze pins the children's frame to it.
        const warpedLocal = Math.min(
          durationInFrames,
          Math.max(lead, lead + ((frame - from) * (durationInFrames - lead)) / seqFrames),
        );
        const scene = <SceneRenderer cut={cut} theme={theme} openCard={isFirst} />;
        const content = isFullFrame(cut) ? (
          scene
        ) : BAND_TYPES.has(cut.type ?? "") && captionBand > 0 ? (
          <>
            <AbsoluteFill style={{ backgroundColor: isFirst ? "transparent" : sceneBackground(cut, theme) }} />
            <Stage reserveTop={reserveTop} reserveBottom={reserveBottom}>{scene}</Stage>
          </>
        ) : (
          <Stage>{scene}</Stage>
        );

        return (
          <Sequence key={cut.id} from={from} durationInFrames={seqFrames}>
            <TransitionFrame kind={enterKind} frames={enterFrames}>
              {lead > 0 && opening.warpToEnd ? (
                <Freeze frame={warpedLocal}>{content}</Freeze>
              ) : lead > 0 ? (
                <Sequence from={-lead} durationInFrames={seqFrames + lead}>
                  {content}
                </Sequence>
              ) : (
                content
              )}
            </TransitionFrame>
          </Sequence>
        );
      })}

      {/* Layer 2: Overlays (section titles, stat reveals, hero titles, provider chips) */}
      {overlays?.map((overlay, i) => {
        const from = Math.round(overlay.in_seconds * fps);
        const duration = Math.max(1, Math.round((overlay.out_seconds - overlay.in_seconds) * fps));

        return (
          <Sequence key={`overlay-${i}`} from={from} durationInFrames={duration}>
            <Stage>
              <OverlayRenderer overlay={overlay} theme={theme} />
            </Stage>
          </Sequence>
        );
      })}

      {/* Layer 3: Captions (word-by-word highlight) */}
      {captions && captions.words.length > 0 && (
        <CaptionOverlay
          words={captions.words}
          wordsPerPage={captions.wordsPerPage ?? (portrait ? 4 : 6)}
          fontSize={captionSize}
          color={theme.textColor}
          highlightColor={captions.highlightColor ?? theme.captionHighlightColor}
          backgroundColor={theme.captionBackgroundColor}
          fontFamily={theme.bodyFont}
          position={captionPosition}
          safeAreaBottom={captions.safeAreaBottom}
        />
      )}

      {/* Layer 4: Audio — narration */}
      {audio?.narration?.src && (
        <Audio src={resolveAsset(audio.narration.src)} volume={audio.narration.volume ?? 1} />
      )}

      {/* Layer 4: Audio — music with offset, fades, loop, and ducking under the narration */}
      {audio?.music?.src && (
        <Audio
          src={resolveAsset(audio.music.src)}
          startFrom={Math.round((audio.music.offsetSeconds ?? 0) * fps)}
          loop={audio.music.loop ?? false}
          loopVolumeCurveBehavior="extend"
          volume={(f) => {
            const music = audio.music!;
            const baseVol = music.volume ?? 0.1;
            const fadeInDur = (music.fadeInSeconds ?? 2) * fps;
            const fadeOutDur = (music.fadeOutSeconds ?? 3) * fps;
            const fadeIn = fadeInDur > 0
              ? interpolate(f, [0, fadeInDur], [0, baseVol], { extrapolateLeft: "clamp", extrapolateRight: "clamp" })
              : baseVol;
            const fadeOut = fadeOutDur > 0
              ? interpolate(f, [durationInFrames - fadeOutDur, durationInFrames], [baseVol, 0], {
                  extrapolateLeft: "clamp",
                  extrapolateRight: "clamp",
                })
              : baseVol;
            return Math.min(fadeIn, fadeOut) * duckMultiplier(f / fps, music.duck);
          }}
        />
      )}

      {/* Layer 4: Audio — sound-effect cues */}
      {audio?.sfx?.map((cue, i) => (
        <Sequence key={`sfx-${i}`} from={Math.round(cue.atSeconds * fps)}>
          <Audio src={resolveAsset(cue.src)} volume={cue.volume ?? 1} />
        </Sequence>
      ))}
    </AbsoluteFill>
  );
};
