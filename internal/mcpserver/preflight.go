package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// requiredParams names the top-level required arguments the call left out.
// Only a plain object schema is read: with anyOf/oneOf/allOf on top a flat
// required list means nothing, and a wrong refusal costs more than a downstream
// error. A null value counts as missing — a required field may not be empty.
func requiredParams(schema any, params json.RawMessage) []string {
	required := requiredNames(schema)
	if len(required) == 0 {
		return nil
	}
	sent := map[string]json.RawMessage{}
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &sent); err != nil {
			// parameters не объект: ни одного обязательного поля в нём нет.
			// Пропустить такой вызов значит отдать апстриму заведомо негодные
			// аргументы и получить вместо адреса ошибку чужой схемы.
			return required
		}
	}
	var missing []string
	for _, name := range required {
		raw, ok := sent[name]
		if !ok || strings.TrimSpace(string(raw)) == "null" {
			missing = append(missing, name)
		}
	}
	return missing
}

// hasTopLevelAlternatives reports whether the schema carries anyOf, oneOf or
// allOf on top: a flat required list and flat unknown-key checks mean nothing
// next to branches, and a wrong refusal costs more than a downstream error.
func hasTopLevelAlternatives(s map[string]any) bool {
	for _, alt := range []string{"anyOf", "oneOf", "allOf"} {
		if _, ok := s[alt]; ok {
			return true
		}
	}
	return false
}

// requiredNames is the schema's top-level required list, and nothing for a
// schema that carries alternatives: anyOf/oneOf/allOf make a flat list mean
// nothing, and a wrong refusal costs more than a downstream error.
func requiredNames(schema any) []string {
	s := schemaObject(schema)
	if s == nil || hasTopLevelAlternatives(s) {
		return nil
	}
	return stringList(s["required"])
}

