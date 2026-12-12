package toolbox

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

type wordTimestamp struct {
	Word    string  `json:"word"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	StartMS int     `json:"startMs,omitempty"`
	EndMS   int     `json:"endMs,omitempty"`
}

type transcriptSegment struct {
	Text  string          `json:"text,omitempty"`
	Start float64         `json:"start"`
	End   float64         `json:"end"`
	Words []wordTimestamp `json:"words,omitempty"`
}

type subtitleGenRequest struct {
	Segments        []transcriptSegment `json:"segments"`
	TimingPath      string              `json:"timing_path,omitempty"`
	Layout          string              `json:"layout,omitempty"`
	Format          string              `json:"format,omitempty"`
	OutputPath      string              `json:"output_path,omitempty"`
	MaxCharsPerLine int                 `json:"max_chars_per_line,omitempty"`
	MaxWordsPerCue  int                 `json:"max_words_per_cue,omitempty"`
	HighlightStyle  string              `json:"highlight_style,omitempty"`
	Corrections     map[string]string   `json:"corrections,omitempty"`
	// Beats pins visual beats to narration words: each beat's id (usually a
	// scene_plan scene id) and the anchor word whose timing it takes.
	// When beats are given, subtitle_gen also writes cues.json.
	Beats          []cueBeat `json:"beats,omitempty"`
	CuesPath       string    `json:"cues_path,omitempty"`
	TimeoutSeconds int       `json:"timeout_seconds,omitempty"`
}

type captionBurnRequest struct {
	InputPath    string              `json:"input_path"`
	OutputPath   string              `json:"output_path"`
	Segments     []transcriptSegment `json:"segments,omitempty"`
	TimingPath   string              `json:"timing_path,omitempty"`
	SRTPath      string              `json:"srt_path,omitempty"`
	WordsPerPage int                 `json:"words_per_page,omitempty"`
	// FontSize is the rendered font size in pixels at the input video's
	// height (the ASS em size, so glyph ink is somewhat smaller). Zero
	// defaults to about 4% of the frame height.
	FontSize int `json:"font_size,omitempty"`
	// Position is bottom (default), top, or center, matching the
	// composition captions API.
	Position string `json:"position,omitempty"`
	// MarginBottom / MarginTop are pixel distances from the frame edge
	// for bottom / top captions. Nil uses the safe-area default.
	MarginBottom *int `json:"margin_bottom,omitempty"`
	MarginTop    *int `json:"margin_top,omitempty"`
	// SafeAreaBottom is the lowest edge a bottom caption may reach, as a
	// share of frame height, matching the composition captions API
	// (default 0.75 on vertical frames, 0.95 on landscape). MarginBottom
	// takes precedence when both are given.
	SafeAreaBottom float64 `json:"safe_area_bottom,omitempty"`
	// MaxWidth caps the caption line width: a value in (0,1] is a share
	// of frame width, a value above 1 is pixels. Zero defaults to 90%
	// of the width (72% on vertical frames, keeping the right edge
	// inside the platform safe zone).
	MaxWidth float64 `json:"max_width,omitempty"`
	// FontFile is a .ttf/.otf/.ttc face for the captions; its family
	// name is read from the file and handed to libass via fontsdir.
	// Empty falls back to a system sans (Segoe UI where present).
	FontFile       string            `json:"font_file,omitempty"`
	HighlightColor string            `json:"highlight_color,omitempty"`
	Corrections    map[string]string `json:"corrections,omitempty"`
	Overlays       []any             `json:"overlays,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

type cue struct {
	Index int             `json:"index"`
	Start float64         `json:"start"`
	End   float64         `json:"end"`
	Text  string          `json:"text"`
	Words []wordTimestamp `json:"words,omitempty"`
}

func doSubtitleGen(op string, data []byte) (any, []string, error) {
	return doSubtitleGenContext(context.Background(), op, data)
}

func doSubtitleGenContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r subtitleGenRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if len(r.Segments) == 0 && strings.TrimSpace(r.TimingPath) != "" {
		segments, err := timingSegments(r.TimingPath)
		if err != nil {
			return nil, nil, err
		}
		r.Segments = segments
	}
	if len(r.Segments) == 0 {
		return nil, nil, failure("invalid_request", "segments, or a narration timing record (timing_path), is required", nil)
	}
	fmtType := strings.ToLower(r.Format)
	if fmtType == "" {
		fmtType = "srt"
	}
	if fmtType != "srt" && fmtType != "vtt" && fmtType != "json" {
		return nil, nil, failure("invalid_request", "format must be srt, vtt, or json", nil)
	}
	maxWords := r.MaxWordsPerCue
	if maxWords <= 0 {
		maxWords = 8
		switch strings.ToLower(r.Layout) {
		case "vertical":
			maxWords = 4
		case "", "horizontal":
		default:
			return nil, nil, failure("invalid_request", "layout must be horizontal or vertical", nil)
		}
	}
	maxChars := r.MaxCharsPerLine
	if maxChars <= 0 {
		maxChars = 42
	}
	highlight := r.HighlightStyle
	if highlight == "" {
		highlight = "none"
	}

	if op == "estimate" {
		steps := []string{"parse_segments", "format_cues", "write_subtitles"}
		if len(r.Beats) > 0 {
			steps = append(steps, "write_cues")
		}
		return estimateResult(steps), nil, nil
	}

	segments := applyWordCorrections(r.Segments, r.Corrections)
	cues := buildSubtitleCues(segments, maxWords, maxChars)

	// Beats pin visual beats to the narration's words; the cues file is the
	// contract the composers resolve cuts against.
	var audioCues []audioCue
	if len(r.Beats) > 0 {
		var err error
		audioCues, err = buildAudioCues(segments, r.Beats)
		if err != nil {
			return nil, nil, err
		}
	}

	var content string
	ext := "." + fmtType
	switch fmtType {
	case "srt":
		content = renderSRT(cues, highlight)
	case "vtt":
		content = renderVTT(cues, highlight)
	case "json":
		b, _ := json.MarshalIndent(map[string]any{"cues": cues, "highlight_style": highlight}, "", "  ")
		content = string(b)
		ext = ".caption.json"
	}

	outPath := r.OutputPath
	if outPath == "" {
		outPath = defaultOutput(ctx, "subtitles"+ext)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return nil, nil, failure("command_failed", "unable to create output directory", nil)
	}
	if err := os.WriteFile(outPath, []byte(content), 0644); err != nil {
		return nil, nil, failure("command_failed", "unable to write subtitle file", nil)
	}

	result := map[string]any{
		"format":    fmtType,
		"cue_count": len(cues),
		"output":    outPath,
	}
	if len(r.Beats) > 0 {
		cuesPath := r.CuesPath
		if cuesPath == "" {
			cuesPath = filepath.Join(filepath.Dir(outPath), "cues.json")
		}
		if err := os.MkdirAll(filepath.Dir(cuesPath), 0755); err != nil {
			return nil, nil, failure("command_failed", "unable to create cues output directory", nil)
		}
		if err := writeCuesFile(cuesPath, audioCues); err != nil {
			return nil, nil, failure("command_failed", "unable to write cues file", nil)
		}
		result["cues_output"] = cuesPath
		result["audio_cue_count"] = len(audioCues)
	}
	return result, nil, nil
}

