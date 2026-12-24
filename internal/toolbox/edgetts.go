package toolbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kolonist/edgetts"
)

// edgeTTSRequest has no pitch field on purpose. The synthesis library
// (github.com/kolonist/edgetts) accepts only voice, rate and volume, and
// always sends a default pitch, so a requested pitch could only ever be
// accepted and silently ignored. Leaving it out makes such a request fail as
// an unknown field instead.
type edgeTTSRequest struct {
	Text           string `json:"text"`
	Voice          string `json:"voice,omitempty"`
	Rate           string `json:"rate,omitempty"`
	Volume         string `json:"volume,omitempty"`
	OutputPath     string `json:"output_path,omitempty"`
	Output         string `json:"output,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// edgeAdjustment is the only form the service accepts for rate and volume.
var edgeAdjustment = regexp.MustCompile(`^[+-]\d+%$`)

// edgeSynthesize returns MP3 bytes for text and the service's word timings. A
// variable so tests can run the tool end to end without reaching the service.
var edgeSynthesize = synthesizeEdgeTTSContext

func doEdgeTTS(op string, data []byte) (any, []string, error) {
	return doEdgeTTSContext(context.Background(), op, data)
}

func doEdgeTTSContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r edgeTTSRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.Text) == "" {
		return nil, nil, failure("invalid_request", "text is required", nil)
	}

	voice := r.Voice
	if voice == "" {
		voice = "en-US-ChristopherNeural"
	}
	rate := r.Rate
	if rate == "" {
		rate = "+0%"
	}
	volume := r.Volume
	if volume == "" {
		volume = "+0%"
	}
	if !edgeAdjustment.MatchString(rate) || !edgeAdjustment.MatchString(volume) {
		return nil, nil, failure("invalid_request", "rate and volume must look like +10% or -20%", map[string]any{"rate": rate, "volume": volume})
	}
	timeout, err := positiveTimeout(r.TimeoutSeconds, 30)
	if err != nil {
		return nil, nil, err
	}

	outPath := r.OutputPath
	if outPath == "" {
		outPath = r.Output
	}
	if outPath == "" {
		outPath = defaultOutput(ctx, "edge_tts.mp3")
	}

	if op == "estimate" {
		res := estimateResult([]string{"edge_tts_synthesize"})
		res["voice"] = voice
		res["output"] = outPath
		res["estimated_cost"] = 0.0
		res["network"] = true
		return res, nil, nil
	}

	if err := outputPath(outPath, true, false); err != nil {
		return nil, nil, err
	}

	audioBytes, words, err := edgeSynthesize(ctx, r.Text, voice, rate, volume, timeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, nil, failure("command_timeout", timeoutMessage("edge-tts synthesis", timeout)+"; "+edgeNetworkHint, map[string]any{"fallback_tool": "piper_tts"})
		}
		return nil, nil, edgeFailure(err)
	}

	if err := os.WriteFile(outPath, audioBytes, 0o644); err != nil {
		return nil, nil, failure("output_failed", fmt.Sprintf("failed to write output: %v", err), nil)
	}

	res := map[string]any{
		"output":     outPath,
		"voice":      voice,
		"size_bytes": len(audioBytes),
		"format":     "mp3",
		"provider":   "microsoft_edge",
	}
	if len(words) > 0 {
		// The service's own word timings, in seconds from the start of the
		// clip: exact caption timing without listening to the audio again.
		timed := make([]map[string]any, 0, len(words))
		for _, w := range words {
			text := strings.TrimSpace(w.Text)
			if text == "" {
				continue
			}
			start := float64(w.Offset) / 1000
			timed = append(timed, map[string]any{"word": text, "start": start, "end": start + float64(w.Duration)/1000})
		}
		res["words"] = timed
	}
	// Measured from the written file, the same way the other speech tools
	// measure theirs. Optional: the audio is delivered even where ffprobe is
	// unavailable.
	if dur, err := probeDurationContext(ctx, outPath, 5*time.Second); err == nil && dur > 0 {
		res["duration_seconds"] = dur
	}
	return res, nil, nil
}

func synthesizeEdgeTTSContext(parent context.Context, text, voice, rate, volume string, timeout time.Duration) ([]byte, []edgetts.SpeechMetadata, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	client := edgetts.New(edgetts.Args{Voice: voice, Rate: rate, Volume: volume})
	speaker := client.Speak(text)
	audio, err := speaker.GetSound(ctx, edgetts.OutputFormatMp3)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, err
	}
	words, _ := speaker.GetMetadata()
	return audio, words, nil
}

// edgeNetworkHint is the actionable part of an Edge failure. The raw error
// ("tls: first record does not look like a TLS handshake") names neither the
// likely cause (a proxy the connection must go through, or one intercepting
// it) nor the way out (Piper, free and local).
const edgeNetworkHint = "Edge TTS is a network service: check the connection and, behind a proxy, " +
	"HTTPS_PROXY/NO_PROXY (an intercepting proxy's CA goes in FACET_EDGE_TTS_CA_FILE); " +
	"for offline narration use piper_tts, the free local voice"

// edgeFailure wraps a synthesis error with its likely cause and the
// fallback, keeping the raw error for diagnosis. A voice or request the
// service refused is not dressed up as a network problem.
func edgeFailure(err error) error {
	message := err.Error()
	lower := strings.ToLower(message)
	network := false
	for _, marker := range []string{
		"tls", "proxy", "dial", "connection", "handshake", "timeout", "deadline",
		"no such host", "dns", "eof", "websocket", "bad status", "i/o timeout",
		"network is unreachable", "connection refused", "connection reset",
	} {
		if strings.Contains(lower, marker) {
			network = true
			break
		}
	}
	if !network {
		return failure("tts_failed", "edge-tts synthesis failed: "+message, nil)
	}
	proxyConfigured := false
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			proxyConfigured = true
		}
	}
	return failure("tts_failed", "edge-tts synthesis failed: "+message+"; "+edgeNetworkHint,
		map[string]any{"fallback_tool": "piper_tts", "proxy_configured": proxyConfigured})
}