// preflightError refuses a call that cannot reach the upstream as sent: a
// missing required field, a top-level value whose JSON kind contradicts a
// simple schema type, a value outside a simple string enum, an unknown key in
// a schema that declares properties and does not accept extra keys, or a typo
// of a declared property differing only by case or _/-. The answer carries
// the call to repeat, with unknown keys left out and listed separately. No
// schema or no simple type -> no type check. Top-level anyOf/oneOf/allOf skip
// the unknown-key and typo checks along with the flat required list: a branch
// may declare a sent key.
func preflightError(server, command string, schema any, params json.RawMessage) error {
	sent := paramsObject(params)
	s := schemaObject(schema)
	props := schemaProperties(schema)
	required := requiredNames(schema)
	requiredSet := make(map[string]bool, len(required))
	for _, name := range required {
		requiredSet[name] = true
	}
	unknown := unknownParamNames(sent, props, required, s)
	if hasTopLevelAlternatives(s) {
		// A branch may declare any sent key: skip the unknown-key refusal,
		// typo hints and the unknown-keys line, keeping missing/type checks
		// on top-level properties.
		unknown = nil
	}
	missing := requiredParams(schema, params)
	if len(missing) > 0 {
		kept := make([]string, 0, len(missing))
		for _, name := range missing {
			value, present := sent[name]
			prop, declared := props[name]
			if present && value == nil && declared && propertyAllowsNull(prop) {
				continue
			}
			kept = append(kept, name)
		}
		missing = kept
	}
	issues := paramTypeIssues(schema, params)
	enumIssues := paramEnumIssues(schema, params)
	additionalFalse := false
	if s != nil {
		if extra, ok := s["additionalProperties"].(bool); ok && !extra {
			additionalFalse = true
		}
	}
	strictUnknown := unknownKeysStrict(s, props)
	var typos map[string]string
	if props != nil {
		typos = normalizeTypoMatches(unknown, props, requiredSet)
	}
	refuseUnknown := strictUnknown && len(unknown) > 0
	if len(missing) == 0 && len(issues) == 0 && len(enumIssues) == 0 && !refuseUnknown && len(typos) == 0 {
		return nil
	}
	badType := make(map[string]bool, len(issues)+len(enumIssues))
	typeErrs := make([]string, 0, len(issues))
	for _, issue := range issues {
		badType[issue.name] = true
		typeErrs = append(typeErrs, issue.detail)
	}
	enumErrs := make([]string, 0, len(enumIssues))
	for _, issue := range enumIssues {
		badType[issue.name] = true
		enumErrs = append(enumErrs, issue.detail)
	}
	// Only keys the schema declares (properties, required or patternProperties)
	// go into the suggested call: a stray key copied back would simply repeat
	// the failure. The declared-key predicate is shared with unknownParamNames,
	// so a pattern-matching key stays in the retry hint instead of vanishing.
	patterns, patternsPresent, patternsOK := schemaPatterns(s)
	args := map[string]any{}
	for name, value := range sent {
		if !declaredParamKey(name, props, requiredSet, patterns, patternsPresent, patternsOK) {
			continue
		}
		if badType[name] {
			args[name] = "<" + name + ">"
		} else {
			args[name] = value
		}
	}
	for _, name := range missing {
		args[name] = "<" + name + ">"
	}
	// A typo match points at the correct declared property: suggest a
	// placeholder for it, never the value sent under the misspelled key.
	for _, name := range unknown {
		target, ok := typos[name]
		if !ok {
			continue
		}
		if _, present := args[target]; !present {
			args[target] = "<" + target + ">"
		}
	}
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, fmt.Sprintf("параметры неполные: у %s/%s нет обязательных %s",
			server, command, strings.Join(missing, ", ")))
	}
	if len(typeErrs) > 0 {
		parts = append(parts, fmt.Sprintf("неверный тип параметров: у %s/%s %s",
			server, command, strings.Join(typeErrs, "; ")))
	}
	if len(enumErrs) > 0 {
		parts = append(parts, fmt.Sprintf("недопустимые значения параметров: у %s/%s %s",
			server, command, strings.Join(enumErrs, "; ")))
	}
	// An unknown-only refusal must not start with the ". Вызов:" trap.
	if len(parts) == 0 && refuseUnknown {
		if additionalFalse {
			parts = append(parts, "неизвестные параметры (схема запрещает additionalProperties)")
		} else {
			parts = append(parts, "неизвестные параметры: схема перечисляет только properties")
		}
	}
	var hints []string
	for _, name := range unknown {
		if target, ok := typos[name]; ok {
			hints = append(hints, fmt.Sprintf("неизвестный параметр %q: возможно, имелся в виду %q (отличается только регистром или знаками _/-)", name, target))
		}
	}
	if len(parts) == 0 && len(hints) > 0 {
		parts = append(parts, "неизвестные параметры: опечатка в имени объявленного свойства")
	}
	msg := strings.Join(parts, "; ")
	if example, err := callExample(server, command, args); err == nil {
		msg += ". Вызов: " + example
	}
	if len(hints) > 0 {
		msg += "\n" + strings.Join(hints, "\n")
	}
	if s != nil && len(unknown) > 0 {
		msg += "\n" + unknownKeysLine(unknown, s)
	}
	return errors.New(msg)
}

// propertyAllowsNull reports whether a property schema accepts JSON null:
// explicit const:null, OpenAPI nullable, a "null" type, an enum with JSON null
// (the string "null" does not count), or an anyOf/oneOf branch that accepts it.
// A present const wins over type/enum: const:5 does not accept null.
func propertyAllowsNull(prop any) bool {
	s := schemaObject(prop)
	if s == nil {
		return false
	}
	if val, ok := s["const"]; ok {
		return val == nil
	}
	if nullable, ok := s["nullable"].(bool); ok && nullable {
		return true
	}
	for _, item := range schemaList(s["enum"]) {
		if item == nil {
			return true
		}
	}
	switch t := s["type"].(type) {
	case string:
		return t == "null"
	case []any:
		for _, item := range t {
			if item == "null" {
				return true
			}
		}
	case []string:
		for _, item := range t {
			if item == "null" {
				return true
			}
		}
	}
	for _, alt := range []string{"anyOf", "oneOf"} {
		for _, branch := range schemaList(s[alt]) {
			if propertyAllowsNull(branch) {
				return true
			}
		}
	}
	return false
}

