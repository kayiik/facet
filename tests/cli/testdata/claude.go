// The external Claude CLI owns its MCP config. Implement only its offline
// "mcp add" contract so the suite can exercise Facet's registration command.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func main() {
	a := os.Args[1:]
	if len(a) != 10 || !slices.Equal(a[:3], []string{"mcp", "add", "--scope"}) ||
		!slices.Equal(a[4:8], []string{"--transport", "stdio", "facet", "--"}) || a[9] != "mcp" {
		panic(fmt.Sprintf("unexpected claude arguments: %q", a))
	}
	var file string
	switch a[3] {
	case "user":
		file = filepath.Join(os.Getenv("HOME"), ".claude.json")
	case "project":
		file = ".mcp.json"
	default:
		panic("unexpected scope: " + a[3])
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(map[string]any{"mcpServers": map[string]any{
		"facet": map[string]any{"type": "stdio", "command": a[8], "args": []string{a[9]}},
	}}); err != nil {
		panic(err)
	}
}
