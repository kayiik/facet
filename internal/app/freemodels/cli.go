package freemodels

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"time"
)

// CLI is `facet-app models`: detect free models at an llmgw-extension or
// gateway endpoint, and optionally test-call one free model.
//
//	facet-app models [--endpoint http://127.0.0.1:18888] [--test MODEL]
//
// Exit 0 when a catalog answered (and the test, if asked, answered);
// exit 1 with the honest kind (rate_limited, refused_not_free, ...) else.
func CLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	fs.SetOutput(stderr)
	endpoint := fs.String("endpoint", "http://127.0.0.1:18888",
		"llmgw-extension or OpenAI-compatible gateway endpoint to probe")
	test := fs.String("test", "", "make one free-lane test call to this model (must be marked free)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "Models error: unexpected arguments; see facet-app models --help")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := Client{}
	cat, err := client.Detect(ctx, *endpoint)
	if err != nil {
		fmt.Fprintln(stderr, "Models error:", err)
		return 1
	}
	out := map[string]any{"catalog": cat}
	code := 0
	if *test != "" {
		res := client.Test(ctx, cat, *test)
		out["test"] = res
		if !res.OK {
			code = 1
		}
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return code
}