func schemaList(v any) []any {
	switch list := v.(type) {
	case []any:
		return list
	case json.RawMessage:
		var out []any
		if err := json.Unmarshal(list, &out); err == nil {
			return out
		}
	}
	return nil
}

// paramsObject decodes parameters into a fresh map; "null" and malformed input
// become an empty map, never a nil one (writing to a nil map panics). UseNumber
// keeps exact literals (2^53±1, uint64) in the preflight suggestion, and a
// trailing second JSON value makes the input malformed.
func paramsObject(params json.RawMessage) map[string]any {
	args := map[string]any{}
	if len(params) == 0 {
		return args
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.UseNumber()
	var decoded map[string]any
	if err := dec.Decode(&decoded); err != nil || decoded == nil {
		return args
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return args
	}
	return decoded
}

// callExample encodes the finished call. Map keys are sorted by the encoder,
// and HTML escaping stays off so <placeholder> reads as written.
func callExample(server, command string, args map[string]any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// Заглушки вида <поле> читаются и глазом, и моделью: HTML-экранирование
	// превратило бы их в \u003cполе\u003e.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{
		"server":       server,
		"command_name": command,
		"parameters":   args,
	}); err != nil {
		return "", err
	}
	return string(bytes.TrimSpace(buf.Bytes())), nil
}

// schemaProperties returns the top-level properties map, or nil when the
// schema has none.
func schemaProperties(schema any) map[string]any {
	s := schemaObject(schema)
	if s == nil {
		return nil
	}
	props, _ := s["properties"].(map[string]any)
	if len(props) == 0 {
		return nil
	}
	return props
}

// unknownParamNames lists sent keys outside properties, required and the
// schema's patternProperties, sorted. A pattern is a declaration too: with
// patternProperties + additionalProperties:false a matching key is valid and
// must not be refused. Patterns the proxy cannot interpret (wrong shape or an
// invalid regexp) make the whole check conservative: no key is called unknown.
func unknownParamNames(sent map[string]any, props map[string]any, required []string, schema map[string]any) []string {
	requiredSet := make(map[string]bool, len(required))
	for _, name := range required {
		requiredSet[name] = true
	}
	patterns, present, patternsOK := schemaPatterns(schema)
	if present && !patternsOK {
		return nil
	}
	var unknown []string
	for name := range sent {
		if declaredParamKey(name, props, requiredSet, patterns, present, patternsOK) {
			continue
		}
		unknown = append(unknown, name)
	}
	sort.Strings(unknown)
	return unknown
}

// declaredParamKey is the single declared-key predicate: properties, required
// and patternProperties all declare a key. Uninterpretable patterns relax the
// check (a wrong refusal costs more than a downstream error), matching
// unknownParamNames.
func declaredParamKey(name string, props map[string]any, requiredSet map[string]bool, patterns []*regexp.Regexp, patternsPresent, patternsOK bool) bool {
	if _, ok := props[name]; ok || requiredSet[name] {
		return true
	}
	if patternsPresent && !patternsOK {
		return true
	}
	return matchesPattern(patterns, name)
}

// schemaPatterns compiles patternProperties. present reports the key exists;
// ok is false when it is not an object or a pattern does not compile.
func schemaPatterns(schema map[string]any) (patterns []*regexp.Regexp, present, ok bool) {
	if schema == nil {
		return nil, false, false
	}
	raw, present := schema["patternProperties"]
	if !present {
		return nil, false, false
	}
	props, isMap := raw.(map[string]any)
	if !isMap {
		return nil, true, false
	}
	patterns = make([]*regexp.Regexp, 0, len(props))
	for pattern := range props {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, true, false
		}
		patterns = append(patterns, re)
	}
	return patterns, true, true
}

