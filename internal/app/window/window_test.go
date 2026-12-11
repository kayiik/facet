package window

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kayiik/facet/internal/app/journeys"
	"github.com/kayiik/facet/internal/app/kernel"
	"github.com/kayiik/facet/internal/app/toolkit"
)

type fakeKernel struct {
	mu       sync.Mutex
	sent     []string
	cancels  []string
	answers  []string
	approval string
}

func (k *fakeKernel) Start(context.Context) error { return nil }
func (k *fakeKernel) Stop(context.Context) error  { return nil }
func (k *fakeKernel) Events() <-chan kernel.Event { return nil }
func (k *fakeKernel) Send(_ context.Context, session, text string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sent = append(k.sent, session+":"+text)
	return nil
}
func (k *fakeKernel) Cancel(_ context.Context, session string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cancels = append(k.cancels, session)
	return nil
}
func (k *fakeKernel) Answer(id string, approve bool, _ string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if id != k.approval {
		return kernel.ErrUnknownApproval
	}
	if approve {
		k.answers = append(k.answers, id+":yes")
	} else {
		k.answers = append(k.answers, id+":no")
	}
	return nil
}

type fakeHost struct {
	k     *fakeKernel
	model string
	set   []Model
}

func (h *fakeHost) Kernel() kernel.Kernel {
	if h.k == nil {
		return nil
	}
	return h.k
}
func (h *fakeHost) Model() string { return h.model }
func (h *fakeHost) SetModel(_ context.Context, m Model) error {
	h.set = append(h.set, m)
	h.model = "app/" + m.ID
	return nil
}

const testToken = "test-token"

func start(t *testing.T, host *fakeHost) (*Server, string) {
	t.Helper()
	tk := &toolkit.Runner{Exec: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return []byte(`{"ok":true,"result":{"tools":[{"name":"media_probe"},{"name":"sora_video","may_charge":true,"network":true,"external_write":true}]}}`), nil
	}}
	s := New(host, tk, testToken)
	addr, err := s.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Serve(ctx)
	return s, "http://" + addr
}

func call(t *testing.T, method, url string, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func authed(extra ...string) map[string]string {
	h := map[string]string{"X-Facet-Token": testToken, "Content-Type": "application/json"}
	for i := 0; i+1 < len(extra); i += 2 {
		h[extra[i]] = extra[i+1]
	}
	return h
}

func TestTheWindowAnswersOnlyItsOwnPage(t *testing.T) {
	host := &fakeHost{k: &fakeKernel{}}
	_, base := start(t, host)
	if code, _ := call(t, "GET", base+"/api/state", "", nil); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	if code, _ := call(t, "GET", base+"/api/state", "", map[string]string{"X-Facet-Token": "guess"}); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code, _ := call(t, "GET", base+"/api/state", "", authed("Host", "evil.example:80")); code != http.StatusMisdirectedRequest {
		t.Errorf("foreign Host (DNS rebinding): %d", code)
	}
	if code, _ := call(t, "POST", base+"/api/send", `{"text":"hi"}`, authed("Origin", "https://evil.example")); code != http.StatusForbidden {
		t.Errorf("cross-origin POST: %d", code)
	}
	if len(host.k.sent) != 0 {
		t.Errorf("a refused request reached the kernel: %v", host.k.sent)
	}
	resp, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), "<title>Facet</title>") || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Errorf("page: %d %q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
	}
}

