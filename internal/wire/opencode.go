package wire

import (
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strings"
)

type openCodePermission struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

type openCodeDecision struct {
	effect string
	index  int
}

func openCodeField(data []byte, rule *jnode, name string) string {
	if field, _ := rule.member(name); field != nil {
		value, _ := stringValue(data, field.value)
		return value
	}
	return ""
}

func readOpenCodePermissions(data []byte) (*jnode, map[string]openCodeDecision, error) {
	root, err := parseJSONC(data)
	if err != nil {
		return nil, nil, err
	}
	if root.kind != '{' {
		return nil, nil, fmt.Errorf("OpenCode configuration is not an object")
	}
	rules := map[string]openCodeDecision{}
	permissions, _ := root.member("permissions")
	if permissions == nil {
		return root, rules, nil
	}
	if permissions.value.kind != '[' {
		return nil, nil, fmt.Errorf("OpenCode v2 permissions must be an array")
	}
	for i, item := range permissions.value.elems {
		action := openCodeField(data, item.value, "action")
		effect := openCodeField(data, item.value, "effect")
		if action != "" && effect != "" && openCodeField(data, item.value, "resource") == "*" {
			rules[action] = openCodeDecision{effect: effect, index: i}
		}
	}
	return root, rules, nil
}

// Match OpenCode's action globs, including case-insensitive matching on Windows.
func openCodeActionMatches(pattern, name string) bool {
	quoted := regexp.QuoteMeta(strings.ReplaceAll(pattern, "\\", "/"))
	glob := strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(quoted)
	if strings.HasSuffix(glob, " .*") {
		glob = strings.TrimSuffix(glob, " .*") + "( .*)?"
	}
	flags := "(?s)"
	if runtime.GOOS == "windows" {
		flags = "(?si)"
	}
	matched, _ := regexp.MatchString(flags+"^"+glob+"$", name)
	return matched
}

// Appending an ask must not override a user's deny.
func openCodeHasDeny(data []byte, permissions *jmember, name string) bool {
	if permissions == nil {
		return false
	}
	for _, item := range permissions.value.elems {
		if openCodeField(data, item.value, "effect") == "deny" &&
			openCodeActionMatches(openCodeField(data, item.value, "action"), name) {
			return true
		}
	}
	return false
}

func openCodeWildcardEffect(data []byte, permissions *jmember, name string) string {
	if permissions != nil {
		for i := len(permissions.value.elems) - 1; i >= 0; i-- {
			rule := permissions.value.elems[i].value
			if openCodeField(data, rule, "resource") == "*" &&
				openCodeActionMatches(openCodeField(data, rule, "action"), name) {
				return openCodeField(data, rule, "effect")
			}
		}
	}
	return ""
}