func doFFmpegCaptionBurn(op string, data []byte) (any, []string, error) {
	return doFFmpegCaptionBurnContext(context.Background(), op, data)
}

func doFFmpegCaptionBurnContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r captionBurnRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if len(r.Segments) == 0 && r.SRTPath == "" && strings.TrimSpace(r.TimingPath) != "" {
		segments, err := timingSegments(r.TimingPath)
		if err != nil {
			return nil, nil, err
		}
		r.Segments = segments
	}
	if err := inputPath(r.InputPath); err != nil {
		return nil, nil, err
	}
	if r.OutputPath == "" {
		r.OutputPath = defaultOutput(ctx, "captioned_output.mp4")
	}
	if err := outputPath(r.OutputPath, true, false); err != nil {
		return nil, nil, err
	}
	tmo, err := positiveTimeout(r.TimeoutSeconds, 300)
	if err != nil {
		return nil, nil, err
	}
	if err := validateCaptionBurnRequest(r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.FontFile) != "" {
		if err := inputPath(r.FontFile); err != nil {
			return nil, nil, err
		}
	}

	if op == "estimate" {
		return estimateResult([]string{"probe_input", "prepare_captions", "render_captions"}), nil, nil
	}

	words := []wordTimestamp{}
	if len(r.Segments) > 0 {
		segs := applyWordCorrections(r.Segments, r.Corrections)
		for _, s := range segs {
			if len(s.Words) > 0 {
				words = append(words, s.Words...)
			} else if s.Text != "" {
				wParts := strings.Fields(s.Text)
				dur := s.End - s.Start
				perWord := dur / float64(len(wParts))
				for i, wp := range wParts {
					words = append(words, wordTimestamp{
						Word:  wp,
						Start: s.Start + float64(i)*perWord,
						End:   s.Start + float64(i+1)*perWord,
					})
				}
			}
		}
	} else if r.SRTPath != "" {
		// Read from SRT
		srtData, srtErr := os.ReadFile(r.SRTPath)
		if srtErr != nil {
			return nil, nil, failure("input_not_found", "unable to read srt file", nil)
		}
		words = parseSRTWords(string(srtData))
	} else {
		return nil, nil, failure("invalid_request", "either segments or srt_path is required", nil)
	}

	if len(words) == 0 {
		return nil, nil, failure("invalid_request", "no caption words found in segments or srt_path", nil)
	}

	// The style is resolved against the input's real size. Burning via a
	// generated ASS script whose PlayRes is the frame size is what makes
	// font_size mean pixels at the output height: an SRT handed to
	// libass carries a small default script resolution, so FontSize and
	// MarginV were scaled up by roughly 1.8x at 720p and captions landed
	// near the middle of the frame (issue #98).
	width, height, err := probeVideoSize(ctx, r.InputPath, tmo)
	if err != nil {
		return nil, nil, err
	}
	style, err := resolveCaptionStyle(r, width, height)
	if err != nil {
		return nil, nil, err
	}
	fontsDir := ""
	if strings.TrimSpace(r.FontFile) != "" {
		family, err := fontFamilyName(r.FontFile)
		if err != nil {
			return nil, nil, err
		}
		style.FontName = family
		fontsDir = filepath.Dir(r.FontFile)
	}

	// Group into pages
	pageSize := r.WordsPerPage
	if pageSize <= 0 {
		pageSize = 4
	}
	pages := []captionPage{}
	for i := 0; i < len(words); i += pageSize {
		endIdx := i + pageSize
		if endIdx > len(words) {
			endIdx = len(words)
		}
		page := words[i:endIdx]
		txtParts := []string{}
		for _, w := range page {
			txtParts = append(txtParts, w.Word)
		}
		pages = append(pages, captionPage{
			Start: page[0].Start,
			End:   page[len(page)-1].End,
			Text:  strings.Join(txtParts, " "),
		})
	}
	tmpASS := filepath.Join(filepath.Dir(r.OutputPath), fmt.Sprintf(".captions_%d.ass", time.Now().UnixNano()))
	if err := os.WriteFile(tmpASS, []byte(renderCaptionASS(pages, style, width, height)), 0644); err != nil {
		return nil, nil, failure("command_failed", "unable to write temporary caption ass", nil)
	}
	defer os.Remove(tmpASS)

	vf := fmt.Sprintf("subtitles='%s'", escapeFilterPath(tmpASS))
	if fontsDir != "" {
		vf += fmt.Sprintf(":fontsdir='%s'", escapeFilterPath(fontsDir))
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", r.InputPath, "-vf", vf, "-c:v", "libx264", "-preset", "fast", "-crf", "18", "-pix_fmt", "yuv420p", "-c:a", "copy", r.OutputPath}
	if _, err := runCommandDirContext(ctx, tmo, "", "ffmpeg", args...); err != nil {
		return nil, nil, err
	}

	return map[string]any{
		"method": "ffmpeg",
		"output": r.OutputPath,
		// Captions are pages of up to words_per_page words; both counts are
		// reported because they answer different questions.
		"caption_count": len(pages),
		"word_count":    len(words),
		"font_size":     style.FontSize,
		"position":      style.Position,
		"width":         width,
		"height":        height,
	}, nil, nil
}

