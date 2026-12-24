package toolbox

// Inner schemas for the record inputs an agent passes inline. These used to
// be a bare {"type": "object"}, so the only way to learn the shape was to
// fail a call and read the error. Each schema now carries the fields the
// tool reads, the fields the full record may carry, and a minimal example
// that the tool accepts as-is.
//
// The records themselves are specified in schemas/artifacts/; these are the
// working subsets, open to the record's other fields (no
// additionalProperties: false), because the parsers ignore fields they do
// not read and a full record must never be refused for carrying them.

// scriptRecordSchema is script_check's inline script.
func scriptRecordSchema() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "A script record (schemas/artifacts/script.schema.json), inline. Only sections is required here; total_duration_seconds sets the target when duration_seconds is not given. A section's text is its narration in full; lines, when present, split it for the voice tool. Other record fields (voice_performance, delivery cues, ...) are accepted and ignored by this check.",
		"required":    []string{"sections"},
		"properties": map[string]any{
			"version":                map[string]any{"type": "string", "const": "1.0"},
			"title":                  stringSchema(),
			"total_duration_seconds": map[string]any{"type": "number", "minimum": 1, "description": "Target running time; sets the word count."},
			"structure":              map[string]any{"type": "string", "description": "Structure id from pipeline_describe, such as hook-build-payoff."},
			"sections": map[string]any{
				"type": "array", "minItems": 1,
				"description": "The sections in order, each mapped to one beat of the structure.",
				"items": map[string]any{
					"type":     "object",
					"required": []string{"id", "text"},
					"properties": map[string]any{
						"id":            map[string]any{"type": "string", "minLength": 1},
						"label":         stringSchema(),
						"beat":          map[string]any{"type": "string", "description": "Id of the structure beat this section plays; matched against structure.beats."},
						"text":          map[string]any{"type": "string", "description": "The section's narration in full; empty for a beat with no narration."},
						"start_seconds": map[string]any{"type": "number", "minimum": 0},
						"end_seconds":   map[string]any{"type": "number", "minimum": 0},
						"lines":         narrationLinesSchema(),
					},
				},
			},
		},
		"examples": []any{map[string]any{
			"version": "1.0", "title": "Why the sky is blue", "total_duration_seconds": 30,
			"sections": []any{
				map[string]any{"id": "hook", "beat": "hook", "text": "The sky is not blue. Your eyes are being fooled.", "start_seconds": 0, "end_seconds": 5},
				map[string]any{"id": "build", "beat": "build", "text": "Sunlight looks white, but it is every colour mixed together. Air scatters the short blue waves far more than the rest, so blue reaches your eyes from every direction.", "start_seconds": 5, "end_seconds": 30},
			},
		}},
	}
}

// scenePlanRecordSchema is plan_check's inline scene plan.
func scenePlanRecordSchema() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "A scene_plan record (schemas/artifacts/scene_plan.schema.json), inline. Every scene needs start_seconds and end_seconds: the timeline is checked for gaps, overlaps and where it ends. Other record fields (shot language, five aspects, ...) are accepted and ignored by this check.",
		"required":    []string{"scenes"},
		"properties": map[string]any{
			"version":        map[string]any{"type": "string", "const": "1.0"},
			"style_playbook": stringSchema(),
			"scenes": map[string]any{
				"type": "array", "minItems": 1,
				"description": "The scenes in order; the first starts at 0 and the last ends at the full duration.",
				"items": map[string]any{
					"type":     "object",
					"required": []string{"id", "type", "start_seconds", "end_seconds"},
					"properties": map[string]any{
						"id":                map[string]any{"type": "string", "minLength": 1},
						"type":              map[string]any{"type": "string", "description": "The scene's render form: an Explainer scene type (text_card, hero_title, stat_card, bar_chart, ...) or a general kind (animation, diagram, broll, image, video, talking_head, ...). Text and still types count against motion_share."},
						"description":       map[string]any{"type": "string", "description": "What is on screen."},
						"start_seconds":     map[string]any{"type": "number", "minimum": 0},
						"end_seconds":       map[string]any{"type": "number", "minimum": 0},
						"lines":             map[string]any{"type": "array", "items": map[string]any{"type": "string", "minLength": 1}, "description": "Ids of the script's narration lines the scene covers, in order."},
						"script_section_id": stringSchema(),
						"movement":          map[string]any{"type": "string", "description": "How the picture moves (zoom-in, pan-left, ken-burns, static, ...)."},
						"transition_in":     stringSchema(),
						"transition_out":    stringSchema(),
						"required_assets": map[string]any{
							"type":        "array",
							"description": "Every asset the scene needs; plan_check reports capabilities with no configured provider.",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"type", "description", "source"},
								"properties": map[string]any{
									"type":        map[string]any{"type": "string", "description": "image, video, narration, music, sfx, ..."},
									"description": stringSchema(),
									"source":      enumSchema("generate", "source", "provided", "record", "render"),
									"tool":        map[string]any{"type": "string", "description": "The tool planned to make or fetch it."},
									"paid":        map[string]any{"type": "boolean", "description": "True when the planned tool may charge."},
								},
							},
						},
					},
				},
			},
		},
		"examples": []any{map[string]any{
			"version": "1.0",
			"scenes": []any{
				map[string]any{"id": "s1", "type": "hero_title", "description": "Title over a blue gradient", "start_seconds": 0, "end_seconds": 5, "lines": []any{"l1"}},
				map[string]any{"id": "s2", "type": "diagram", "description": "Sunlight splitting into colours, blue scattering", "start_seconds": 5, "end_seconds": 30, "lines": []any{"l2"}},
			},
		}},
	}
}

// structureBeatsSchema is script_check's structure input: the chosen
// pipeline structure's beats and each beat's share of the duration.
func structureBeatsSchema() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "The pipeline structure's beats (from pipeline_describe), so each section's share of the words can be checked against its beat's share. A section matches a beat by its beat field, else by its id.",
		"required":    []string{"beats"},
		"properties": map[string]any{
			"beats": map[string]any{
				"type": "array", "minItems": 1,
				"items": map[string]any{
					"type":     "object",
					"required": []string{"id", "share"},
					"properties": map[string]any{
						"id":    map[string]any{"type": "string", "minLength": 1},
						"share": map[string]any{"type": "number", "minimum": 0, "maximum": 1, "description": "The beat's share of the whole, as a fraction (0.15, not 15)."},
					},
				},
			},
		},
		"examples": []any{map[string]any{
			"beats": []any{
				map[string]any{"id": "hook", "share": 0.15},
				map[string]any{"id": "build", "share": 0.7},
				map[string]any{"id": "payoff", "share": 0.15},
			},
		}},
	}
}
