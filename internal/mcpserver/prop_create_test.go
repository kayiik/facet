package mcpserver

import (
	"path/filepath"
	"testing"
)

// prop_create parity (PR #167 retest): the inline forma program reaches
// the tool byte-for-byte over MCP — it is a program, not a path, and the
// path policy must not rewrite it — while output_path is still confined
// to the root and a file-backed source_path still resolves inside it.
func TestPropCreateProgramIsNotAPathOverMCP(t *testing.T) {
	rec := &recorder{}
	setRunner(t, rec.run)
	dir := t.TempDir()
	cs := connect(t, Options{Root: dir}, nil)
	root, _ := resolveRoot(dir)

	program := "cube = box(1,1,1)\n"
	res, env := call(t, cs, "prop_create", map[string]any{
		"program": program, "output_path": "mcp.glb", "inspect": true,
	})
	if res.IsError {
		t.Fatalf("inline program refused over MCP: %+v", env.Error)
	}
	res, env = call(t, cs, "prop_create", map[string]any{
		"source_path": "cube.forma", "output_path": "file.glb",
	})
	if res.IsError {
		t.Fatalf("file-backed program refused over MCP: %+v", env.Error)
	}
	got := rec.received(t)
	if len(got) != 2 {
		t.Fatalf("tool received %d calls, want 2", len(got))
	}
	if got[0]["program"] != program {
		t.Fatalf("program rewritten by MCP path policy: %q, want %q", got[0]["program"], program)
	}
	if got[0]["output_path"] != filepath.Join(root, "mcp.glb") {
		t.Fatalf("output_path = %v, want confined %v", got[0]["output_path"], filepath.Join(root, "mcp.glb"))
	}
	if got[1]["source_path"] != filepath.Join(root, "cube.forma") {
		t.Fatalf("source_path = %v, want resolved %v", got[1]["source_path"], filepath.Join(root, "cube.forma"))
	}
	if got[1]["output_path"] != filepath.Join(root, "file.glb") {
		t.Fatalf("output_path = %v, want confined %v", got[1]["output_path"], filepath.Join(root, "file.glb"))
	}
}
