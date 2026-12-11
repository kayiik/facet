package toolbox

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The standard recipe prop contract (kayiik/facet#100).
//
// Every recipe, whatever its contract (canvas-frame, remotion,
// hyperframes), accepts the same long-form props so a caller can sustain
// a narration-length film from one recipe instead of looping a fixed
// 2-12s template or bypassing canvas_compose:
//
//   - duration (alias durationSeconds): total length in seconds. The
//     animation stretches to it — progress is t/duration — it never
//     loops. An explicit request duration wins over the prop.
//   - title / subtitle (aliases headline / subline): content text the
//     recipe shows in its own style, title baseline at or below 0.14h
//     so it clears the top overlay band (kayiik/facet#89).
//   - beats: ordered content lines sequenced evenly across duration,
//     so a 60s render shows varied content, not one held card.
//   - footer: opt-in footer label. Baked-in footer labels are gone;
//     a footer renders only when the caller asks for one.
//
// Recipe-specific props (palette, inks, seed, steps, ...) stay declared
// in the recipe's props_schema and are validated against it here, in
// dispatch, before any renderer starts. Standard props are always
// allowed, even against an older pack whose schema predates them, so
// existing recipes keep validating and rendering unchanged.
var standardCanvasProps = map[string]map[string]any{
	"duration":        {"type": "number", "exclusiveMinimum": 0.0, "maximum": 3600.0},
	"durationSeconds": {"type": "number", "exclusiveMinimum": 0.0, "maximum": 3600.0},
	"title":           {"type": "string"},
	"subtitle":        {"type": "string"},
	"headline":        {"type": "string"},
	"subline":         {"type": "string"},
	"footer":          {"type": "string"},
	"beats":           {"type": "array", "items": map[string]any{"type": "string"}},
}

// normalizeCanvasProps validates r.Props against the recipe's
// props_schema plus the standard contract, folds the duration/content
// aliases into their canonical props, and resolves the effective render
// duration into r.Duration. It returns non-fatal warnings (unknown
// props, a request duration overriding the prop, an aspect the recipe
// does not declare) alongside any hard validation error.
func normalizeCanvasProps(r *canvasComposeRequest, resolved *canvasRecipe) ([]string, error) {
	if r.Props == nil {
		r.Props = map[string]any{}
	}
	var warnings []string

	// Validate declared + standard props; warn (never fail) on unknown
	// ones so older callers passing extra props keep rendering.
	declared := map[string]map[string]any{}
	if resolved != nil {
		if props, ok := resolved.propsSchema["properties"].(map[string]any); ok {
			for name, raw := range props {
				if schema, ok := raw.(map[string]any); ok {
					declared[name] = schema
				}
			}
		}
	}
	names := make([]string, 0, len(r.Props))
	for name := range r.Props {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := r.Props[name]
		if schema, ok := declared[name]; ok {
			if err := validateCanvasProp(name, value, schema); err != nil {
				return warnings, err
			}
		} else if schema, ok := standardCanvasProps[name]; ok {
			if err := validateCanvasProp(name, value, schema); err != nil {
				return warnings, err
			}
		} else if len(declared) > 0 {
			warnings = append(warnings, fmt.Sprintf("prop %q is not declared in recipe %q props_schema; passing it through", name, resolved.id))
		}
	}

	// Content aliases: headline/subline are the launch-kinetic spellings
	// of title/subtitle. Fill the canonical name when it is absent so
	// every recipe can read one spelling.
	if _, ok := r.Props["title"]; !ok {
		if v, ok := r.Props["headline"]; ok {
			r.Props["title"] = v
		}
	}
	if _, ok := r.Props["subtitle"]; !ok {
		if v, ok := r.Props["subline"]; ok {
			r.Props["subtitle"] = v
		}
	}

	// Duration: request wins, then props.duration, then the
	// durationSeconds alias. The two prop spellings must agree.
	propDuration, hasProp := propNumber(r.Props, "duration")
	aliasDuration, hasAlias := propNumber(r.Props, "durationSeconds")
	if hasProp && hasAlias && math.Abs(propDuration-aliasDuration) > 1e-9 {
		return warnings, failure("invalid_request", fmt.Sprintf("props.duration (%v) and props.durationSeconds (%v) disagree; pass one", propDuration, aliasDuration), nil)
	}
	if !hasProp && hasAlias {
		propDuration, hasProp = aliasDuration, true
	}
	if r.Duration < 0 || math.IsNaN(r.Duration) || math.IsInf(r.Duration, 0) || r.Duration > 3600 {
		return warnings, failure("invalid_request", fmt.Sprintf("duration must be in (0, 3600], got %v", r.Duration), nil)
	}
	if r.Duration == 0 && hasProp {
		r.Duration = propDuration
	} else if r.Duration > 0 && hasProp && math.Abs(r.Duration-propDuration) > 1e-9 {
		warnings = append(warnings, fmt.Sprintf("request duration %vs overrides props.duration %vs", r.Duration, propDuration))
	}
	if r.Duration > 0 {
		// Both spellings ride in props so canvas-frame (duration),
		// remotion (durationSeconds) and hyperframes recipes all read
		// the same effective length the dispatcher renders.
		r.Props["duration"] = r.Duration
		r.Props["durationSeconds"] = r.Duration
	}

	if warning := canvasAspectWarning(resolved, r.Width, r.Height); warning != "" {
		warnings = append(warnings, warning)
	}
	return warnings, nil
}

func propNumber(props map[string]any, name string) (float64, bool) {
	v, ok := props[name].(float64)
	return v, ok
}

// validateCanvasProp checks one prop value against the JSON-Schema
// subset recipe manifests actually use: type, enum, numeric bounds and
// array item type.
func validateCanvasProp(name string, value any, schema map[string]any) error {
	invalid := func(format string, args ...any) error {
		return failure("invalid_request", fmt.Sprintf("prop %q: %s", name, fmt.Sprintf(format, args...)), map[string]any{"prop": name})
	}
	if enum, ok := schema["enum"].([]any); ok {
		matched := false
		for _, candidate := range enum {
			if fmt.Sprintf("%v", candidate) == fmt.Sprintf("%v", value) {
				matched = true
				break
			}
		}
		if !matched {
			allowed := make([]string, 0, len(enum))
			for _, candidate := range enum {
				allowed = append(allowed, fmt.Sprintf("%v", candidate))
			}
			return invalid("value %v is not one of %s", value, strings.Join(allowed, ", "))
		}
	}
	switch schema["type"] {
	case "string":
		if _, ok := value.(string); !ok {
			return invalid("must be a string, got %T", value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return invalid("must be a boolean, got %T", value)
		}
	case "number", "integer":
		n, ok := value.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return invalid("must be a finite number, got %v", value)
		}
		if schema["type"] == "integer" && n != math.Trunc(n) {
			return invalid("must be an integer, got %v", n)
		}
		if bound, ok := schema["minimum"].(float64); ok && n < bound {
			return invalid("must be >= %v, got %v", bound, n)
		}
		if bound, ok := schema["exclusiveMinimum"].(float64); ok && n <= bound {
			return invalid("must be > %v, got %v", bound, n)
		}
		if bound, ok := schema["maximum"].(float64); ok && n > bound {
			return invalid("must be <= %v, got %v", bound, n)
		}
		if bound, ok := schema["exclusiveMaximum"].(float64); ok && n >= bound {
			return invalid("must be < %v, got %v", bound, n)
		}
	case "array":
		items, ok := value.([]any)
		if !ok {
			return invalid("must be an array, got %T", value)
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, item := range items {
				if err := validateCanvasProp(fmt.Sprintf("%s[%d]", name, i), item, itemSchema); err != nil {
					return err
				}
			}
		}
	case "object":
		if _, ok := value.(map[string]any); !ok {
			return invalid("must be an object, got %T", value)
		}
	}
	return nil
}

// canvasAspectWarning names the stretch when a recipe is rendered at an
// aspect it does not declare — a 9:16 editorial recipe rendered 16:9
// lays out stretched, which used to pass silently (facet#100).
func canvasAspectWarning(resolved *canvasRecipe, width, height int) string {
	if resolved == nil || len(resolved.shapes) == 0 || width <= 0 || height <= 0 {
		return ""
	}
	actual := float64(width) / float64(height)
	for _, shape := range resolved.shapes {
		parts := strings.Split(shape, ":")
		if len(parts) != 2 {
			continue
		}
		w, errW := strconv.ParseFloat(parts[0], 64)
		h, errH := strconv.ParseFloat(parts[1], 64)
		if errW != nil || errH != nil || h == 0 {
			continue
		}
		if math.Abs(actual-w/h) < 0.02 {
			return ""
		}
	}
	return fmt.Sprintf("recipe %q declares shapes %s but is being rendered %dx%d; its layout will stretch — render at a declared shape or expect stretched layout", resolved.id, strings.Join(resolved.shapes, ", "), width, height)
}

var (
	hyperframesDurationAttr = regexp.MustCompile(`data-duration="[^"]*"`)
	hyperframesWidthAttr    = regexp.MustCompile(`data-width="[^"]*"`)
	hyperframesHeightAttr   = regexp.MustCompile(`data-height="[^"]*"`)
	hyperframesBodyTag      = regexp.MustCompile(`(?i)<body[^>]*>`)
)

// injectHyperframesProps stages the standard prop contract into a
// hyperframes composition: window.__facetProps is set before the
// composition's own script builds its timeline, and the root
// data-duration/width/height follow the request, so duration stretches
// the timeline instead of the composition's baked length winning.
// Without this, hyperframes recipes silently ignored every prop.
func injectHyperframesProps(html string, props map[string]any, duration float64, width, height int) string {
	if duration > 0 {
		html = hyperframesDurationAttr.ReplaceAllString(html, `data-duration="`+strconv.FormatFloat(duration, 'f', -1, 64)+`"`)
	}
	if width > 0 {
		html = hyperframesWidthAttr.ReplaceAllString(html, `data-width="`+strconv.Itoa(width)+`"`)
	}
	if height > 0 {
		html = hyperframesHeightAttr.ReplaceAllString(html, `data-height="`+strconv.Itoa(height)+`"`)
	}
	if len(props) == 0 {
		return html
	}
	data, err := json.Marshal(props)
	if err != nil {
		return html
	}
	// A prop string must never break out of the injected script tag.
	encoded := strings.ReplaceAll(string(data), "</", `<\/`)
	script := "<script>window.__facetProps = " + encoded + ";</script>"
	if loc := hyperframesBodyTag.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + script + html[loc[1]:]
	}
	return script + html
}
