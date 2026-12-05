package toolbox

import (
	"context"
	"errors"
	"strings"

	"github.com/kayiik/facet/internal/recipes"
)

type recipeSearchRequest struct {
	Query    string   `json:"query"`
	Contract string   `json:"contract"`
	Tags     []string `json:"tags"`
	Limit    int      `json:"limit"`
}

type recipeDescribeRequest struct {
	ID string `json:"id"`
}

type recipeInstallRequest struct {
	Pack    string `json:"pack"`
	Version string `json:"version"`
}

// recipeClient reads the registry the caller configured
// (FACET_RECIPES_REGISTRY_URL), else the kayiik/facet-recipes index.
func recipeClient() *recipes.Client {
	return &recipes.Client{Version: productVersion}
}

func doRecipeSearchContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r recipeSearchRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	contract := recipes.Contract(strings.TrimSpace(r.Contract))
	if contract != "" {
		valid := false
		for _, c := range recipes.Contracts() {
			if c == contract {
				valid = true
			}
		}
		if !valid {
			return nil, nil, failure("invalid_request", "contract must be one of remotion, hyperframes, canvas-frame", nil)
		}
	}
	if op == "estimate" {
		return estimateResult([]string{"recipe_search"}), nil, nil
	}
	found, err := recipeClient().Search(ctx, recipes.SearchOptions{
		Query: r.Query, Contract: contract, Tags: r.Tags, Limit: r.Limit,
	})
	if err != nil {
		return nil, nil, recipeFailure(err)
	}
	list := make([]any, 0, len(found))
	for _, s := range found {
		list = append(list, recipeSummaryResult(s))
	}
	return map[string]any{
		"query": r.Query, "count": len(found), "recipes": list,
	}, nil, nil
}

func doRecipeDescribeContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r recipeDescribeRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.ID) == "" {
		return nil, nil, failure("invalid_request", "id is required", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"recipe_describe"}), nil, nil
	}
	d, err := recipeClient().Describe(ctx, r.ID)
	if err != nil {
		return nil, nil, recipeFailure(err)
	}
	return recipeDetailResult(d), nil, nil
}

func doRecipeInstallContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r recipeInstallRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(r.Pack) == "" {
		return nil, nil, failure("invalid_request", "pack is required", nil)
	}
	if op == "estimate" {
		return estimateResult([]string{"recipe_install"}), nil, nil
	}
	res, err := recipeClient().Install(ctx, r.Pack, recipes.InstallOptions{Version: strings.TrimSpace(r.Version)})
	if err != nil {
		return nil, nil, recipeFailure(err)
	}
	list := make([]string, 0, len(res.Recipes))
	list = append(list, res.Recipes...)
	return map[string]any{
		"pack": res.Pack, "version": res.Version, "installed": res.Installed,
		"already_installed": res.AlreadyInstalled, "dir": res.Dir,
		"recipes": list, "sha256": res.SHA256,
	}, nil, nil
}

// recipeFailure maps a registry error onto a tool error code. A missing pack
// is not_found; a checksum mismatch is a failed command, never a retryable
// provider fault — the same bytes would fail again.
func recipeFailure(err error) error {
	var notFound *recipes.PackNotFound
	if errors.As(err, &notFound) {
		return failure("not_found", err.Error(), nil)
	}
	if errors.Is(err, recipes.ErrChecksumMismatch) {
		return failure("command_failed", err.Error(), nil)
	}
	if strings.Contains(err.Error(), "Node.js is missing") {
		return failure("dependency_missing", err.Error(), nil)
	}
	return failure("command_failed", err.Error(), nil)
}

func recipeSummaryResult(s recipes.Summary) map[string]any {
	tags := make([]string, 0, len(s.Tags))
	tags = append(tags, s.Tags...)
	shapes := make([]string, 0, len(s.Shapes))
	shapes = append(shapes, s.Shapes...)
	return map[string]any{
		"id": s.ID, "pack": s.Pack, "version": s.Version, "title": s.Title,
		"summary": s.Summary, "contract": string(s.Contract), "tags": tags,
		"shapes": shapes, "default_fps": s.DefaultFPS, "license": s.License,
		"preview": recipePreviewResult(s.Preview),
	}
}

func recipePreviewResult(p recipes.Preview) map[string]any {
	return map[string]any{
		"kind": p.Kind, "url": p.URL, "width": p.Width, "height": p.Height,
	}
}

func recipeDetailResult(d *recipes.Detail) map[string]any {
	out := map[string]any{
		"kind": d.Kind, "pack": d.Pack.ID, "version": d.Pack.Version,
		"title": d.Pack.Title, "summary": d.Pack.Summary, "license": d.Pack.License,
		"archive_url": d.Pack.ArchiveURL, "sha256": d.Pack.SHA256,
		"size_bytes": d.Pack.SizeBytes, "installed": d.Installed,
		"install_dir": d.InstallDir,
	}
	if d.Kind == "pack" {
		list := make([]any, 0, len(d.Recipes))
		for _, s := range d.Recipes {
			list = append(list, recipeSummaryResult(s))
		}
		out["recipes"] = list
		return out
	}
	r := d.Recipe
	tags := make([]string, 0, len(r.Tags))
	tags = append(tags, r.Tags...)
	shapes := make([]string, 0, len(r.Shapes))
	shapes = append(shapes, r.Shapes...)
	deps := map[string]any{}
	for k, v := range r.Deps {
		deps[k] = v
	}
	props := map[string]any{}
	for k, v := range r.PropsSchema {
		props[k] = v
	}
	out["id"] = r.ID
	out["title"] = r.Title
	out["summary"] = r.Summary
	out["contract"] = string(r.Contract)
	out["entry"] = r.Entry
	out["tags"] = tags
	out["shapes"] = shapes
	out["default_fps"] = r.DefaultFPS
	out["deps"] = deps
	out["props_schema"] = props
	out["preview"] = recipePreviewResult(r.Preview)
	out["attribution"] = r.Attribution
	return out
}