func planOpenCodePermissions(mcp *mcpStep, previous *Wiring) (rulesStep, error) {
	record := &RulesRecord{Method: RulesOpenCodeV2, File: mcp.file}
	step := rulesStep{method: record.Method, file: record.File, op: "unchanged", record: record}
	data := mcp.before
	if mcp.after != nil {
		data = mcp.after
	}
	migrated := false
	if previous != nil && previous.MCP != nil && samePath(previous.MCP.File, mcp.file) &&
		equalStrings(previous.MCP.KeyPath, legacyOpenCodeServersKey) {
		legacy := previous.MCP
		after, removed, err := removeJSONServer(data, legacy)
		if err != nil {
			return step, err
		}
		if after == nil {
			step.warnings = append(step.warnings, "The old mcp.facet entry was edited and has been left in place; OpenCode v2 uses mcp.servers.facet.")
		} else {
			data, migrated = after, removed
			mcp.record.CreatedFile = legacy.CreatedFile
			if (legacy.CreatedParent || legacy.CreatedAncestors > 0) && mcp.record.CreatedAncestors == 1 {
				mcp.record.CreatedAncestors = 2
			}
			if old := previous.Rules; old != nil && old.Method == RulesOpenCodeLegacy && samePath(old.File, mcp.file) {
				data, step.warnings, err = removeLegacyOpenCodeRules(data, old)
				if err != nil {
					return step, err
				}
				migrated = true
			}
		}
	}
	root, existing, err := readOpenCodePermissions(data)
	if err != nil {
		return step, err
	}
	if previous != nil && previous.Rules != nil && previous.Rules.Method == RulesOpenCodeV2 && samePath(previous.Rules.File, mcp.file) {
		step.prev = previous.Rules
		record.CreatedParent = step.prev.CreatedParent
	}
	record.CreatedFile = mcp.record.CreatedFile
	var missing []openCodePermission
	permissions, _ := root.member("permissions")
	for _, name := range opencodeRules() {
		switch rule, found := existing[name]; {
		case !found && openCodeHasDeny(data, permissions, name):
			step.warnings = append(step.warnings, fmt.Sprintf("OpenCode has a deny rule for %s in %s; keeping your setting", name, step.file))
		case !found:
			step.missing = append(step.missing, name)
			missing = append(missing, openCodePermission{Action: name, Resource: "*", Effect: "ask"})
			record.Added = append(record.Added, name)
		case rule.effect != "ask":
			step.warnings = append(step.warnings, fmt.Sprintf("OpenCode permission for %s in %s is already %q; keeping your setting", name, step.file, rule.effect))
		default:
			if effect := openCodeWildcardEffect(data, permissions, name); effect != "ask" {
				step.warnings = append(step.warnings, fmt.Sprintf("A later OpenCode rule for %s in %s sets %q; keeping your setting", name, step.file, effect))
			}
			if step.prev != nil && containsString(step.prev.Added, name) {
				record.Added = append(record.Added, name)
			}
		}
	}
	if len(missing) > 0 {
		step.op = "add"
		if permissions == nil {
			record.CreatedParent = true
			data, err = insertMember(data, root, "permissions", missing)
		} else {
			data, err = appendArrayValues(data, permissions.value, missing)
		}
		if err != nil {
			return step, err
		}
	}
	if migrated || len(missing) > 0 {
		mcp.after = data
		if mcp.op != "register" {
			mcp.op = "update"
		}
	}
	return step, nil
}

// Keep the OpenCode server and its consent rules in one file write. If the
// user has changed the server, leave its permissions in place as well.
func planOpenCodePermissionRemoval(mcp *mcpStep, record *RulesRecord) (warnings []string, err error) {
	if !mcp.existed || mcp.deleteFile || mcp.op == "keep" {
		return nil, nil
	}
	data := mcp.before
	if mcp.after != nil {
		data = mcp.after
	}
	changed := false
	for _, name := range record.Added {
		root, rules, err := readOpenCodePermissions(data)
		if err != nil {
			return warnings, err
		}
		rule, found := rules[name]
		if !found {
			continue
		}
		permissions, _ := root.member("permissions")
		want, _ := json.Marshal(openCodePermission{Action: name, Resource: "*", Effect: "ask"})
		if !nodeEquals(data, permissions.value.elems[rule.index].value, want) {
			warnings = append(warnings, fmt.Sprintf("OpenCode permission for %s in %s changed; keeping your setting", name, mcp.file))
			continue
		}
		data = removeArrayElem(data, permissions.value, rule.index)
		changed = true
	}
	if record.CreatedParent {
		root, _, err := readOpenCodePermissions(data)
		if err != nil {
			return warnings, err
		}
		if permissions, i := root.member("permissions"); permissions != nil && len(permissions.value.elems) == 0 &&
			!hasComments(data[permissions.value.start:permissions.value.end]) {
			data = removeMember(data, root, i)
			changed = true
		}
	}
	if changed {
		mcp.op, mcp.after = "unregister", data
		mcp.deleteFile = record.CreatedFile && emptyJSONDocument(data)
	}
	return warnings, nil
}