func TestPersonActionsReachTheKernel(t *testing.T) {
	k := &fakeKernel{approval: "a1"}
	host := &fakeHost{k: k}
	s, base := start(t, host)
	if code, _ := call(t, "POST", base+"/api/send", `{"text":"Make a video"}`, authed()); code != http.StatusAccepted {
		t.Errorf("send: %d", code)
	}
	for _, text := range []string{"/approve abc123", "!stop", "   "} {
		body, _ := json.Marshal(map[string]string{"text": text})
		if code, _ := call(t, "POST", base+"/api/send", string(body), authed()); code != http.StatusBadRequest {
			t.Errorf("send %q: %d, want 400", text, code)
		}
	}
	if code, _ := call(t, "POST", base+"/api/send", `{"session":"a/b","text":"x"}`, authed()); code != http.StatusBadRequest {
		t.Errorf("bad session: %d", code)
	}
	if code, _ := call(t, "POST", base+"/api/stop", `{}`, authed()); code != http.StatusAccepted {
		t.Errorf("stop: %d", code)
	}
	if code, _ := call(t, "POST", base+"/api/answer", `{"id":"a1","approve":true}`, authed()); code != http.StatusOK {
		t.Errorf("answer: %d", code)
	}
	if code, _ := call(t, "POST", base+"/api/answer", `{"id":"nope","approve":true}`, authed()); code != http.StatusNotFound {
		t.Errorf("unknown approval: %d", code)
	}
	if strings.Join(k.sent, ",") != "main:Make a video" || strings.Join(k.cancels, ",") != "main" || strings.Join(k.answers, ",") != "a1:yes" {
		t.Errorf("kernel saw sent=%v cancels=%v answers=%v", k.sent, k.cancels, k.answers)
	}
	s.mu.Lock()
	last := s.history[len(s.history)-1]
	s.mu.Unlock()
	if last.Kind != EventUserMessage || last.Text != "Make a video" {
		t.Errorf("the person's message is not kept: %+v", last)
	}

	host.k = nil
	if code, _ := call(t, "POST", base+"/api/send", `{"text":"x"}`, authed()); code != http.StatusServiceUnavailable {
		t.Errorf("send without a kernel: %d", code)
	}
}

func TestModelSetup(t *testing.T) {
	host := &fakeHost{k: &fakeKernel{}}
	_, base := start(t, host)
	for _, body := range []string{`{"endpoint":"http://api.example/v1","model":"m"}`, `{"endpoint":"https://api.example/v1","model":""}`, `not json`} {
		if code, _ := call(t, "POST", base+"/api/model", body, authed()); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, code)
		}
	}
	code, out := call(t, "POST", base+"/api/model", `{"endpoint":" https://api.example/v1 ","model":"gpt-x","api_key":"k"}`, authed())
	if code != http.StatusOK || out["model"] != "app/gpt-x" || len(host.set) != 1 || host.set[0].Endpoint != "https://api.example/v1" || host.set[0].APIKey != "k" {
		t.Errorf("setup: %d %v %+v", code, out, host.set)
	}
	if code, _ := call(t, "POST", base+"/api/model", `{"endpoint":"http://127.0.0.1:11434/v1","model":"llama"}`, authed()); code != http.StatusOK {
		t.Errorf("a local endpoint was refused: %d", code)
	}
	code, out = call(t, "GET", base+"/api/tools", "", authed())
	tools, _ := out["tools"].([]any)
	if code != http.StatusOK || len(tools) != 2 {
		t.Fatalf("tools: %d %v", code, out)
	}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		if (tool["name"] == "sora_video") == (tool["direct"] == true) {
			t.Errorf("%v", tool)
		}
	}
}

func TestEventsReplayThenStream(t *testing.T) {
	host := &fakeHost{k: &fakeKernel{}}
	s, base := start(t, host)
	s.Publish(kernel.Event{Kind: kernel.EventStatus, Status: "ready"})
	s.Publish(kernel.Event{Kind: kernel.EventApprovalRequest, Approval: &kernel.Approval{ID: "a1", Tool: kernel.Tool{Name: "mcp_facet_sora_video", Facet: "sora_video", Paid: true}}})

	_, state := call(t, "GET", base+"/api/state", "", authed())
	if state["status"] != "ready" || len(state["pending"].([]any)) != 1 {
		t.Errorf("state = %v", state)
	}
	req, _ := http.NewRequest("GET", base+"/api/events?t="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 16)
	go func() {
		r := bufio.NewReader(resp.Body)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				close(lines)
				return
			}
			if strings.HasPrefix(line, "data: ") {
				lines <- strings.TrimSpace(strings.TrimPrefix(line, "data: "))
			}
		}
	}()
	next := func() kernel.Event {
		select {
		case line := <-lines:
			var ev kernel.Event
			json.Unmarshal([]byte(line), &ev)
			return ev
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
			return kernel.Event{}
		}
	}
	if ev := next(); ev.Kind != kernel.EventStatus {
		t.Errorf("replay 1 = %+v", ev)
	}
	if ev := next(); ev.Kind != kernel.EventApprovalRequest || !ev.Approval.Tool.Paid {
		t.Errorf("replay 2 = %+v", ev)
	}
	s.Publish(kernel.Event{Kind: kernel.EventMessage, Text: "live"})
	if ev := next(); ev.Text != "live" {
		t.Errorf("live = %+v", ev)
	}
	s.Publish(kernel.Event{Kind: kernel.EventApprovalResolved, Approval: &kernel.Approval{ID: "a1", Approved: true}})
	next()
	_, state = call(t, "GET", base+"/api/state", "", authed())
	if len(state["pending"].([]any)) != 0 {
		t.Errorf("a resolved approval is still pending: %v", state)
	}
}