type captionPage struct {
	Start float64
	End   float64
	Text  string
}

// captionStyle is the resolved ASS style, all sizes in output pixels.
type captionStyle struct {
	Position   string
	Alignment  int // ASS numpad alignment: 2 bottom, 8 top, 5 center
	FontName   string
	FontSize   int
	MarginV    int
	MarginLR   int
	Outline    int
	Shadow     int
	MaxWidthPx int
}

func validateCaptionBurnRequest(r captionBurnRequest) error {
	switch strings.ToLower(strings.TrimSpace(r.Position)) {
	case "", "bottom", "top", "center":
	default:
		return failure("invalid_request", "position must be bottom, top, or center", nil)
	}
	if r.FontSize < 0 || (r.FontSize > 0 && r.FontSize < 8) {
		return failure("invalid_request", "font_size must be at least 8 pixels at the output height", nil)
	}
	if r.MarginBottom != nil && *r.MarginBottom < 0 {
		return failure("invalid_request", "margin_bottom must not be negative", nil)
	}
	if r.MarginTop != nil && *r.MarginTop < 0 {
		return failure("invalid_request", "margin_top must not be negative", nil)
	}
	if r.SafeAreaBottom < 0 || r.SafeAreaBottom > 1 {
		return failure("invalid_request", "safe_area_bottom must be a share of frame height between 0 and 1", nil)
	}
	if r.MaxWidth < 0 {
		return failure("invalid_request", "max_width must be positive (a share of frame width up to 1, or pixels above 1)", nil)
	}
	return nil
}

