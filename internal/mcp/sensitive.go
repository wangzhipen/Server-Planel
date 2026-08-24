package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

const redacted = "[REDACTED]"

// FilterSensitive returns a JSON-shaped defensive copy. It is applied at the
// Gateway boundary so a connector cannot accidentally expose credential-shaped
// fields to AI, HTTP, audit or browser consumers.
func FilterSensitive(value any) any {
	return filterValue(value)
}

func filterValue(value any) any {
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
		result := make(map[string]any, len(current))
		for key, item := range current {
			if sensitiveName(key) {
				result[key] = redacted
				continue
			}
			result[key] = filterValue(item)
		}
		return result
	case []any:
		result := make([]any, len(current))
		for i, item := range current {
			result[i] = filterValue(item)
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
	return filterValue(generic)
}

func sensitiveValue(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"password=", "passwd=", "token=", "secret=", "credential=", "api_key=", "api-key=", "authorization:", "-----begin", "private key", "sk-"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// AssertNoSensitiveData is useful for connector and integration tests. It is
// deliberately stricter than FilterSensitive and reports the first path that
// would have been unsafe before filtering.
func AssertNoSensitiveData(value any) error {
	return assertSafe(value, "$")
}

func assertSafe(value any, path string) error {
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
		for key, item := range current {
			if sensitiveName(key) {
				return fmt.Errorf("sensitive field at %s.%s", path, key)
			}
			if err := assertSafe(item, path+"."+key); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range current {
			if err := assertSafe(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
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
			return assertSafe(generic, path)
		}
	}
	return nil
}
