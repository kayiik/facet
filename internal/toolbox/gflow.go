package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type gflowVideoRequest struct {
	Provider       string  `json:"provider,omitempty"`
	Prompt         string  `json:"prompt"`
	Model          string  `json:"model,omitempty"`
	Duration       float64 `json:"duration,omitempty"`
	AspectRatio    string  `json:"aspect_ratio,omitempty"`
	Resolution     string  `json:"resolution,omitempty"`
	StartFrame     string  `json:"start_frame,omitempty"`
	EndFrame       string  `json:"end_frame,omitempty"`
	OutputPath     string  `json:"output_path,omitempty"`
	Mock           bool    `json:"mock,omitempty"`
	TimeoutSeconds int     `json:"timeout_seconds,omitempty"`
}

type gflowImageRequest struct {
	Provider       string `json:"provider,omitempty"`
	Prompt         string `json:"prompt"`
	Model          string `json:"model,omitempty"`
	AspectRatio    string `json:"aspect_ratio,omitempty"`
	Count          int    `json:"count,omitempty"`
	ReferenceImage string `json:"reference_image,omitempty"`
	OutputPath     string `json:"output_path,omitempty"`
	Mock           bool   `json:"mock,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

func doGFlowVideo(op string, data []byte) (any, []string, error) {
	return doGFlowVideoContext(context.Background(), op, data)
}

func doGFlowVideoContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r gflowVideoRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return nil, nil, failure("invalid_request", "prompt is required", nil)
	}
	r.Provider = gflowProviderID(r.Provider, "flow")
	if r.Model == "" && r.Provider == "flow" {
		r.Model = "veo-3.1"
	}
	if r.Duration == 0 {
		r.Duration = 6
	}
	if r.AspectRatio == "" {
		r.AspectRatio = "landscape"
	}
	if r.Resolution == "" {
		r.Resolution = "1080p"
	}
	if !slices.Contains([]float64{4, 6, 8, 10}, r.Duration) ||
		!slices.Contains([]string{"landscape", "portrait", "square"}, r.AspectRatio) ||
		!slices.Contains([]string{"720p", "1080p", "4k"}, r.Resolution) {
		return nil, nil, failure("invalid_request", "gflow video requires duration 4/6/8/10, aspect landscape/portrait/square, and resolution 720p/1080p/4k", nil)
	}
	timeout, err := cloudTimeout(r.TimeoutSeconds, 300)
	if err != nil {
		return nil, nil, err
	}
	if op == "estimate" {
		return gflowEstimate("gflow_video_generate", r.Mock, r.Provider), nil, nil
	}
	if r.OutputPath == "" {
		r.OutputPath = defaultOutput(ctx, "gflow_video.mp4")
	}
	res := map[string]any{"provider": r.Provider, "model": r.Model, "prompt": r.Prompt,
		"duration": r.Duration, "aspect_ratio": r.AspectRatio, "resolution": r.Resolution,
		"output": r.OutputPath, "mock": r.Mock}
	if r.Mock {
		if err := gflowSafeOutput(r.OutputPath); err != nil {
			return nil, nil, err
		}
		if err := createMockVideo(r.OutputPath, 1920, 1080, r.Duration); err != nil {
			return nil, nil, err
		}
		return res, nil, nil
	}
	provider, err := mediaProvider("video")
	if err != nil {
		return nil, nil, err
	}
	return publishGFlow(ctx, "video", r.OutputPath, 1, timeout, res, func(ctx context.Context, stage string) ([]gflowMedia, []string, error) {
		return provider.GenerateVideo(ctx, stage, r)
	})
}

func doGFlowImage(op string, data []byte) (any, []string, error) {
	return doGFlowImageContext(context.Background(), op, data)
}

func doGFlowImageContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r gflowImageRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return nil, nil, failure("invalid_request", "prompt is required", nil)
	}
	r.Provider = gflowProviderID(r.Provider, "flow")
	if r.Model == "" && r.Provider == "flow" {
		r.Model = "narwhal"
	}
	if r.AspectRatio == "" {
		r.AspectRatio = "landscape"
	}
	if r.Count == 0 {
		r.Count = 1
	}
	if !slices.Contains([]string{"landscape", "portrait", "square", "4:3", "3:4"}, r.AspectRatio) || r.Count < 1 || r.Count > 4 {
		return nil, nil, failure("invalid_request", "gflow image requires aspect landscape/portrait/square/4:3/3:4, and count 1-4", nil)
	}
	timeout, err := cloudTimeout(r.TimeoutSeconds, 180)
	if err != nil {
		return nil, nil, err
	}
	if op == "estimate" {
		return gflowEstimate("gflow_image_generate", r.Mock, r.Provider), nil, nil
	}
	if r.OutputPath == "" {
		r.OutputPath = defaultOutput(ctx, "gflow_image.png")
	}
	res := map[string]any{"provider": r.Provider, "model": r.Model, "prompt": r.Prompt,
		"aspect_ratio": r.AspectRatio, "output": r.OutputPath, "mock": r.Mock}
	if r.Mock {
		if err := gflowSafeOutput(r.OutputPath); err != nil {
			return nil, nil, err
		}
		if err := createMockPNG(r.OutputPath, 1920, 1080, "Google Flow: "+r.Prompt); err != nil {
			return nil, nil, failure("command_failed", "failed to create mock image", nil)
		}
		return res, nil, nil
	}
	provider, err := mediaProvider("image")
	if err != nil {
		return nil, nil, err
	}
	return publishGFlow(ctx, "image", r.OutputPath, r.Count, timeout, res, func(ctx context.Context, stage string) ([]gflowMedia, []string, error) {
		return provider.GenerateImage(ctx, stage, r)
	})
}

func gflowEstimate(operation string, mock bool, provider string) map[string]any {
	res := estimateResult([]string{operation})
	res["provider"] = provider
	res["network"] = !mock
	res["mock"] = mock
	res["cost_known"] = mock
	if !mock {
		res["estimated_cost"] = nil
	}
	return res
}

// Guard multiplication as well as negative values before filesystem/network work.
func cloudTimeout(seconds, fallback int) (time.Duration, error) {
	if seconds < 0 || int64(seconds) > int64((1<<63-1)/time.Second) {
		return 0, failure("invalid_request", "timeout_seconds is out of range", nil)
	}
	return positiveTimeout(seconds, fallback)
}

type gflowMedia struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	URL       string `json:"url"`
	LocalPath string `json:"local_path"`
	MIMEType  string `json:"mime_type"`
}

type gflowOutput struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	MIMEType   string `json:"mime_type"`
	Output     string `json:"output"`
	SourceFile string `json:"source_file"`
	SHA256     string `json:"sha256"`
}

const gflowStdoutLimit = 1 << 20

type gflowStdout struct {
	data     bytes.Buffer
	overflow bool
}

func (b *gflowStdout) Write(p []byte) (int, error) {
	n := len(p)
	remaining := gflowStdoutLimit - b.data.Len()
	if n > remaining {
		b.overflow = true
		p = p[:remaining]
	}
	_, _ = b.data.Write(p)
	// Drain excess output without retaining it or disrupting a possibly paid download.
	return n, nil
}

func gflowSafeOutput(path string) error {
	if strings.TrimSpace(path) == "" {
		return failure("invalid_request", "output path is required", nil)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return failure("invalid_request", "output path cannot be resolved", nil)
	}
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return failure("invalid_request", "output path cannot be inspected", nil)
		}
		if err == nil && (info.Mode()&os.ModeSymlink != 0 || (p == filepath.Clean(path) && !info.Mode().IsRegular()) || (p != filepath.Clean(path) && !info.IsDir())) {
			return failure("invalid_request", "output must be a regular file without symlink ancestors", nil)
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

// MediaProvider generates media once and returns the assets saved in the supplied staging directory.
type MediaProvider interface {
	GenerateImage(context.Context, string, gflowImageRequest) ([]gflowMedia, []string, error)
	GenerateVideo(context.Context, string, gflowVideoRequest) ([]gflowMedia, []string, error)
	GenerateAudio(context.Context, string, gflowAudioRequest) ([]gflowMedia, []string, error)
}
type cliMediaProvider struct{ binary string }

func mediaProvider(kind string) (MediaProvider, error) {
	if endpoint := os.Getenv("FACET_GFLOW_URL"); endpoint != "" && kind != "audio" {
		return httpMediaProvider{endpoint: strings.TrimRight(endpoint, "/")}, nil
	}
	bin, err := lookPath("gflow")
	if err != nil {
		return nil, failure("dependency_missing", "gflow CLI is required; install and authenticate it", nil)
	}
	return cliMediaProvider{binary: bin}, nil
}

func gflowProviderID(id, fallback string) string {
	if id != "" {
		return id
	}
	if p := os.Getenv("GFLOW_PROVIDER"); p != "" {
		return p
	}
	return fallback
}

type gflowAudioRequest struct {
	Prompt         string `json:"prompt"`
	Provider       string `json:"provider,omitempty"`
	OutputPath     string `json:"output_path,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

func doGFlowAudioContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r gflowAudioRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return nil, nil, failure("invalid_request", "prompt is required", nil)
	}
	r.Provider = gflowProviderID(r.Provider, "gemini")
	timeout, err := cloudTimeout(r.TimeoutSeconds, 720)
	if err != nil {
		return nil, nil, err
	}
	if op == "estimate" {
		return gflowEstimate("gflow_audio_generate", false, r.Provider), nil, nil
	}
	if r.OutputPath == "" {
		r.OutputPath = defaultOutput(ctx, "gflow_audio.mp3")
	}
	res := map[string]any{"output": r.OutputPath, "provider": r.Provider, "prompt": r.Prompt}
	provider, err := mediaProvider("audio")
	if err != nil {
		return nil, nil, err
	}
	return publishGFlow(ctx, "audio", r.OutputPath, 1, timeout, res, func(ctx context.Context, stage string) ([]gflowMedia, []string, error) {
		return provider.GenerateAudio(ctx, stage, r)
	})
}