func resolveCaptionStyle(r captionBurnRequest, width, height int) (captionStyle, error) {
	if width <= 0 || height <= 0 {
		return captionStyle{}, failure("input_probe_failed", "input video size is unknown", nil)
	}
	if err := validateCaptionBurnRequest(r); err != nil {
		return captionStyle{}, err
	}
	position := strings.ToLower(strings.TrimSpace(r.Position))
	if position == "" {
		position = "bottom"
	}
	fontSize := r.FontSize
	if fontSize <= 0 {
		fontSize = int(math.Round(0.04 * float64(height)))
		if fontSize < 12 {
			fontSize = 12
		}
	}
	if fontSize > height/2 {
		return captionStyle{}, failure("invalid_request", "font_size must not exceed half the frame height", nil)
	}

	vertical := height > width
	marginBottom := int(math.Round(0.05 * float64(height)))
	if vertical {
		// Lowest edge at 0.75h, clear of the social overlay band, as in
		// the composition captions API.
		marginBottom = int(math.Round(0.25 * float64(height)))
	}
	if r.SafeAreaBottom > 0 {
		marginBottom = int(math.Round((1 - r.SafeAreaBottom) * float64(height)))
	}
	if r.MarginBottom != nil {
		marginBottom = *r.MarginBottom
	}
	marginTop := int(math.Round(0.05 * float64(height)))
	if r.MarginTop != nil {
		marginTop = *r.MarginTop
	}
	if marginBottom > height/2 || marginTop > height/2 {
		return captionStyle{}, failure("invalid_request", "caption margins must not exceed half the frame height", nil)
	}

	maxWidthPx := int(math.Round(0.9 * float64(width)))
	if vertical {
		maxWidthPx = int(math.Round(0.72 * float64(width)))
	}
	switch {
	case r.MaxWidth > 1:
		maxWidthPx = int(math.Round(r.MaxWidth))
	case r.MaxWidth > 0:
		maxWidthPx = int(math.Round(r.MaxWidth * float64(width)))
	}
	if maxWidthPx > width {
		return captionStyle{}, failure("invalid_request", "max_width must not exceed the frame width", nil)
	}
	if maxWidthPx < 4*fontSize {
		return captionStyle{}, failure("invalid_request", "max_width is too narrow for font_size", nil)
	}

	style := captionStyle{
		Position:   position,
		FontName:   "Segoe UI",
		FontSize:   fontSize,
		MarginLR:   (width - maxWidthPx) / 2,
		Outline:    max(1, int(math.Round(0.075*float64(fontSize)))),
		Shadow:     max(1, int(math.Round(0.05*float64(fontSize)))),
		MaxWidthPx: maxWidthPx,
	}
	switch position {
	case "top":
		style.Alignment = 8
		style.MarginV = marginTop
	case "center":
		style.Alignment = 5
		style.MarginV = 0
	default:
		style.Alignment = 2
		style.MarginV = marginBottom
	}
	return style, nil
}

