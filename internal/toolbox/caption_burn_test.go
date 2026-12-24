package toolbox

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func intPtr(v int) *int { return &v }

func TestResolveCaptionStyleDefaults(t *testing.T) {
	// Landscape: font about 4% of height, lowest edge at 0.95h, line
	// width capped at 90% of the frame.
	style, err := resolveCaptionStyle(captionBurnRequest{}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.Position != "bottom" || style.Alignment != 2 {
		t.Fatalf("position/alignment = %s/%d, want bottom/2", style.Position, style.Alignment)
	}
	if style.FontSize != 29 {
		t.Fatalf("default font_size = %d, want 29 (about 4%% of 720)", style.FontSize)
	}
	if style.MarginV != 36 {
		t.Fatalf("default margin_bottom = %d, want 36 (lowest edge 0.95h)", style.MarginV)
	}
	if style.MaxWidthPx != 1152 || style.MarginLR != 64 {
		t.Fatalf("max width/margin = %d/%d, want 1152/64 (90%% of 1280)", style.MaxWidthPx, style.MarginLR)
	}

	// Vertical: lowest edge at 0.75h clear of the social overlay band,
	// right edge inside the safe zone.
	style, err = resolveCaptionStyle(captionBurnRequest{}, 720, 1280)
	if err != nil {
		t.Fatal(err)
	}
	if style.FontSize != 51 {
		t.Fatalf("vertical default font_size = %d, want 51 (about 4%% of 1280)", style.FontSize)
	}
	if style.MarginV != 320 {
		t.Fatalf("vertical margin_bottom = %d, want 320 (lowest edge 0.75h)", style.MarginV)
	}
	if right := float64(720-style.MarginLR) / 720; right > 0.86 {
		t.Fatalf("vertical right edge = %.3fw, want <= 0.86w", right)
	}
}

func TestResolveCaptionStyleOptions(t *testing.T) {
	style, err := resolveCaptionStyle(captionBurnRequest{FontSize: 40, Position: "top"}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.Alignment != 8 || style.MarginV != 36 || style.FontSize != 40 {
		t.Fatalf("top style = %+v, want alignment 8, margin 36, font 40", style)
	}

	style, err = resolveCaptionStyle(captionBurnRequest{Position: "center", MarginBottom: intPtr(10)}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.Alignment != 5 || style.MarginV != 0 {
		t.Fatalf("center style = %+v, want alignment 5, margin 0", style)
	}

	// margin_bottom wins over safe_area_bottom; safe_area_bottom alone
	// matches the composition captions API.
	style, err = resolveCaptionStyle(captionBurnRequest{SafeAreaBottom: 0.85}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.MarginV != 108 {
		t.Fatalf("safe_area_bottom 0.85 margin = %d, want 108", style.MarginV)
	}
	style, err = resolveCaptionStyle(captionBurnRequest{SafeAreaBottom: 0.85, MarginBottom: intPtr(20)}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.MarginV != 20 {
		t.Fatalf("margin_bottom override = %d, want 20", style.MarginV)
	}

	// max_width as a share and as pixels.
	style, err = resolveCaptionStyle(captionBurnRequest{MaxWidth: 0.5}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.MaxWidthPx != 640 || style.MarginLR != 320 {
		t.Fatalf("max_width 0.5 = %d/%d, want 640/320", style.MaxWidthPx, style.MarginLR)
	}
	style, err = resolveCaptionStyle(captionBurnRequest{MaxWidth: 800}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	if style.MaxWidthPx != 800 || style.MarginLR != 240 {
		t.Fatalf("max_width 800px = %d/%d, want 800/240", style.MaxWidthPx, style.MarginLR)
	}
}

func TestResolveCaptionStyleRejectsBadOptions(t *testing.T) {
	bad := []captionBurnRequest{
		{Position: "middle"},
		{FontSize: 4},
		{FontSize: 400}, // over half the 720 frame height
		{MarginBottom: intPtr(-1)},
		{MarginTop: intPtr(-1)},
		{MarginBottom: intPtr(400)},
		{SafeAreaBottom: 1.5},
		{MaxWidth: -0.5},
		{MaxWidth: 2000}, // wider than the frame
		{FontSize: 40, MaxWidth: 100},
	}
	for _, r := range bad {
		if _, err := resolveCaptionStyle(r, 1280, 720); err == nil {
			t.Fatalf("resolveCaptionStyle(%+v) succeeded, want error", r)
		}
	}
}

func TestRenderCaptionASSUsesFramePlayRes(t *testing.T) {
	style, err := resolveCaptionStyle(captionBurnRequest{FontSize: 40}, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	ass := renderCaptionASS([]captionPage{{Start: 0, End: 1.5, Text: "Hello {caption} world"}}, style, 1280, 720)
	for _, want := range []string{"PlayResX: 1280", "PlayResY: 720", "Segoe UI,40,", ",2,64,64,36,1", `Hello \{caption\} world`, "0:00:00.00,0:00:01.50"} {
		if !strings.Contains(ass, want) {
			t.Fatalf("ASS missing %q:\n%s", want, ass)
		}
	}
}

// captionBBox burns one caption page onto a black frame through the real
// tool and measures the bright-pixel bounding box of a decoded frame.
func captionBBox(t *testing.T, width, height int, req map[string]any) image.Rectangle {
	t.Helper()
	box, _ := captionInk(t, width, height, req)
	return box
}

// Count contiguous bands of rows containing ink as well as their bounds.
// The wrapping fixture uses words with full-height letters on each line.
func captionInk(t *testing.T, width, height int, req map[string]any) (image.Rectangle, int) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "in.mp4")
	gen := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s="+strconv.Itoa(width)+"x"+strconv.Itoa(height)+":r=10:d=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", input)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate input: %v\n%s", err, out)
	}
	output := filepath.Join(dir, "out.mp4")
	req["input_path"] = input
	req["output_path"] = output
	data, _ := json.Marshal(req)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	result, _, err := doFFmpegCaptionBurnContext(ctx, "run", data)
	if err != nil {
		t.Fatalf("caption burn: %v", err)
	}
	if m, ok := result.(map[string]any); ok {
		if m["width"] != width || m["height"] != height {
			t.Fatalf("reported size = %vx%v, want %dx%d", m["width"], m["height"], width, height)
		}
	}
	frame := filepath.Join(dir, "frame.png")
	extract := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-i", output, "-frames:v", "1", frame)
	if out, err := extract.CombinedOutput(); err != nil {
		t.Fatalf("extract frame: %v\n%s", err, out)
	}
	f, err := os.Open(frame)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	bounds := img.Bounds()
	box := image.Rectangle{Min: image.Pt(bounds.Max.X, bounds.Max.Y)}
	bands := 0
	previousRow := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		rowHasInk := false
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r>>8 > 40 || g>>8 > 40 || b>>8 > 40 {
				rowHasInk = true
				if x < box.Min.X {
					box.Min.X = x
				}
				if y < box.Min.Y {
					box.Min.Y = y
				}
				if x+1 > box.Max.X {
					box.Max.X = x + 1
				}
				if y+1 > box.Max.Y {
					box.Max.Y = y + 1
				}
			}
		}
		if rowHasInk && !previousRow {
			bands++
		}
		previousRow = rowHasInk
	}
	if box.Empty() {
		t.Fatal("no caption pixels found in burned frame")
	}
	t.Logf("%dx%d caption bbox x %d-%d y %d-%d (w %d h %d, top %.3fh bottom %.3fh right %.3fw)",
		width, height, box.Min.X, box.Max.X, box.Min.Y, box.Max.Y,
		box.Dx(), box.Dy(), float64(box.Min.Y)/float64(height),
		float64(box.Max.Y)/float64(height), float64(box.Max.X)/float64(width))
	return box, bands
}

func captionRequest(text string, extra map[string]any) map[string]any {
	req := map[string]any{
		"segments":       []any{map[string]any{"text": text, "start": 0, "end": 0.9}},
		"words_per_page": 20,
	}
	for k, v := range extra {
		req[k] = v
	}
	return req
}

// Issue #98: font_size=40 at 720p rendered ~74px glyphs centred at
// 0.54-0.65h. It must now render at 40px em (glyph ink somewhat less)
// in the bottom safe area.
func TestCaptionBurnBBoxLandscapeBottom(t *testing.T) {
	box := captionBBox(t, 1280, 720, captionRequest("Hello caption world", map[string]any{"font_size": 40}))
	if h := box.Dy(); h < 20 || h > 48 {
		t.Fatalf("caption ink height = %dpx for font_size 40, want 20-48 (was ~74)", h)
	}
	if bottom := float64(box.Max.Y) / 720; bottom < 0.88 || bottom > 0.97 {
		t.Fatalf("caption bottom = %.3fh, want 0.88-0.97 (bottom safe area)", bottom)
	}
	if top := float64(box.Min.Y) / 720; top < 0.8 {
		t.Fatalf("caption top = %.3fh, want below 0.8h (not centred)", top)
	}
	if right := float64(box.Max.X) / 1280; right > 0.95 {
		t.Fatalf("caption right edge = %.3fw, want <= 0.95w", right)
	}
}

func TestCaptionBurnBBoxTwoLines(t *testing.T) {
	// Font fallback changes glyph widths. Verify the same caption needs
	// more than half a frame before testing the half-width constraint.
	const text = "This longer caption has enough words to wrap over two lines"
	one, wideLines := captionInk(t, 1280, 720, captionRequest(text,
		map[string]any{"font_size": 40, "max_width": 1.0}))
	if wideLines != 1 || one.Dx() <= 640 {
		t.Fatalf("full-width caption has %d lines and %dpx of ink, want one line wider than 640px", wideLines, one.Dx())
	}
	two, narrowLines := captionInk(t, 1280, 720, captionRequest(text,
		map[string]any{"font_size": 40, "max_width": 0.5}))
	if narrowLines != 2 || two.Dx() >= one.Dx() {
		t.Fatalf("half-width caption has %d lines and %dpx of ink, want two lines narrower than %dpx", narrowLines, two.Dx(), one.Dx())
	}
	if two.Dy() < one.Dy()*3/2 {
		t.Fatalf("two-line ink height = %d, one-line = %d; want wrapping to two lines", two.Dy(), one.Dy())
	}
	if two.Dx() > 660 {
		t.Fatalf("two-line width = %d, want within max_width 0.5*1280=640 plus outline", two.Dx())
	}
	if bottom := float64(two.Max.Y) / 720; bottom < 0.88 || bottom > 0.97 {
		t.Fatalf("two-line bottom = %.3fh, want 0.88-0.97 (grows upward from safe area)", bottom)
	}
}

func TestCaptionBurnBBoxVerticalSafeZone(t *testing.T) {
	box := captionBBox(t, 720, 1280, captionRequest("Hello caption world", map[string]any{"font_size": 48}))
	if h := box.Dy(); h < 24 || h > 58 {
		t.Fatalf("vertical caption ink height = %dpx for font_size 48, want 24-58", h)
	}
	if bottom := float64(box.Max.Y) / 1280; bottom > 0.8 || bottom < 0.6 {
		t.Fatalf("vertical caption bottom = %.3fh, want 0.6-0.8 (above the social overlay band)", bottom)
	}
	if right := float64(box.Max.X) / 720; right > 0.9 {
		t.Fatalf("vertical caption right edge = %.3fw, want <= 0.9w", right)
	}
}

func TestCaptionBurnBBoxTopAndCenter(t *testing.T) {
	top := captionBBox(t, 1280, 720, captionRequest("Hello caption world",
		map[string]any{"font_size": 40, "position": "top"}))
	if topFrac := float64(top.Min.Y) / 720; topFrac > 0.12 {
		t.Fatalf("top caption starts at %.3fh, want within 0.12h of the top", topFrac)
	}
	if bottom := float64(top.Max.Y) / 720; bottom > 0.25 {
		t.Fatalf("top caption bottom = %.3fh, want < 0.25h", bottom)
	}

	center := captionBBox(t, 1280, 720, captionRequest("Hello caption world",
		map[string]any{"font_size": 40, "position": "center"}))
	mid := float64(center.Min.Y+center.Max.Y) / 2 / 720
	if mid < 0.4 || mid > 0.6 {
		t.Fatalf("center caption midpoint = %.3fh, want 0.4-0.6h", mid)
	}
}

// syntheticFont builds a minimal sfnt with one name table carrying the
// given records, so the family parser is tested without a system font.
func syntheticFont(records []struct {
	platform, encoding, language, nameID uint16
	text                                 string
}) []byte {
	storage := []byte{}
	nameTable := make([]byte, 6)
	binary.BigEndian.PutUint16(nameTable[2:4], uint16(len(records)))
	for _, r := range records {
		var raw []byte
		if r.platform == 1 {
			raw = []byte(r.text)
		} else {
			for _, u := range utf16.Encode([]rune(r.text)) {
				raw = binary.BigEndian.AppendUint16(raw, u)
			}
		}
		rec := make([]byte, 12)
		binary.BigEndian.PutUint16(rec[0:2], r.platform)
		binary.BigEndian.PutUint16(rec[2:4], r.encoding)
		binary.BigEndian.PutUint16(rec[4:6], r.language)
		binary.BigEndian.PutUint16(rec[6:8], r.nameID)
		binary.BigEndian.PutUint16(rec[8:10], uint16(len(raw)))
		binary.BigEndian.PutUint16(rec[10:12], uint16(len(storage)))
		nameTable = append(nameTable, rec...)
		storage = append(storage, raw...)
	}
	binary.BigEndian.PutUint16(nameTable[4:6], uint16(6+len(records)*12))
	nameTable = append(nameTable, storage...)

	font := make([]byte, 12+16)
	copy(font, []byte{0, 1, 0, 0})
	binary.BigEndian.PutUint16(font[4:6], 1)
	copy(font[12:16], "name")
	binary.BigEndian.PutUint32(font[20:24], uint32(len(font)))
	binary.BigEndian.PutUint32(font[24:28], uint32(len(nameTable)))
	return append(font, nameTable...)
}

func TestFontFamilyName(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Typographic family (16) beats legacy family (1); a Windows
	// record beats a Macintosh one.
	path := write("face.ttf", syntheticFont([]struct {
		platform, encoding, language, nameID uint16
		text                                 string
	}{
		{1, 0, 0, 1, "Mac Family"},
		{3, 1, 0x409, 1, "Legacy Family"},
		{3, 1, 0x409, 16, "Typographic Family"},
	}))
	if family, err := fontFamilyName(path); err != nil || family != "Typographic Family" {
		t.Fatalf("fontFamilyName = %q, %v; want Typographic Family", family, err)
	}
	if _, err := fontFamilyName(write("junk.ttf", []byte("not a font at all"))); err == nil {
		t.Fatal("fontFamilyName accepted a non-font file")
	}
}

func TestCaptionBurnFontFileChangesFace(t *testing.T) {
	candidates := []string{
		"/usr/share/fonts/truetype/dejavu/DejaVuSerif-Bold.ttf",
		"/usr/share/fonts/TTF/DejaVuSerif-Bold.ttf",
		"/Library/Fonts/Georgia.ttf",
		`C:\Windows\Fonts\georgia.ttf`,
	}
	fontFile := ""
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			fontFile = c
			break
		}
	}
	if fontFile == "" {
		t.Skip("no known serif font file on this machine")
	}
	sans := captionBBox(t, 1280, 720, captionRequest("Hello caption world", map[string]any{"font_size": 40}))
	serif := captionBBox(t, 1280, 720, captionRequest("Hello caption world",
		map[string]any{"font_size": 40, "font_file": fontFile}))
	if serif.Dx() == sans.Dx() && serif.Dy() == sans.Dy() {
		t.Fatalf("font_file %s rendered identical bbox %v to the default face", fontFile, serif)
	}
	if bottom := float64(serif.Max.Y) / 720; bottom < 0.88 || bottom > 0.97 {
		t.Fatalf("font_file caption bottom = %.3fh, want 0.88-0.97", bottom)
	}
}