func (p cliMediaProvider) GenerateAudio(ctx context.Context, stage string, r gflowAudioRequest) ([]gflowMedia, []string, error) {
	// gflow audio has no model flag. Its adapter selects the music model.
	return runGFlowCLI(ctx, p.binary, stage, []string{"audio", "-P", r.Provider}, r.Prompt)
}

func (p cliMediaProvider) GenerateVideo(ctx context.Context, stage string, r gflowVideoRequest) ([]gflowMedia, []string, error) {
	args := []string{"video", "-P", r.Provider, "-m", r.Model, "-d", fmt.Sprint(int(r.Duration)), "-a", r.AspectRatio, "-r", r.Resolution}
	if r.StartFrame != "" {
		args = append(args, "--start", r.StartFrame)
	}
	if r.EndFrame != "" {
		args = append(args, "--end", r.EndFrame)
	}
	return runGFlowCLI(ctx, p.binary, stage, args, r.Prompt)
}

func (p cliMediaProvider) GenerateImage(ctx context.Context, stage string, r gflowImageRequest) ([]gflowMedia, []string, error) {
	args := []string{"image", "-P", r.Provider, "-a", r.AspectRatio, "-m", r.Model, "-c", fmt.Sprint(r.Count)}
	if r.ReferenceImage != "" {
		args = append(args, "--ref", r.ReferenceImage)
	}
	return runGFlowCLI(ctx, p.binary, stage, args, r.Prompt)
}

