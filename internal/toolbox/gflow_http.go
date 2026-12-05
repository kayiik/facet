package toolbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FACET_GFLOW_URL is the local server origin (or its /v1 URL).
// Audio stays on the CLI: gflow serve exposes only image and video generation.
type httpMediaProvider struct {
	endpoint string
}

func (httpMediaProvider) GenerateAudio(context.Context, string, gflowAudioRequest) ([]gflowMedia, []string, error) {
	return nil, nil, failure("invalid_request", "gflow serve has no audio endpoint", nil)
}

func (p httpMediaProvider) request(ctx context.Context, route string, payload any) (*http.Response, error) {
	u, err := url.Parse(p.endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/v1") || (u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, failure("invalid_request", "FACET_GFLOW_URL must point to a loopback gflow serve endpoint", nil)
	}
	token := os.Getenv("FLOW_API_TOKEN")
	if token == "" {
		return nil, failure("dependency_missing", "FLOW_API_TOKEN is required by gflow serve", nil)
	}
	var body io.Reader
	method := "GET"
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
		method = "POST"
	}
	u.Path = "/v1/" + route
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, failure("command_failed", "gflow serve request failed; no retry was attempted", nil)
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, failure("command_failed", fmt.Sprintf("gflow serve returned HTTP %d", resp.StatusCode), nil)
	}
	return resp, nil
}

func (p httpMediaProvider) json(ctx context.Context, route string, payload, result any) error {
	resp, err := p.request(ctx, route, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, gflowStdoutLimit+1))
	if err != nil || len(data) > gflowStdoutLimit || json.Unmarshal(data, result) != nil {
		return failure("provider_response_invalid", "invalid gflow serve JSON response", nil)
	}
	return nil
}

func (p httpMediaProvider) verify(ctx context.Context, provider string) error {
	var list struct{ Data []struct{ ID string } }
	if err := p.json(ctx, "models", nil, &list); err != nil {
		return err
	}
	for _, m := range list.Data {
		if m.ID == provider {
			return nil
		}
	}
	return failure("invalid_request", "selected provider does not match gflow serve; check GFLOW_PROVIDER", nil)
}

func (p httpMediaProvider) download(ctx context.Context, route, id, stage, kind string, index int) (gflowMedia, error) {
	resp, err := p.request(ctx, route, nil)
	if err != nil {
		return gflowMedia{}, err
	}
	defer resp.Body.Close()
	name := fmt.Sprintf("asset-%d", index)
	path := filepath.Join(stage, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return gflowMedia{}, err
	}
	_, err = io.Copy(f, resp.Body)
	closeErr := f.Close()
	if err != nil {
		return gflowMedia{}, err
	}
	if closeErr != nil {
		return gflowMedia{}, closeErr
	}
	mime := detectMediaType(path)
	if mime == "" {
		mime = strings.Split(resp.Header.Get("Content-Type"), ";")[0]
	}
	return gflowMedia{ID: id, Type: kind, MIMEType: mime, LocalPath: path}, nil
}

func (p httpMediaProvider) GenerateImage(ctx context.Context, stage string, r gflowImageRequest) ([]gflowMedia, []string, error) {
	if err := p.verify(ctx, r.Provider); err != nil {
		return nil, nil, err
	}
	body := map[string]any{"model": r.Model, "prompt": r.Prompt, "n": r.Count, "aspect": r.AspectRatio, "response_format": "url"}
	if r.ReferenceImage != "" {
		body["reference_media_ids"] = []string{r.ReferenceImage}
	}
	var result struct{ Data []struct{ URL string } }
	if err := p.json(ctx, "images/generations", body, &result); err != nil {
		return nil, nil, err
	}
	if len(result.Data) != r.Count {
		return nil, nil, failure("provider_response_invalid", "unexpected gflow image count", nil)
	}
	var media []gflowMedia
	for i, item := range result.Data {
		u, err := url.Parse(item.URL)
		if err != nil || !strings.HasPrefix(u.Path, "/v1/files/") {
			return nil, nil, failure("provider_response_invalid", "invalid gflow file URL", nil)
		}
		id := strings.TrimPrefix(u.Path, "/v1/files/")
		if !validGFlowID(id) {
			return nil, nil, failure("provider_response_invalid", "invalid gflow file ID", nil)
		}
		// Retrieve the opaque file ID only from our configured server.
		asset, err := p.download(ctx, "files/"+id, fmt.Sprintf("image-%d", i+1), stage, "image", i)
		if err != nil {
			return nil, nil, err
		}
		media = append(media, asset)
	}
	return media, nil, nil
}

func validGFlowID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\?#%")
}

func (p httpMediaProvider) GenerateVideo(ctx context.Context, stage string, r gflowVideoRequest) ([]gflowMedia, []string, error) {
	if r.StartFrame != "" || r.EndFrame != "" {
		return nil, nil, failure("invalid_request", "reference frames require the gflow CLI transport", nil)
	}
	if err := p.verify(ctx, r.Provider); err != nil {
		return nil, nil, err
	}
	var job struct{ ID, Status string }
	if err := p.json(ctx, "videos", map[string]any{"model": r.Model, "prompt": r.Prompt, "duration": r.Duration, "resolution": r.Resolution, "aspect": r.AspectRatio}, &job); err != nil {
		return nil, nil, err
	}
	if !validGFlowID(job.ID) {
		return nil, nil, failure("provider_response_invalid", "invalid gflow video ID", nil)
	}
	id := job.ID
	route := "videos/" + id
	for job.Status == "queued" || job.Status == "in_progress" {
		select {
		case <-ctx.Done():
			return nil, nil, failure("command_timeout", "gflow video timed out; no retry was attempted", nil)
		case <-time.After(2 * time.Second):
		}
		job.Status = ""
		if err := p.json(ctx, route, nil, &job); err != nil {
			return nil, nil, err
		}
	}
	if job.Status != "completed" {
		return nil, nil, failure("command_failed", "gflow video did not complete", nil)
	}
	asset, err := p.download(ctx, route+"/content", id, stage, "video", 0)
	if err != nil {
		return nil, nil, err
	}
	return []gflowMedia{asset}, nil, nil
}
