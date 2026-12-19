package toolbox

// fieldAliases records, per tool, the legacy field names its decoder
// accepts in place of a canonical schema field: alias -> canonical
// field. These names are deliberately absent from the declared
// schemas — the schema is the contract new callers should use — but
// the decoders still honor them for compatibility, so any boundary
// that classifies or canonicalizes request fields must know them.
// Without this list, a caller can name a destination the boundary
// never sees: edge_tts accepted "output" (and, through the decoder's
// case-insensitive matching, "Output"/"OUTPUT"/...) while the MCP
// boundary only classified the schema's "output_path" (PR #171).
//
// Keep the list complete and exact: a decoder that accepts a
// non-schema field without an entry here reopens that hole, and an
// entry naming a field the decoder does not accept, or one the
// schema does declare, is drift. TestFieldAliasesMatchDecoders pins
// both directions.
var fieldAliases = map[string]map[string]string{
	"edge_tts":       {"output": "output_path"},
	"audio_probe":    {"input": "input_path"},
	"scene_detect":   {"input": "input_path"},
	"silence_cutter": {"input": "input_path"},
	"visual_qa":      {"input": "input_path"},
}

// FieldAliases returns the legacy decoder aliases for a tool:
// alias name -> the canonical schema field it stands in for.
func FieldAliases(tool string) map[string]string {
	aliases, ok := fieldAliases[canonicalToolName(tool)]
	if !ok {
		return nil
	}
	out := make(map[string]string, len(aliases))
	for alias, canonical := range aliases {
		out[alias] = canonical
	}
	return out
}