func gflowTargets(output string, count int) ([]string, error) {
	targets := make([]string, count)
	for i := range targets {
		targets[i] = output
		if i > 0 {
			ext := filepath.Ext(output)
			targets[i] = strings.TrimSuffix(output, ext) + fmt.Sprintf("-%d", i+1) + ext
		}
		if err := gflowSafeOutput(targets[i]); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func publishGFlow(caller context.Context, kind, output string, count int, timeout time.Duration, res map[string]any, generate func(context.Context, string) ([]gflowMedia, []string, error)) (_ any, warnings []string, resultErr error) {
	targets, err := gflowTargets(output, count)
	if err != nil {
		return nil, nil, err
	}
	if err := outputPath(output, true, false); err != nil {
		return nil, nil, err
	}
	parent, err := filepath.Abs(filepath.Dir(output))
	if err != nil {
		return nil, nil, failure("invalid_request", "invalid output directory", nil)
	}
	stage, err := os.MkdirTemp(parent, ".gflow-*")
	if err != nil {
		return nil, nil, failure("command_failed", "could not create gflow staging directory", nil)
	}
	quarantine := false
	defer func() {
		// A failed or timed-out CLI may already have downloaded paid media:
		// that is kept and reported as recovery_path, never deleted. An empty
		// staging folder holds nothing to recover and is removed, so a failure
		// leaves no stray folder behind.
		if !quarantine || emptyDir(stage) {
			_ = os.RemoveAll(stage)
			return
		}
		var toolErr *toolFailure
		if errors.As(resultErr, &toolErr) {
			toolErr.err.Details["recovery_path"] = stage
			toolErr.err.Details["quarantined"] = true
		}
	}()
	// Resolve both sides of containment, including Windows short-name ancestors.
	canonicalStage, err := filepath.EvalSymlinks(stage)
	if err != nil {
		return nil, nil, failure("command_failed", "could not resolve gflow staging directory", nil)
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return nil, nil, failure("command_failed", "could not open gflow staging directory", nil)
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(caller, timeout)
	defer cancel()
	quarantine = true
	media, warnings, err := generate(ctx, stage)
	if err != nil {
		return nil, nil, err
	}
	if kind == "audio" && len(media) > count {
		// Music adapters may return several tracks from a single prompt.
		count = len(media)
		targets, err = gflowTargets(output, count)
		if err != nil {
			return nil, nil, err
		}
	}
	if len(media) == 0 || len(media) > count || (len(media) != count && len(warnings) == 0) {
		return nil, nil, failure("provider_response_invalid", "unexpected number of saved gflow assets", nil)
	}
	count = len(media)
	targets = targets[:count]
	outputs := make([]gflowOutput, count)
	seen := make(map[string]bool, count)
	// Validate every artifact before replacing any requested output.
	for i, item := range media {
		if kind == "audio" && item.ID == "" {
			item.ID = fmt.Sprintf("track-%d", i+1)
		}
		validType := item.Type == kind || (kind == "audio" && item.Type == "video")
		if item.ID == "" || !validType || item.LocalPath == "" || seen[item.ID] {
			return nil, nil, failure("provider_response_invalid", "gflow returned incomplete or inconsistent media metadata", nil)
		}
		seen[item.ID] = true
		source := item.LocalPath
		if !filepath.IsAbs(source) {
			source = filepath.Join(stage, source)
		}
		resolved, err := filepath.EvalSymlinks(source)
		if err != nil {
			return nil, nil, failure("provider_response_invalid", "gflow returned an inaccessible local_path", nil)
		}
		rel, err := filepath.Rel(canonicalStage, resolved)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, nil, failure("provider_response_invalid", "gflow local_path escapes its staging directory", nil)
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, nil, failure("provider_response_invalid", "gflow local_path must name a nonempty regular file", nil)
		}
		media[i].LocalPath = rel
		// Report the media type of the BYTES, not the provider's claim about
		// them. Google Flow returns JPEG data while declaring "image/png", so
		// passing its value through published a false content type to any host
		// that trusts it — and the host validates artifact metadata. Detection
		// reads the file's own signature; the provider's value is kept only
		// when the bytes do not identify themselves.
		if !strings.HasPrefix(item.MIMEType, item.Type+"/") && !(kind == "audio" && item.MIMEType == "") {
			return nil, nil, failure("provider_response_invalid", "gflow returned an invalid media type", nil)
		}
		mime := item.MIMEType
		if detected := detectMediaType(resolved); detected != "" {
			mime = detected
		}
		if mime == "" {
			return nil, nil, failure("provider_response_invalid", "could not identify gflow audio asset", nil)
		}
		outputs[i] = gflowOutput{ID: item.ID, Type: item.Type, MIMEType: mime, Output: targets[i], SourceFile: filepath.ToSlash(rel)}
	}
	copies := make([]string, count)
	for i, item := range media {
		source, err := root.Open(item.LocalPath)
		if err != nil {
			return nil, nil, failure("command_failed", "could not open gflow artifact", nil)
		}
		temp, err := os.CreateTemp(parent, ".gflow-copy-*")
		if err != nil {
			source.Close()
			return nil, nil, failure("command_failed", "could not stage gflow artifact copy", nil)
		}
		defer os.Remove(temp.Name())
		copies[i] = temp.Name()
		hash := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(temp, hash), source)
		source.Close()
		closeErr := temp.Close()
		if copyErr != nil || closeErr != nil {
			return nil, nil, failure("command_failed", "could not copy gflow artifact", nil)
		}
		if err := gflowSafeOutput(targets[i]); err != nil {
			return nil, nil, err
		}
		outputs[i].SHA256 = hex.EncodeToString(hash.Sum(nil))
	}
	if err := publishFileSet(copies, targets, true); err != nil {
		return nil, nil, err
	}
	quarantine = false
	res["outputs"] = outputs
	return res, warnings, nil
}

// emptyDir reports whether dir exists and holds nothing. Anything else —
// entries, or an error reading it — counts as not empty, so nothing that
// might be recovered is ever deleted on a guess.
func emptyDir(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	return len(names) == 0 && errors.Is(err, io.EOF)
}

// detectMediaType reports the media type implied by a file's own signature, or
// "" when the bytes do not identify themselves.
//
// A provider's declared content type is a claim; the bytes are evidence. Google
// Flow declares "image/png" for JPEG data, so relaying its value published a
// content type contradicted by the file itself.
func detectMediaType(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var header [512]byte
	n, err := f.Read(header[:])
	if err != nil && n == 0 {
		return ""
	}
	switch detected := http.DetectContentType(header[:n]); {
	case strings.HasPrefix(detected, "image/"), strings.HasPrefix(detected, "video/"),
		strings.HasPrefix(detected, "audio/"):
		return detected
	}
	return ""
}

// boundedBuffer keeps at most a small prefix of what is written to it.
//
// Provider stderr is untrusted in both size and content: it may be a firehose
// of progress output, and it may carry credentials or signed URLs. Bounding it
// means a chatty CLI cannot exhaust memory, and the extraction below is what
// keeps secrets out of the envelope.
type boundedBuffer struct {
	data []byte
}

const providerStderrLimit = 8 << 10

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := providerStderrLimit - len(b.data); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		b.data = append(b.data, p[:room]...)
	}
	// Always report the full length: reporting less makes the writer retry.
	return len(p), nil
}