// Errors the window shows drop their developer prefix: a wrapped sentinel's
// own text ("not found: ...") never reaches the person (v0.0.3-uat caveat 1).
func TestErrorMessagesDropTheDeveloperPrefix(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("%w: directory does not exist: /x", journeys.ErrNotFound): "Directory does not exist: /x",
		fmt.Errorf("%w: the name is empty", journeys.ErrInvalidRequest):      "The name is empty",
		fmt.Errorf("%w: %s", journeys.ErrNotFound, "clip.mp4"):               "Clip.mp4",
		errors.New("plain already"):                                          "plain already",
	} {
		if got := userMessage(err); got != want {
			t.Errorf("userMessage(%q) = %q, want %q", err.Error(), got, want)
		}
	}
}

// A request without the run's token is refused with the recovery prompt,
// not a bare status (v0.0.3-uat caveat 2).
func TestUnauthorizedAnswersSayHowToRecover(t *testing.T) {
	host := &fakeHost{k: &fakeKernel{}}
	_, base := start(t, host)
	for _, token := range []string{"", "guess"} {
		req, _ := http.NewRequest("GET", base+"/api/state", nil)
		if token != "" {
			req.Header.Set("X-Facet-Token", token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d, want 401", token, resp.StatusCode)
		}
		if !strings.Contains(string(body), "Session token missing") || !strings.Contains(string(body), "facet-app") {
			t.Errorf("token %q: body %q, want the recovery prompt", token, string(body))
		}
	}
}

// A new conversation hands out a fresh session id, and the next send goes
// there (v0.0.3-uat caveat 3).
func TestNewConversationReturnsAFreshSession(t *testing.T) {
	k := &fakeKernel{}
	host := &fakeHost{k: k}
	_, base := start(t, host)
	code, out := call(t, "POST", base+"/api/conversations/new", `{"session":"main"}`, authed())
	if code != http.StatusOK {
		t.Fatalf("new conversation: %d %v", code, out)
	}
	session, _ := out["session"].(string)
	if session == "" || session == "main" || !strings.HasPrefix(session, "main-") {
		t.Fatalf("session = %q, want a fresh id derived from main", session)
	}
	code, out = call(t, "POST", base+"/api/conversations/new", `{"session":"`+session+`"}`, authed())
	if code != http.StatusOK {
		t.Fatalf("second new conversation: %d %v", code, out)
	}
	if again, _ := out["session"].(string); again == session {
		t.Fatalf("second session = %q, want another fresh id", again)
	}
	if code, _ := call(t, "POST", base+"/api/send", `{"session":"`+session+`","text":"hi"}`, authed()); code != http.StatusAccepted {
		t.Fatalf("send on the fresh session: %d", code)
	}
	if len(k.sent) != 1 || !strings.HasPrefix(k.sent[0], session+":hi") {
		t.Fatalf("kernel saw sent=%v, want one send on the fresh session", k.sent)
	}
	if code, _ := call(t, "POST", base+"/api/conversations/new", `{"session":"a/b"}`, authed()); code != http.StatusBadRequest {
		t.Errorf("bad session: %d, want 400", code)
	}
}

// A reconnect replays only the tail of a long history, so reloading a
// conversation that grew past 40 tool calls stays usable (v0.0.3-uat
// caveat 3).
func TestEventsReplayIsCapped(t *testing.T) {
	host := &fakeHost{k: &fakeKernel{}}
	s, base := start(t, host)
	for i := 0; i < replayLimit+50; i++ {
		s.Publish(kernel.Event{Kind: kernel.EventMessage, Text: fmt.Sprintf("n=%d", i)})
	}
	req, _ := http.NewRequest("GET", base+"/api/events?t="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var seen []string
	r := bufio.NewReader(resp.Body)
	deadline := time.Now().Add(5 * time.Second)
	for len(seen) < replayLimit {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d replayed events arrived", len(seen), replayLimit)
		}
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("replay ended after %d events: %v", len(seen), err)
		}
		if strings.HasPrefix(line, "data: ") {
			var ev kernel.Event
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data: "))), &ev); err != nil {
				t.Fatal(err)
			}
			seen = append(seen, ev.Text)
		}
	}
	if seen[0] != "n=50" || seen[len(seen)-1] != fmt.Sprintf("n=%d", replayLimit+49) {
		t.Errorf("replay = %q..%q, want the last %d events", seen[0], seen[len(seen)-1], replayLimit)
	}
}

