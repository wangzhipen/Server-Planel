package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

const redacted = "[REDACTED]"

const (
	maxOutputDepth       = 32
	maxOutputNodes       = 10000
	maxOutputStringBytes = 64 << 10
)

// outputWithinLimits rejects pathological connector responses before the
// sensitive-field filter copies them. This bounds depth, collection fan-out
// and individual strings in addition to the final serialized byte limit.
func outputWithinLimits(value any) bool {
	nodes := 0
	return checkOutputShape(value, 0, &nodes, make(map[filterVisit]bool))
}

func checkOutputShape(value any, depth int, nodes *int, active map[filterVisit]bool) bool {
	if depth > maxOutputDepth {
		return false
	}
	*nodes = *nodes + 1
	if *nodes > maxOutputNodes {
		return false
	}
	if value == nil {
		return true
	}
	switch current := value.(type) {
	case string:
		return len(current) <= maxOutputStringBytes
	case map[string]any:
		if len(current) > maxOutputNodes {
			return false
		}
		visit := filterVisit{kind: reflect.Map, typeOf: reflect.TypeOf(current), ptr: reflect.ValueOf(current).Pointer(), length: len(current)}
		if active[visit] {
			return false
		}
		active[visit] = true
		defer delete(active, visit)
		for key, item := range current {
			if len(key) > maxOutputStringBytes || !checkOutputShape(item, depth+1, nodes, active) {
				return false
			}
		}
		return true
	case []any:
		if len(current) > maxOutputNodes {
			return false
		}
		visit := filterVisit{kind: reflect.Slice, typeOf: reflect.TypeOf(current), ptr: reflect.ValueOf(current).Pointer(), length: len(current)}
		if active[visit] {
			return false
		}
		active[visit] = true
		defer delete(active, visit)
		for _, item := range current {
			if !checkOutputShape(item, depth+1, nodes, active) {
				return false
			}
		}
		return true
	case bool, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	default:
		data, err := json.Marshal(value)
		if err != nil || len(data) > maxToolOutputBytes {
			return false
		}
		var generic any
		if err := json.Unmarshal(data, &generic); err != nil {
			return false
		}
		return checkOutputShape(generic, depth+1, nodes, active)
	}
}

// FilterSensitive returns a JSON-shaped defensive copy. It is applied at the
// Gateway boundary so a connector cannot accidentally expose credential-shaped
// fields to AI, HTTP, audit or browser consumers.
func FilterSensitive(value any) any {
	return filterValue(value, make(map[filterVisit]bool))
}

type filterVisit struct {
	kind   reflect.Kind
	typeOf reflect.Type
	ptr    uintptr
	length int
}

func filterValue(value any, active map[filterVisit]bool) any {
	if value == nil {
		return nil
	}
	switch current := value.(type) {
	case string:
		if sensitiveValue(current) {
			return redacted
		}
		return current
	case map[string]any:
		visit := filterVisit{kind: reflect.Map, typeOf: reflect.TypeOf(current), ptr: reflect.ValueOf(current).Pointer(), length: len(current)}
		if active[visit] {
			return redacted
		}
		active[visit] = true
		defer delete(active, visit)
		result := make(map[string]any, len(current))
		for key, item := range current {
			// Confirmation tokens are short-lived, server-generated capabilities,
			// intentionally exposed to the browser so the user can approve the
			// exact pending operation. They are never accepted from provider
			// output; all other credential-shaped fields remain redacted.
			if sensitiveName(key) && strings.ToLower(strings.TrimSpace(key)) != "confirmationtoken" && !environmentLabel(key, item) && !tokenCount(key, item) {
				result[key] = redacted
				continue
			}
			result[key] = filterValue(item, active)
		}
		return result
	case []any:
		visit := filterVisit{kind: reflect.Slice, typeOf: reflect.TypeOf(current), ptr: reflect.ValueOf(current).Pointer(), length: len(current)}
		if active[visit] {
			return redacted
		}
		active[visit] = true
		defer delete(active, visit)
		result := make([]any, len(current))
		for i, item := range current {
			result[i] = filterValue(item, active)
		}
		return result
	case bool, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return current
	}
	// Connectors may return typed structs. JSON round-tripping here keeps this
	// package independent of connector-specific models while preserving the
	// same recursive filter semantics.
	data, err := json.Marshal(value)
	if err != nil {
		return redacted
	}
	var generic any
	if err := json.Unmarshal(data, &generic); err != nil {
		return redacted
	}
	return filterValue(generic, active)
}

func sensitiveValue(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"password=", "passwd=", "token=", "secret=", "credential=", "api_key=", "api-key=", "authorization:", "-----begin", "private key"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	// A provider key ("sk-" and a long body), not words such as "disk-1",
	// "task-…" or "risk-level" that merely contain the letters.
	return providerKey.MatchString(lower)
}

// environmentLabel keeps a host's environment label ("production", "测试")
// while container environments (maps, lists, KEY=value text) stay hidden.
func environmentLabel(key string, value any) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "env", "environment":
	default:
		return false
	}
	text, ok := value.(string)
	return ok && len(text) <= 64 && !strings.ContainsAny(text, "=\n")
}

// tokenCount keeps a number of model tokens ("tokens", "maxTokens",
// "tokenBudgetEach"): a count is not a credential. Sub-agent results showed
// "0 tokens" because their counts were hidden (found in acceptance, r422).
func tokenCount(key string, value any) bool {
	switch value.(type) {
	case float64, float32, int, int32, int64, uint, uint32, uint64, json.Number:
	default:
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(key))
	return strings.HasSuffix(lower, "tokens") || strings.HasPrefix(lower, "tokenbudget")
}

var providerKey = regexp.MustCompile(`(^|[^a-z0-9])sk-[a-z0-9_-]{16,}`)

// AssertNoSensitiveData is useful for connector and integration tests. It is
// deliberately stricter than FilterSensitive and reports the first path that
// would have been unsafe before filtering.
func AssertNoSensitiveData(value any) error {
	return assertSafe(value, "$", make(map[filterVisit]bool))
}

func assertSafe(value any, path string, active map[filterVisit]bool) error {
	if value == nil {
		return nil
	}
	switch current := value.(type) {
	case string:
		if sensitiveValue(current) {
			return fmt.Errorf("sensitive value at %s", path)
		}
	case bool, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return nil
	case map[string]any:
		visit := filterVisit{kind: reflect.Map, typeOf: reflect.TypeOf(current), ptr: reflect.ValueOf(current).Pointer(), length: len(current)}
		if active[visit] {
			return fmt.Errorf("cyclic value at %s", path)
		}
		active[visit] = true
		defer delete(active, visit)
		for key, item := range current {
			if sensitiveName(key) {
				return fmt.Errorf("sensitive field at %s.%s", path, key)
			}
			if err := assertSafe(item, path+"."+key, active); err != nil {
				return err
			}
		}
	case []any:
		visit := filterVisit{kind: reflect.Slice, typeOf: reflect.TypeOf(current), ptr: reflect.ValueOf(current).Pointer(), length: len(current)}
		if active[visit] {
			return fmt.Errorf("cyclic value at %s", path)
		}
		active[visit] = true
		defer delete(active, visit)
		for i, item := range current {
			if err := assertSafe(item, fmt.Sprintf("%s[%d]", path, i), active); err != nil {
				return err
			}
		}
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return nil
		}
		var generic any
		if json.Unmarshal(data, &generic) == nil && !reflect.ValueOf(generic).IsZero() {
			return assertSafe(generic, path, active)
		}
	}
	return nil
}