func (b *boundedBuffer) String() string { return string(b.data) }

// providerErrorLine extracts the CLI's own error sentence, or "" when there is
// nothing safe to report.
//
// Only the line the CLI prints for a human — "Error: ..." — is considered.
// That is prose describing what went wrong, not a dump of request state. A
// line carrying anything token-shaped is dropped rather than relayed, because
// a helpful message is not worth leaking a credential.
func providerErrorLine(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Error:") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "Error:"))
		if line == "" || looksSecret(line) {
			return ""
		}
		return bounded(line)
	}
	return ""
}

// looksSecret reports whether a line may carry a credential or signed URL.
//
// Deliberately broad: the cost of dropping a useful message is one generic
// error, and the cost of relaying a token is a leaked credential in whatever
// the host stores or displays.
func looksSecret(line string) bool {
	lower := strings.ToLower(line)
	for _, marker := range []string{
		"key=", "token=", "secret", "password", "authorization",
		"bearer ", "signature=", "x-goog-", "sig=", "credential",
		"api_key", "apikey", "access_token",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	// A long unbroken run of base64-ish characters is a token, not prose.
	for _, field := range strings.Fields(line) {
		if len(field) >= 40 && !strings.ContainsAny(field, " .,;:!?") {
			alnum := 0
			for _, r := range field {
				if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
					r == '-' || r == '_' {
					alnum++
				}
			}
			if alnum*10 >= len(field)*9 {
				return true
			}
		}
	}
	return false
}

func runGFlowCLI(ctx context.Context, bin, stage string, args []string, prompt string) ([]gflowMedia, []string, error) {
	// -o is a directory in the public CLI. Never retry through a second transport.
	args = append(args, "-o", stage, "--json", "--", prompt)
	cmd := newCommand(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	var stdout gflowStdout
	cmd.Stdout = &stdout
	// Provider diagnostics may contain credentials or signed URLs, so stderr is
	// NOT passed through — but the provider's own error line is the only thing
	// that explains a failure, and discarding it entirely left every failure
	// reading the same way.
	//
	// Verified: an auth problem in the gflow CLI reported
	//
	//	Error: generation failed (500): CAPTCHA_FAILED: Cannot access contents
	//	of the page. Extension manifest must request permission...
	//
	// and Facet reported "gflow CLI failed; check provider authentication and
	// availability" — true, unactionable, and identical to what a quota
	// exhaustion or a network outage would say.
	//
	// Captured to a bounded buffer and mined for the CLI's own "Error:" line,
	// which is prose the CLI prints for a human. Anything token-shaped is
	// dropped rather than relayed.
	var stderr boundedBuffer
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if stdout.overflow {
		return nil, nil, failure("provider_response_invalid", "gflow stdout exceeded the 1 MiB limit; no retry was attempted", nil)
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return nil, nil, failure("command_timeout", "gflow timed out; generation may still be running; no retry was attempted", nil)
		}
		if errors.Is(runErr, exec.ErrWaitDelay) {
			return nil, nil, failure("command_timeout", "gflow output pipes did not close after CLI exit; no retry was attempted", nil)
		}
		var saved []gflowMedia
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && args[0] != "audio" && json.Unmarshal(stdout.data.Bytes(), &saved) == nil && len(saved) > 0 {
			return saved, []string{"gflow exited with an error after saving media; only confirmed outputs were published"}, nil
		}
		msg := "gflow CLI failed; check provider authentication and availability; no retry was attempted"
		if reason := providerErrorLine(stderr.String()); reason != "" {
			msg = "gflow CLI failed: " + reason + "; no retry was attempted"
		}
		return nil, nil, failure("command_failed", msg, nil)
	}

	var media []gflowMedia
	var errDecode error
	if args[0] == "audio" {
		var result struct {
			Assets []gflowMedia `json:"assets"`
		}
		errDecode = json.Unmarshal(stdout.data.Bytes(), &result)
		media = result.Assets
	} else {
		errDecode = json.Unmarshal(stdout.data.Bytes(), &media)
	}
	if errDecode != nil {
		return nil, nil, failure("provider_response_invalid", "gflow stdout was not valid media JSON", nil)
	}
	return media, nil, nil
}