// --- Director's Review Room (#38) ------------------------------------------

// pinPNG is a 1x1 transparent PNG, base64-encoded, as the window's canvas
// crop arrives.
const pinPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jM1cAAAAASUVORK5CYII="

func TestReviewRoomPinsReachTheKernel(t *testing.T) {
	fx := startProjects(t, fakeToolsList)
	pinBody := `{"ref":"projects/demo/renders/final.mp4","x":0.1,"y":0.2,"w":0.3,"h":0.4,"timestamp_sec":1.5,"frame":45,"aspect":"16:9","note":"Fix the typo.","crop":"data:image/png;base64,` + pinPNG + `"}`

	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/pins", strings.NewReader(pinBody), map[string]string{"Content-Type": "application/json"}); code != http.StatusUnauthorized {
		t.Errorf("pin without a token: %d, want 401", code)
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/pins", strings.NewReader(pinBody), authed("Origin", "https://evil.example")); code != http.StatusForbidden {
		t.Errorf("pin from a foreign origin: %d, want 403", code)
	}
	bad := strings.Replace(pinBody, `"x":0.1`, `"x":2`, 1)
	if code, _, body := do(t, "POST", fx.base+"/api/projects/demo/pins", strings.NewReader(bad), authed()); code != http.StatusBadRequest {
		t.Errorf("pin outside the frame: %d %s, want 400", code, body)
	}
	code, _, body := do(t, "POST", fx.base+"/api/projects/demo/pins", strings.NewReader(pinBody), authed())
	if code != http.StatusCreated {
		t.Fatalf("pin: %d %s, want 201", code, body)
	}
	var saved struct {
		Pin struct {
			ID       string  `json:"id"`
			Artifact string  `json:"artifact"`
			X        float64 `json:"x"`
			Note     string  `json:"note"`
			Crop     string  `json:"crop"`
			URL      string  `json:"url"`
		} `json:"pin"`
		Sent bool `json:"sent_to_kernel"`
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatalf("pin response: %v\n%s", err, body)
	}
	if saved.Pin.ID == "" || saved.Pin.Artifact != "renders/final.mp4" || saved.Pin.X != 0.1 || saved.Pin.Note != "Fix the typo." || !saved.Sent {
		t.Fatalf("pin response = %+v", saved)
	}
	if _, err := os.Stat(filepath.Join(fx.demo, "review", "pins", saved.Pin.ID+".json")); err != nil {
		t.Fatalf("pin record was not saved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.demo, "review", "pins", saved.Pin.ID+".png")); err != nil {
		t.Fatalf("pin crop was not saved: %v", err)
	}
	// The crop serves as project media, under the token.
	code, _, _ = do(t, "GET", fx.base+saved.Pin.URL+"?t="+testToken, nil, nil)
	if code != http.StatusOK {
		t.Errorf("pin crop media: %d, want 200", code)
	}
	code, _, body = do(t, "GET", fx.base+"/api/projects/demo/pins", nil, authed())
	if code != http.StatusOK || !strings.Contains(string(body), saved.Pin.ID) {
		t.Errorf("pin list: %d %s", code, body)
	}
	// The pin message reached the kernel turn: a reconnect replays it as
	// the person's message.
	req, _ := http.NewRequest("GET", fx.base+"/api/events?t="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	found := false
	r := bufio.NewReader(resp.Body)
	deadline := time.Now().Add(5 * time.Second)
	for !found && time.Now().Before(deadline) {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("event stream ended: %v", err)
		}
		if strings.Contains(line, "[review pin "+saved.Pin.ID+"]") && strings.Contains(line, "Fix the typo.") {
			found = true
		}
	}
	if !found {
		t.Error("the pin message was not replayed as the person's message to the kernel")
	}
}