func matchesPattern(patterns []*regexp.Regexp, name string) bool {
	for _, re := range patterns {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// unknownKeysStrict reports whether an undeclared key is refused locally:
// additionalProperties:false always refuses; an absent additionalProperties
// refuses when the schema declares properties and is flat (no conditional/
// reference/dependent constructs that could declare other keys; a schema
// without properties stays open), and a non-boolean additionalProperties (for
// example a schema map) is treated as open. patternProperties are not ignored:
// keys matching a compiled pattern are declared and never called unknown;
// unmatched keys still follow this strictness rule.
func unknownKeysStrict(schema map[string]any, props map[string]any) bool {
	if schema == nil {
		return false
	}
	if extra, ok := schema["additionalProperties"].(bool); ok {
		return !extra
	}
	if _, present := schema["additionalProperties"]; present {
		return false
	}
	if len(props) == 0 {
		return false
	}
	return !schemaHasUnresolvable(schema, 0)
}

// unresolvableSchemaKeys are JSON Schema keywords that can declare or evaluate
// keys in ways the flat preflight unknown-key check cannot follow.
var unresolvableSchemaKeys = []string{
	"if", "then", "else", "dependentSchemas", "dependencies",
	"$defs", "definitions", "$ref", "$dynamicRef", "not",
	"unevaluatedProperties", "unevaluatedItems",
}

// schemaHasUnresolvable reports whether schema (or a nested properties/items/
// patternProperties/additionalProperties subschema, cheaply) carries a
// construct whose declared keys preflight cannot resolve. A depth cap guards
// against pathological/nested schemas without chasing references.
func schemaHasUnresolvable(schema map[string]any, depth int) bool {
	if schema == nil || depth > 8 {
		return false
	}
	for _, key := range unresolvableSchemaKeys {
		if _, present := schema[key]; present {
			return true
		}
	}
	if props, ok := schema["properties"].(map[string]any); ok {
		for _, prop := range props {
			if sub, ok := prop.(map[string]any); ok && schemaHasUnresolvable(sub, depth+1) {
				return true
			}
		}
	}
	if patterns, ok := schema["patternProperties"].(map[string]any); ok {
		for _, prop := range patterns {
			if sub, ok := prop.(map[string]any); ok && schemaHasUnresolvable(sub, depth+1) {
				return true
			}
		}
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		for _, branch := range schemaList(schema[keyword]) {
			if sub, ok := branch.(map[string]any); ok && schemaHasUnresolvable(sub, depth+1) {
				return true
			}
		}
	}
	switch items := schema["items"].(type) {
	case map[string]any:
		if schemaHasUnresolvable(items, depth+1) {
			return true
		}
	case []any:
		for _, item := range items {
			if sub, ok := item.(map[string]any); ok && schemaHasUnresolvable(sub, depth+1) {
				return true
			}
		}
	}
	if sub, ok := schema["additionalProperties"].(map[string]any); ok && schemaHasUnresolvable(sub, depth+1) {
		return true
	}
	return false
}

func unknownKeysLine(names []string, schema map[string]any) string {
	line := fmt.Sprintf("неизвестные для этой схемы ключи (не в properties): %s",
		strings.Join(names, ", "))
	switch extra := schema["additionalProperties"].(type) {
	case bool:
		if extra {
			line += ". additionalProperties: true"
		} else {
			line += ". additionalProperties: false"
		}
	case nil:
		if _, present := schema["additionalProperties"]; present {
			line += ". additionalProperties задан не булевым значением"
		} else {
			line += ". additionalProperties не задан"
		}
	default:
		line += ". additionalProperties задан схемой"
	}
	if props := schemaProperties(schema); len(props) > 0 {
		known := make([]string, 0, len(props))
		for name := range props {
			known = append(known, name)
		}
		sort.Strings(known)
		line += ". Известные ключи: " + strings.Join(known, ", ")
	} else {
		line += ". Схема не объявляет properties"
	}
	return line + ". Вызов отклонён локально. Подсказка: проверьте имя параметра по списку известных ключей"
}

// normalizeTypoMatches maps an unknown key to its only declared property that
// differs only by case or by _/- separators. Two matching properties are
// ambiguous and are left alone rather than guessed; a schema without
// properties (props == nil) is not normalized, and a non-ASCII name is never
// paired (Unicode case folding would turn KELVIN SIGN into k).
func normalizeTypoMatches(unknown []string, props map[string]any, requiredSet map[string]bool) map[string]string {
	if len(unknown) == 0 || len(props) == 0 {
		return nil
	}
	byNorm := make(map[string][]string, len(props))
	for name := range props {
		if !isASCII(name) {
			continue
		}
		key := normalizeParamName(name)
		byNorm[key] = append(byNorm[key], name)
	}
	matches := map[string]string{}
	for _, name := range unknown {
		if requiredSet != nil && requiredSet[name] {
			continue
		}
		if !isASCII(name) {
			continue
		}
		cands := byNorm[normalizeParamName(name)]
		if len(cands) != 1 {
			continue
		}
		if target := cands[0]; target != name {
			matches[name] = target
		}
	}
	if len(matches) == 0 {
		return nil
	}
	return matches
}

// isASCII reports whether name holds ASCII bytes only: Unicode case folding
// (for example U+212A KELVIN SIGN -> k) must not fabricate a typo match.
func isASCII(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] > 127 {
			return false
		}
	}
	return true
}