func probeVideoSize(ctx context.Context, path string, timeout time.Duration) (int, int, error) {
	out, _, err := runCommandDirOutput(ctx, timeout, "", "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_streams", "-of", "json", path)
	if err != nil {
		return 0, 0, err
	}
	var raw ffprobe
	if err := json.Unmarshal(out, &raw); err != nil || len(raw.Streams) == 0 {
		return 0, 0, failure("invalid_request", "input has no video stream to burn captions into", nil)
	}
	stream := raw.Streams[0]
	width, height := stream.Width, stream.Height
	rotation := int(parseFloat(stream.Tags["rotate"]))
	for _, sd := range stream.SideData {
		if sd.Rotation != 0 {
			rotation = sd.Rotation
		}
	}
	if rotation == 90 || rotation == 270 || rotation == -90 || rotation == -270 {
		width, height = height, width
	}
	if width <= 0 || height <= 0 {
		return 0, 0, failure("input_probe_failed", "input video size is unknown", nil)
	}
	return width, height, nil
}

func renderCaptionASS(pages []captionPage, style captionStyle, width, height int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Script Info]\nScriptType: v4.00+\nPlayResX: %d\nPlayResY: %d\nWrapStyle: 0\nScaledBorderAndShadow: yes\n\n", width, height)
	b.WriteString("[V4+ Styles]\n")
	b.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	fontName := style.FontName
	if fontName == "" {
		fontName = "Segoe UI"
	}
	fmt.Fprintf(&b, "Style: Default,%s,%d,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,-1,0,0,0,100,100,0,0,1,%d,%d,%d,%d,%d,%d,1\n\n",
		fontName, style.FontSize, style.Outline, style.Shadow, style.Alignment, style.MarginLR, style.MarginLR, style.MarginV)
	b.WriteString("[Events]\n")
	b.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	for _, page := range pages {
		fmt.Fprintf(&b, "Dialogue: 0,%s,%s,Default,,0,0,0,,%s\n",
			formatASSTime(page.Start), formatASSTime(page.End), escapeASSText(page.Text))
	}
	return b.String()
}

func escapeASSText(text string) string {
	text = strings.ReplaceAll(text, `\`, `\\`)
	text = strings.ReplaceAll(text, "{", `\{`)
	text = strings.ReplaceAll(text, "}", `\}`)
	text = strings.ReplaceAll(text, "\r\n", `\N`)
	text = strings.ReplaceAll(text, "\n", `\N`)
	return text
}

func formatASSTime(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	totalCS := int(seconds*100 + 0.5)
	h := totalCS / 360000
	m := (totalCS % 360000) / 6000
	s := (totalCS % 6000) / 100
	cs := totalCS % 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}

func escapeFilterPath(path string) string {
	escaped := strings.ReplaceAll(filepath.ToSlash(path), ":", `\:`)
	return strings.ReplaceAll(escaped, "'", `\'`)
}

// fontFamilyName reads the family name (name ID 16, else 1) from a
// TrueType/OpenType font file, so libass can be told which face in
// fontsdir to use. A .ttc collection yields its first face.
func fontFamilyName(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", failure("input_not_found", "unable to read font_file", nil)
	}
	bad := failure("invalid_request", "font_file is not a TrueType/OpenType font with a family name", nil)
	if len(data) < 12 {
		return "", bad
	}
	base := 0
	if string(data[:4]) == "ttcf" {
		if len(data) < 16 {
			return "", bad
		}
		base = int(binary.BigEndian.Uint32(data[12:16]))
	}
	if base+12 > len(data) {
		return "", bad
	}
	numTables := int(binary.BigEndian.Uint16(data[base+4 : base+6]))
	nameOffset, nameLength := 0, 0
	for i := 0; i < numTables; i++ {
		rec := base + 12 + i*16
		if rec+16 > len(data) {
			return "", bad
		}
		if string(data[rec:rec+4]) == "name" {
			nameOffset = int(binary.BigEndian.Uint32(data[rec+8 : rec+12]))
			nameLength = int(binary.BigEndian.Uint32(data[rec+12 : rec+16]))
		}
	}
	if nameOffset == 0 || nameOffset+6 > len(data) || nameOffset+nameLength > len(data) {
		return "", bad
	}
	table := data[nameOffset : nameOffset+nameLength]
	count := int(binary.BigEndian.Uint16(table[2:4]))
	storage := int(binary.BigEndian.Uint16(table[4:6]))
	// Prefer typographic family (16) over legacy family (1), and a
	// Windows/Unicode record over a Macintosh one.
	best, bestScore := "", -1
	for i := 0; i < count; i++ {
		rec := 6 + i*12
		if rec+12 > len(table) {
			break
		}
		platform := binary.BigEndian.Uint16(table[rec : rec+2])
		encoding := binary.BigEndian.Uint16(table[rec+2 : rec+4])
		language := binary.BigEndian.Uint16(table[rec+4 : rec+6])
		nameID := binary.BigEndian.Uint16(table[rec+6 : rec+8])
		length := int(binary.BigEndian.Uint16(table[rec+8 : rec+10]))
		offset := storage + int(binary.BigEndian.Uint16(table[rec+10:rec+12]))
		if (nameID != 16 && nameID != 1) || offset+length > len(table) || length == 0 {
			continue
		}
		raw := table[offset : offset+length]
		var name string
		score := 0
		switch {
		case platform == 3 && (encoding == 1 || encoding == 10), platform == 0:
			units := make([]uint16, len(raw)/2)
			for j := range units {
				units[j] = binary.BigEndian.Uint16(raw[j*2 : j*2+2])
			}
			name = string(utf16.Decode(units))
			score = 2
			if language == 0x409 {
				score = 3
			}
		case platform == 1 && encoding == 0:
			name = string(raw)
			score = 1
		default:
			continue
		}
		if nameID == 16 {
			score += 4
		}
		name = strings.TrimSpace(strings.ReplaceAll(name, ",", " "))
		if name != "" && score > bestScore {
			best, bestScore = name, score
		}
	}
	if best == "" {
		return "", bad
	}
	return best, nil
}

