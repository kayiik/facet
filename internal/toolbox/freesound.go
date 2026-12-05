package toolbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type soundCredit struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Author  string `json:"author"`
	License string `json:"license"`
	Source  string `json:"source_url"`
	Preview string `json:"preview_url"`
}

func allowedSoundLicense(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host != "creativecommons.org" || u.User != nil {
		return false
	}
	switch strings.TrimSuffix(u.Path, "/") {
	case "/publicdomain/zero/1.0", "/licenses/by/3.0", "/licenses/by/4.0":
		return true
	}
	return false
}

// Previews have a public download endpoint. The API token goes only to search.
func getSound(ctx context.Context, address, token string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, failure("provider_response_invalid", "invalid Freesound URL", nil)
	}
	if token != "" {
		req.Header.Set("Authorization", "Token "+token)
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, failure("provider_failed", "Freesound request failed", nil)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, failure("provider_failed", fmt.Sprintf("Freesound returned HTTP %d", resp.StatusCode), nil)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || len(data) == 0 || int64(len(data)) > max {
		return nil, failure("provider_response_invalid", "empty, incomplete or oversized Freesound response", nil)
	}
	return data, nil
}

func sfxSearch(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r struct {
		Query  string `json:"query"`
		Limit  int    `json:"limit,omitempty"`
		Output string `json:"output_path,omitempty"`
	}
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if r.Limit == 0 {
		r.Limit = 5
	}
	if strings.TrimSpace(r.Query) == "" || r.Limit < 1 || r.Limit > 25 || (r.Output != "" && !strings.EqualFold(filepath.Ext(r.Output), ".mp3")) {
		return nil, nil, failure("invalid_request", "provide a query, a limit of 1–25 and an optional .mp3 output_path", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"search licensed Freesound previews"}), nil, nil
	}
	token := os.Getenv("FREESOUND_API_KEY")
	if token == "" {
		return nil, nil, failure("dependency_missing", "set FREESOUND_API_KEY to search Freesound", nil)
	}
	q := url.Values{"query": {r.Query}, "filter": {`license:("Creative Commons 0" OR "Attribution")`}, "fields": {"id,name,username,license,url,previews"}, "page_size": {fmt.Sprint(r.Limit)}}
	raw, err := getSound(ctx, "https://freesound.org/apiv2/search/?"+q.Encode(), token, 1<<20)
	if err != nil {
		return nil, nil, err
	}
	var listing struct {
		Results []struct {
			ID                           int
			Name, Username, License, URL string
			Previews                     map[string]string
		}
	}
	if json.Unmarshal(raw, &listing) != nil || listing.Results == nil {
		return nil, nil, failure("provider_response_invalid", "invalid Freesound search response", nil)
	}
	sounds := []soundCredit{}
	for _, item := range listing.Results {
		if !allowedSoundLicense(item.License) || item.ID <= 0 || item.Username == "" || item.Name == "" || item.URL == "" {
			continue
		}
		preview := item.Previews["preview-hq-mp3"]
		u, err := url.Parse(preview)
		if err != nil || u.Scheme != "https" || u.Host != "cdn.freesound.org" || u.User != nil {
			continue
		}
		sounds = append(sounds, soundCredit{item.ID, item.Name, item.Username, item.License, item.URL, preview})
		if len(sounds) == r.Limit {
			break
		}
	}
	result := map[string]any{"sounds": sounds}
	if r.Output == "" {
		return result, nil, nil
	}
	if len(sounds) == 0 {
		return nil, nil, failure("no_results", "no eligible Freesound preview found", nil)
	}
	paths := []string{r.Output, r.Output + ".attribution.json"}
	_, _, err = publishMediaFiles(paths, func(stage []string) error {
		audio, err := getSound(ctx, sounds[0].Preview, "", 32<<20)
		if err != nil {
			return err
		}
		if !(len(audio) >= 3 && string(audio[:3]) == "ID3" || len(audio) >= 2 && audio[0] == 0xff && audio[1]&0xe0 == 0xe0) {
			return failure("provider_response_invalid", "Freesound preview is not MP3 audio", nil)
		}
		if err := os.WriteFile(stage[0], audio, 0600); err != nil {
			return err
		}
		credit, err := json.MarshalIndent(sounds[0], "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(stage[1], append(credit, '\n'), 0600)
	})
	if err != nil {
		return nil, nil, err
	}
	result["files"] = paths
	return result, nil, nil
}
