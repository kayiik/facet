package mcpserver

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/kayiik/facet/internal/toolbox"
)

// canonicalizeArgKeys rewrites argument keys that case-insensitively match a
// field the tool's decoder accepts to that field's canonical name. It walks
// nested objects and arrays with the request schema, because encoding/json
// matches field names case-insensitively at every level and a boundary that
// only canonicalized top-level keys let a nested spelling bypass every
// literal-key policy (issue #172).
//
// At a schema-described object the accepted names are its declared properties
// plus, at the root, the tool's legacy decoder aliases (toolbox.FieldAliases).
// A case variant is folded to the declared spelling; an alias is then resolved
// to the canonical property it stands in for. Two spellings of one field are
// refused deterministically, naming both keys, before any path policy or tool
// sees them. An alias and its canonical field are accepted when they carry the
// same value and refused when they disagree.
//
// Objects the schema does not describe are still walked so their values reach
// confinement, but their keys are not renamed: inventing a field the tool never
// published would broaden its request surface.
func canonicalizeArgKeys(tool string, args map[string]any) string {
	return canonicalizeObject(toolbox.Parameters(tool), toolbox.FieldAliases(tool), "", args)
}

func canonicalizeObject(schema map[string]any, aliases map[string]string, at string, args map[string]any) string {
	props := schemaProperties(schema)
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		value := args[key]
		name, isAlias, known := foldField(key, props, aliases)
		if known && name != key {
			if _, present := args[name]; present {
				return conflictSpellings(at, name, key)
			}
			args[name] = value
			delete(args, key)
		}
		canonical := key
		if known {
			canonical = name
			if isAlias {
				canonical = aliases[name]
			}
		}
		// Recurse with the canonical field's schema so the next level is
		// classified by what it declares, not by the spelling that arrived.
		child, _ := props[canonical].(map[string]any)
		if msg := canonicalizeValue(child, joinField(at, canonical), value); msg != "" {
			return msg
		}
	}

	for _, alias := range sortedAliasKeys(aliases) {
		value, present := args[alias]
		if !present {
			continue
		}
		canonical := aliases[alias]
		if existing, clash := args[canonical]; clash {
			if !reflect.DeepEqual(existing, value) {
				return conflictAlias(at, alias, canonical)
			}
		} else {
			args[canonical] = value
		}
		delete(args, alias)
	}
	return ""
}

func canonicalizeValue(schema map[string]any, at string, value any) string {
	switch v := value.(type) {
	case map[string]any:
		return canonicalizeObject(schema, nil, at, v)
	case []any:
		items := schemaItems(schema)
		for i, item := range v {
			if msg := canonicalizeValue(items, fmt.Sprintf("%s[%d]", at, i), item); msg != "" {
				return msg
			}
		}
	}
	return ""
}

// foldField returns the accepted name key case-folds to, whether that name is
// a legacy alias rather than a declared property, and whether it is accepted
// at all.
func foldField(key string, props map[string]any, aliases map[string]string) (name string, isAlias, known bool) {
	if _, ok := props[key]; ok {
		return key, false, true
	}
	if _, ok := aliases[key]; ok {
		return key, true, true
	}
	for _, candidate := range sortedSchemaKeys(props) {
		if strings.EqualFold(key, candidate) {
			return candidate, false, true
		}
	}
	for _, candidate := range sortedAliasKeys(aliases) {
		if strings.EqualFold(key, candidate) {
			return candidate, true, true
		}
	}
	return "", false, false
}

// schemaProperties returns the properties an object schema declares, including
// those inside its anyOf/oneOf/allOf branches. A branch that only adds a
// required constraint contributes no properties and is ignored.
func schemaProperties(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	props := map[string]any{}
	var add func(map[string]any)
	add = func(s map[string]any) {
		if s == nil {
			return
		}
		if declared, ok := s["properties"].(map[string]any); ok {
			for key, child := range declared {
				if _, exists := props[key]; !exists {
					props[key] = child
				}
			}
		}
		for _, keyword := range []string{"anyOf", "oneOf", "allOf"} {
			branches, _ := s[keyword].([]any)
			for _, branch := range branches {
				if object, ok := branch.(map[string]any); ok {
					add(object)
				}
			}
		}
	}
	add(schema)
	if len(props) == 0 {
		return nil
	}
	return props
}

// schemaItems returns an array schema's item schema, including one declared in
// an anyOf/oneOf/allOf branch.
func schemaItems(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	if items, ok := schema["items"].(map[string]any); ok {
		return items
	}
	for _, keyword := range []string{"anyOf", "oneOf", "allOf"} {
		branches, _ := schema[keyword].([]any)
		for _, branch := range branches {
			if object, ok := branch.(map[string]any); ok {
				if items := schemaItems(object); items != nil {
					return items
				}
			}
		}
	}
	return nil
}

func sortedSchemaKeys(props map[string]any) []string {
	keys := make([]string, 0, len(props))
	for key := range props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedAliasKeys(aliases map[string]string) []string {
	keys := make([]string, 0, len(aliases))
	for key := range aliases {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func conflictSpellings(at, existing, supplied string) string {
	field := joinField(at, existing)
	return "conflicting spellings of field " + field + ": both " + existing + " and " + supplied + " supplied"
}

func conflictAlias(at, alias, canonical string) string {
	return "conflicting fields " + joinField(at, alias) + " and " + joinField(at, canonical) + ": both name a destination with different values"
}