func applyWordCorrections(segments []transcriptSegment, corrections map[string]string) []transcriptSegment {
	if len(corrections) == 0 {
		return segments
	}
	corrLower := map[string]string{}
	for k, v := range corrections {
		corrLower[strings.ToLower(k)] = v
	}
	res := make([]transcriptSegment, len(segments))
	for i, s := range segments {
		sCopy := s
		if len(s.Words) > 0 {
			wList := make([]wordTimestamp, len(s.Words))
			for j, w := range s.Words {
				wCopy := w
				clean := strings.TrimRight(strings.ToLower(w.Word), ".,!?;:'\"")
				if rep, ok := corrLower[clean]; ok {
					trailing := w.Word[len(clean):]
					wCopy.Word = rep + trailing
				}
				wList[j] = wCopy
			}
			sCopy.Words = wList
			parts := []string{}
			for _, w := range wList {
				parts = append(parts, w.Word)
			}
			sCopy.Text = strings.Join(parts, " ")
		}
		res[i] = sCopy
	}
	return res
}

func buildSubtitleCues(segments []transcriptSegment, maxWords, maxChars int) []cue {
	allWords := []wordTimestamp{}
	for _, s := range segments {
		if len(s.Words) > 0 {
			allWords = append(allWords, s.Words...)
		} else if s.Text != "" {
			parts := strings.Fields(s.Text)
			dur := s.End - s.Start
			perWord := dur / float64(len(parts))
			for i, p := range parts {
				allWords = append(allWords, wordTimestamp{
					Word:  p,
					Start: s.Start + float64(i)*perWord,
					End:   s.Start + float64(i+1)*perWord,
				})
			}
		}
	}
	if len(allWords) == 0 {
		return nil
	}

	cues := []cue{}
	buf := []wordTimestamp{}
	bufText := ""

	for _, w := range allWords {
		wordText := strings.TrimSpace(w.Word)
		candidate := wordText
		if bufText != "" {
			candidate = bufText + " " + wordText
		}
		if len(buf) > 0 && (len(buf) >= maxWords || len(candidate) > maxChars) {
			cues = append(cues, cue{
				Index: len(cues) + 1,
				Start: buf[0].Start,
				End:   buf[len(buf)-1].End,
				Text:  bufText,
				Words: buf,
			})
			buf = []wordTimestamp{}
			bufText = ""
		}
		buf = append(buf, w)
		if bufText == "" {
			bufText = wordText
		} else {
			bufText = bufText + " " + wordText
		}
	}
	if len(buf) > 0 {
		cues = append(cues, cue{
			Index: len(cues) + 1,
			Start: buf[0].Start,
			End:   buf[len(buf)-1].End,
			Text:  bufText,
			Words: buf,
		})
	}
	return cues
}

