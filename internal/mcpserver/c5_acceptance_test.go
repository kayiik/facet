package mcpserver

import (
	"context"
	"encoding/json"
	"sort"
	"testing"

	"github.com/kayiik/facet/internal/toolbox"
)

// C5 agent acceptance, facet side (v0.1.0 certification): the deterministic
// proof that an agent can discover Facet's tools, tell exactly which ones
// may charge, and price a paid call without running it. No model call, no
// credentials, no network: everything here is pinned from the registry and
// the MCP listing, so a later tool addition or effect change fails loudly
// instead of silently changing what an agent is told.
func TestC5AgentAcceptanceFacetSide(t *testing.T) {
	ctx := context.Background()
	cs := connect(t, Options{Root: t.TempDir()}, nil)

	// 58 tools: one per registry tool (51, including prop_create and
	// prop_inspect from #128, scene3d_inspect from #166,
	// scene3d_contact from #168, scene3d_prepare from #170 and
	// scene3d_replay from #130 and event_compile from #129), plus the
	// read-only planning tools.
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(res.Tools); got != 58 {
		t.Fatalf("MCP lists %d tools, want 58 (%d registry + %d planning)", got, len(toolbox.Names()), len(planningTools))
	}
	seen := map[string]bool{}
	for _, tool := range res.Tools {
		if seen[tool.Name] {
			t.Errorf("%s is listed twice", tool.Name)
		}
		seen[tool.Name] = true
	}
	for _, name := range toolbox.Names() {
		if !seen[name] {
			t.Errorf("registry tool %s is not listed over MCP", name)
		}
	}
	for _, name := range planningTools {
		if !seen[name] {
			t.Errorf("planning tool %s is not listed over MCP", name)
		}
	}

	// The exact may_charge set, as the MCP listing declares it.
	wantMayCharge := []string{
		"elevenlabs_tts", "flux_image", "gflow_audio", "gflow_image",
		"gflow_video", "kling_video", "openai_image", "openai_tts", "sora_video",
	}
	var mayCharge []string
	for _, tool := range res.Tools {
		meta, _ := tool.Meta["facet"].(map[string]any)
		if meta["may_charge"] == true {
			mayCharge = append(mayCharge, tool.Name)
		}
	}
	sort.Strings(mayCharge)
	if len(mayCharge) != len(wantMayCharge) {
		t.Fatalf("may_charge tools over MCP = %v, want %v", mayCharge, wantMayCharge)
	}
	for i, name := range wantMayCharge {
		if mayCharge[i] != name {
			t.Fatalf("may_charge tools over MCP = %v, want %v", mayCharge, wantMayCharge)
		}
	}

	// The same set the toolbox reports: the MCP listing and PaidTools()
	// can never disagree about what may charge.
	paid := toolbox.PaidTools()
	sort.Strings(paid)
	if len(paid) != len(wantMayCharge) {
		t.Fatalf("toolbox.PaidTools() = %v, want %v", paid, wantMayCharge)
	}
	for i, name := range wantMayCharge {
		if paid[i] != name {
			t.Fatalf("toolbox.PaidTools() = %v, want %v", paid, wantMayCharge)
		}
	}

	// A paid tool is estimable without running: no model call, no
	// credential, nothing written, nothing billed. The estimate prices the
	// call from the request alone.
	_, env := call(t, cs, "estimate", map[string]any{
		"tool":      "openai_tts",
		"arguments": map[string]any{"text": "Hello world"},
	})
	if env.Operation != "estimate" || env.Tool != "openai_tts" || !env.OK {
		t.Fatalf("estimate openai_tts: %+v", env)
	}
	var result struct {
		EstimatedCost float64 `json:"estimated_cost"`
	}
	raw, err := json.Marshal(env.Result)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("estimate result: %v\n%s", err, raw)
	}
	if result.EstimatedCost <= 0 {
		t.Errorf("estimate openai_tts priced the call at %v, want a positive cost", result.EstimatedCost)
	}
}