// With no model configured, the kernel cannot have heard the pin: the pin
// is still saved, but sent_to_kernel reports that it was not sent (F-C4-1).
func TestReviewRoomPinWithoutModelReportsNotSent(t *testing.T) {
	fx := startProjectsModel(t, fakeToolsList, "")
	pinBody := `{"ref":"projects/demo/renders/final.mp4","x":0.1,"y":0.2,"w":0.3,"h":0.4,"timestamp_sec":1.5,"frame":45,"aspect":"16:9","note":"Fix the typo.","crop":"data:image/png;base64,` + pinPNG + `"}`
	code, _, body := do(t, "POST", fx.base+"/api/projects/demo/pins", strings.NewReader(pinBody), authed())
	if code != http.StatusCreated {
		t.Fatalf("pin: %d %s, want 201", code, body)
	}
	var saved struct {
		Pin struct {
			ID string `json:"id"`
		} `json:"pin"`
		Sent bool `json:"sent_to_kernel"`
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatalf("pin response: %v\n%s", err, body)
	}
	if saved.Sent {
		t.Errorf("sent_to_kernel = true with no model configured, want false")
	}
	if saved.Pin.ID == "" {
		t.Fatalf("pin response = %+v", saved)
	}
	if _, err := os.Stat(filepath.Join(fx.demo, "review", "pins", saved.Pin.ID+".json")); err != nil {
		t.Fatalf("pin record was not saved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.demo, "review", "pins", saved.Pin.ID+".png")); err != nil {
		t.Fatalf("pin crop was not saved: %v", err)
	}
}

func TestReviewRoomTakesAndWinnerPersist(t *testing.T) {
	fx := startProjects(t, fakeToolsList)
	writeFile(t, filepath.Join(fx.demo, "takes", "take-001.mp4"), "first take")
	writeFile(t, filepath.Join(fx.demo, "takes", "take-002.mp4"), "second take")
	writeFile(t, filepath.Join(fx.demo, "takes", "take-002.json"), `{"recipe":"animated-explainer","props":{"pace":1.2},"qa":{"review_status":"pass"}}`)

	code, _, body := do(t, "GET", fx.base+"/api/projects/demo/takes", nil, authed())
	if code != http.StatusOK {
		t.Fatalf("takes: %d %s", code, body)
	}
	var listed struct {
		Takes []struct {
			ID     string         `json:"id"`
			File   string         `json:"file"`
			URL    string         `json:"url"`
			Recipe string         `json:"recipe"`
			Props  map[string]any `json:"props"`
		} `json:"takes"`
		Winner *struct {
			Take string `json:"take"`
		} `json:"winner"`
	}
	if err := json.Unmarshal(body, &listed); err != nil || len(listed.Takes) != 2 || listed.Takes[1].Recipe != "animated-explainer" || listed.Takes[1].Props["pace"] != 1.2 || listed.Winner != nil {
		t.Fatalf("takes = %+v, %v\n%s", listed, err, body)
	}
	code, _, _ = do(t, "GET", fx.base+listed.Takes[0].URL+"?t="+testToken, nil, nil)
	if code != http.StatusOK {
		t.Errorf("take media: %d, want 200", code)
	}
	code, _, body = do(t, "POST", fx.base+"/api/projects/demo/takes/winner", strings.NewReader(`{"take":"take-002"}`), authed())
	if code != http.StatusOK || !strings.Contains(string(body), `"take":"take-002"`) {
		t.Fatalf("winner: %d %s, want 200 naming take-002", code, body)
	}
	// The winner survives a fresh read of the project, as a reload does.
	code, _, body = do(t, "GET", fx.base+"/api/projects/demo", nil, authed())
	if code != http.StatusOK || !strings.Contains(string(body), `"take":"take-002"`) {
		t.Errorf("project after choosing a winner: %d %s", code, body)
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/takes/winner", strings.NewReader(`{"take":"take-009"}`), authed()); code != http.StatusNotFound {
		t.Errorf("winner for a missing take: %d, want 404", code)
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/takes/winner", strings.NewReader(`{"take":"../take-001"}`), authed()); code != http.StatusBadRequest {
		t.Errorf("winner escaping the project: %d, want 400", code)
	}
}

// trimmerList is the tools list with video_trimmer, the direct tool a slice
// preview runs, added to the fake facet's tools.
var trimmerList = strings.Replace(fakeToolsList, `{"name":"output_review"`,
	`{"name":"video_trimmer","capability":"video trimming","configured":true,"cost":{"currency":"USD","amount":0,"known":true},
  "dependencies":[{"name":"ffmpeg","available":true,"path":"ffmpeg","type":"binary","resolution":"satisfied"}],
  "may_charge":false,"network":false,"external_write":true},
 {"name":"output_review"`, 1)

func TestReviewRoomKnobsAndSlice(t *testing.T) {
	fx := startProjects(t, trimmerList)
	code, _, body := do(t, "GET", fx.base+"/api/projects/demo/knobs", nil, authed())
	if code != http.StatusOK {
		t.Fatalf("knobs: %d %s", code, body)
	}
	var knobs struct {
		Schema map[string]any `json:"schema"`
		Custom bool           `json:"custom"`
		Values map[string]any `json:"values"`
	}
	if err := json.Unmarshal(body, &knobs); err != nil {
		t.Fatalf("knobs: %v\n%s", err, body)
	}
	properties, _ := knobs.Schema["properties"].(map[string]any)
	for _, key := range []string{"pace", "palette", "camera_zoom", "safe_band"} {
		if _, ok := properties[key]; !ok {
			t.Errorf("knob schema has no %s knob", key)
		}
	}
	if knobs.Custom || knobs.Values["pace"] != float64(1) || knobs.Values["palette"] != "warm" {
		t.Errorf("knobs = %+v", knobs)
	}
	code, _, body = do(t, "POST", fx.base+"/api/projects/demo/knobs", strings.NewReader(`{"values":{"pace":1.5}}`), authed())
	if code != http.StatusOK || !strings.Contains(string(body), `"pace":1.5`) {
		t.Fatalf("save knobs: %d %s, want 200 with pace 1.5", code, body)
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/knobs", strings.NewReader(`{"values":{"pace":9}}`), authed()); code != http.StatusBadRequest {
		t.Errorf("knob out of range: %d, want 400", code)
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/knobs", strings.NewReader(`{"values":{"zoom":2}}`), authed()); code != http.StatusBadRequest {
		t.Errorf("unknown knob: %d, want 400", code)
	}

	code, _, body = do(t, "POST", fx.base+"/api/projects/demo/preview-slice", strings.NewReader(`{"ref":"projects/demo/renders/final.mp4","from":0,"to":3}`), authed())
	if code != http.StatusOK {
		t.Fatalf("slice: %d %s, want 200", code, body)
	}
	var sliced struct {
		Slice struct {
			File     string  `json:"file"`
			URL      string  `json:"url"`
			From     float64 `json:"from"`
			To       float64 `json:"to"`
			Duration float64 `json:"duration"`
		} `json:"slice"`
		Envelope struct {
			OK bool `json:"ok"`
		} `json:"envelope"`
	}
	if err := json.Unmarshal(body, &sliced); err != nil || !sliced.Envelope.OK || sliced.Slice.Duration != 3 || sliced.Slice.From != 0 || sliced.Slice.To != 3 {
		t.Fatalf("slice = %+v, %v\n%s", sliced, err, body)
	}
	if _, err := os.Stat(filepath.Join(fx.demo, sliced.Slice.File)); err != nil {
		t.Fatalf("slice file was not written: %v", err)
	}
	if len(fx.facet.runs("video_trimmer")) != 1 {
		t.Errorf("video_trimmer ran %d times, want 1", len(fx.facet.runs("video_trimmer")))
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/preview-slice", strings.NewReader(`{"ref":"projects/demo/renders/final.mp4","from":3,"to":0}`), authed()); code != http.StatusBadRequest {
		t.Errorf("backwards slice: %d, want 400", code)
	}
	if code, _, _ := do(t, "POST", fx.base+"/api/projects/demo/preview-slice", strings.NewReader(`{"ref":"projects/demo/assets/clip.mp4","from":0,"to":3}`), authed()); code != http.StatusOK {
		t.Errorf("slice of an asset clip: %d, want 200 (any video in the project cuts)", code)
	}
}