func formatSRTTime(seconds float64) string {
	totalMS := int(seconds*1000.0 + 0.5)
	if totalMS < 0 {
		totalMS = 0
	}
	h := totalMS / 3600000
	m := (totalMS % 3600000) / 60000
	s := (totalMS % 60000) / 1000
	ms := totalMS % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, ms)
}

func formatVTTTime(seconds float64) string {
	totalMS := int(seconds*1000.0 + 0.5)
	if totalMS < 0 {
		totalMS = 0
	}
	h := totalMS / 3600000
	m := (totalMS % 3600000) / 60000
	s := (totalMS % 60000) / 1000
	ms := totalMS % 1000
	return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, s, ms)
}

func renderSRT(cues []cue, highlightStyle string) string {
	lines := []string{}
	if highlightStyle == "word_by_word" {
		idx := 1
		for _, c := range cues {
			for _, w := range c.Words {
				lines = append(lines, strconv.Itoa(idx))
				lines = append(lines, fmt.Sprintf("%s --> %s", formatSRTTime(w.Start), formatSRTTime(w.End)))
				lines = append(lines, w.Word)
				lines = append(lines, "")
				idx++
			}
		}
	} else if highlightStyle == "karaoke" {
		for _, c := range cues {
			if len(c.Words) == 0 {
				lines = append(lines, strconv.Itoa(c.Index))
				lines = append(lines, fmt.Sprintf("%s --> %s", formatSRTTime(c.Start), formatSRTTime(c.End)))
				lines = append(lines, c.Text)
				lines = append(lines, "")
				continue
			}
			for wi, w := range c.Words {
				lines = append(lines, strconv.Itoa(c.Index*100+wi))
				lines = append(lines, fmt.Sprintf("%s --> %s", formatSRTTime(w.Start), formatSRTTime(w.End)))
				parts := []string{}
				for wj, wOther := range c.Words {
					if wj == wi {
						parts = append(parts, "<b>"+wOther.Word+"</b>")
					} else {
						parts = append(parts, wOther.Word)
					}
				}
				lines = append(lines, strings.Join(parts, " "))
				lines = append(lines, "")
			}
		}
	} else {
		for _, c := range cues {
			lines = append(lines, strconv.Itoa(c.Index))
			lines = append(lines, fmt.Sprintf("%s --> %s", formatSRTTime(c.Start), formatSRTTime(c.End)))
			lines = append(lines, c.Text)
			lines = append(lines, "")
		}
	}
	return strings.Join(lines, "\n")
}

func renderVTT(cues []cue, highlightStyle string) string {
	lines := []string{"WEBVTT", ""}
	for _, c := range cues {
		lines = append(lines, fmt.Sprintf("%s --> %s", formatVTTTime(c.Start), formatVTTTime(c.End)))
		lines = append(lines, c.Text)
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func parseSRTWords(content string) []wordTimestamp {
	words := []wordTimestamp{}
	blocks := strings.Split(strings.TrimSpace(content), "\n\n")
	for _, b := range blocks {
		lines := strings.Split(strings.TrimSpace(b), "\n")
		if len(lines) < 3 {
			continue
		}
		timeLine := lines[1]
		parts := strings.Split(timeLine, "-->")
		if len(parts) != 2 {
			continue
		}
		startS := parseSRTTimestamp(strings.TrimSpace(parts[0]))
		endS := parseSRTTimestamp(strings.TrimSpace(parts[1]))
		txt := strings.Join(lines[2:], " ")
		wList := strings.Fields(txt)
		if len(wList) > 0 {
			dur := endS - startS
			perWord := dur / float64(len(wList))
			for i, w := range wList {
				words = append(words, wordTimestamp{
					Word:  w,
					Start: startS + float64(i)*perWord,
					End:   startS + float64(i+1)*perWord,
				})
			}
		}
	}
	return words
}

func parseSRTTimestamp(s string) float64 {
	// 00:00:00,000
	s = strings.ReplaceAll(s, ",", ".")
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0
	}
	h := parseFloat(parts[0])
	m := parseFloat(parts[1])
	sec := parseFloat(parts[2])
	return h*3600 + m*60 + sec
}