// normalizeParamName folds case and drops _/- so spelling variants compare equal.
func normalizeParamName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, "_", "")
	return strings.ReplaceAll(name, "-", "")
}

type paramTypeIssue struct {
	name   string
	detail string
}

// paramTypeIssues checks top-level values against simple string-typed
// properties. Variants (anyOf/oneOf/allOf), enum/const, array types and
// unknown/missing types are skipped: a wrong refusal costs more than a
// downstream error. A null optional value is not a type error.
func paramTypeIssues(schema any, params json.RawMessage) []paramTypeIssue {
	props := schemaProperties(schema)
	if len(props) == 0 {
		return nil
	}
	sent := paramsObject(params)
	if len(sent) == 0 {
		return nil
	}
	keys := make([]string, 0, len(sent))
	for name := range sent {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	var issues []paramTypeIssue
	for _, name := range keys {
		value := sent[name]
		if value == nil {
			continue
		}
		prop, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		if val, hasConst := prop["const"]; hasConst && val == nil {
			issues = append(issues, paramTypeIssue{name: name, detail: fmt.Sprintf(
				"параметр %q ожидался null (const:null), получен %s", name, actualTypeName(value, "null"))})
			continue
		}
		typ, ok := simpleSchemaType(prop)
		if !ok || valueMatchesType(typ, value) {
			continue
		}
		detail := fmt.Sprintf("параметр %q ожидался %s, получен %s",
			name, typ, actualTypeName(value, typ))
		if typ == "string" {
			switch value.(type) {
			case []any, map[string]any:
				detail += " — передайте JSON-строкой (например, через JSON.stringify(...)), а не массивом/объектом"
			}
		}
		issues = append(issues, paramTypeIssue{name: name, detail: detail})
	}
	return issues
}

// paramEnumIssues checks top-level string values against simple string enums.
// Non-string values (even for a simple string enum) are deliberately left to
// the upstream: a wrong refusal costs more than a downstream error. Non-simple
// enums (mixed types, alternatives, $ref) and properties with const are
// skipped; null is handled by the null semantics and is not an enum error.
func paramEnumIssues(schema any, params json.RawMessage) []paramTypeIssue {
	props := schemaProperties(schema)
	if len(props) == 0 {
		return nil
	}
	sent := paramsObject(params)
	if len(sent) == 0 {
		return nil
	}
	keys := make([]string, 0, len(sent))
	for name := range sent {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	var issues []paramTypeIssue
	for _, name := range keys {
		value := sent[name]
		if value == nil {
			continue
		}
		s, ok := value.(string)
		if !ok {
			continue
		}
		prop, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		allowed, hasNull, ok := simpleStringEnum(prop)
		if !ok {
			continue
		}
		matched := false
		for _, item := range allowed {
			if item == s {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		shown := make([]string, 0, len(allowed)+1)
		shown = append(shown, allowed...)
		if hasNull {
			shown = append(shown, "null")
		}
		issues = append(issues, paramTypeIssue{name: name, detail: fmt.Sprintf(
			"значение параметра %q не входит в допустимые: %s",
			name, strings.Join(shown, ", "))})
	}
	return issues
}

// simpleStringEnum reads an enum whose entries are strings and JSON null; any
// other value, an empty enum, or a property with alternatives/$ref/const is
// not a simple string enum.
func simpleStringEnum(prop map[string]any) (allowed []string, hasNull, ok bool) {
	for _, alt := range []string{"anyOf", "oneOf", "allOf", "$ref", "const"} {
		if _, present := prop[alt]; present {
			return nil, false, false
		}
	}
	raw, present := prop["enum"]
	if !present {
		return nil, false, false
	}
	list := schemaList(raw)
	if len(list) == 0 {
		if strs, isStrings := raw.([]string); isStrings {
			for _, s := range strs {
				list = append(list, s)
			}
		}
	}
	if len(list) == 0 {
		return nil, false, false
	}
	for _, item := range list {
		switch v := item.(type) {
		case string:
			allowed = append(allowed, v)
		case nil:
			hasNull = true
		default:
			return nil, false, false
		}
	}
	return allowed, hasNull, true
}

// simpleSchemaType reads one plain JSON Schema type, refusing to guess when
// the property carries alternatives, constraints or a $ref.
func simpleSchemaType(prop map[string]any) (string, bool) {
	for _, alt := range []string{"anyOf", "oneOf", "allOf", "enum", "const", "$ref"} {
		if _, ok := prop[alt]; ok {
			return "", false
		}
	}
	typ, ok := prop["type"].(string)
	if !ok {
		return "", false
	}
	switch typ {
	case "string", "boolean", "array", "object", "number", "integer":
		return typ, true
	}
	return "", false
}

func valueMatchesType(typ string, value any) bool {
	switch typ {
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "number":
		return isJSONNumber(value)
	case "integer":
		return isJSONInteger(value)
	}
	return true
}

func isJSONNumber(value any) bool {
	switch value.(type) {
	case float64, float32, int, int64, int32, json.Number:
		return true
	}
	return false
}

func isJSONInteger(value any) bool {
	switch n := value.(type) {
	case int, int64, int32:
		return true
	case float64:
		return math.Trunc(n) == n
	case json.Number:
		if _, err := n.Int64(); err == nil {
			return true
		}
		f, err := n.Float64()
		return err == nil && math.Trunc(f) == f
	}
	return false
}

func actualTypeName(value any, expected string) string {
	switch n := value.(type) {
	case string:
		return "строка"
	case bool:
		return "булево"
	case []any:
		return "массив"
	case map[string]any:
		return "объект"
	case float64:
		if expected == "integer" && math.Trunc(n) != n {
			return "число с дробной частью"
		}
		return "число"
	case json.Number:
		if expected == "integer" {
			if f, err := n.Float64(); err == nil && math.Trunc(f) != f {
				return "число с дробной частью"
			}
		}
		return "число"
	case int, int64, int32:
		return "число"
	default:
		return fmt.Sprintf("иной тип (%T)", value)
	}
}

// inputSchemaOf is the schema of a tool that may be unknown to the cache.
func inputSchemaOf(tool *mcp.Tool) any {
	if tool == nil {
		return nil
	}
	return tool.InputSchema
}

// schemaObject reads a tool's input schema, which arrives either as a decoded
// map or as raw JSON.
func schemaObject(schema any) map[string]any {
	switch s := schema.(type) {
	case map[string]any:
		return s
	case json.RawMessage:
		out := map[string]any{}
		if err := json.Unmarshal(s, &out); err != nil {
			return nil
		}
		return out
	}
	return nil
}

// stringList reads a schema list that arrives as []string or as []any.
func stringList(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
