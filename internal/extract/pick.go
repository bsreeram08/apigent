package extract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Pick returns the part of a response that expr selects, as a JSON value:
//
//	$.data.id, data.id, jsonpath:$.data.id   a value in the JSON body
//	header:Location                          a response header (values joined by ", ")
//
// A missing key, index or header is JSON null, as in jq. An expression that
// does not fit the body (not JSON, indexing an object) is an error.
func Pick(body []byte, headers map[string][]string, expr string) (json.RawMessage, error) {
	expr = strings.TrimSpace(expr)
	if name, ok := strings.CutPrefix(expr, "header:"); ok {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("header name is empty")
		}
		for key, values := range headers {
			if strings.EqualFold(key, name) && len(values) > 0 {
				// All values, joined as response_headers shows them, so
				// text and JSON output pick the same thing.
				return json.Marshal(strings.Join(values, ", "))
			}
		}
		return json.RawMessage("null"), nil
	}
	path := expr
	for _, prefix := range []string{"jsonpath:", "jq:"} {
		path = strings.TrimPrefix(path, prefix)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("response body is empty")
	}
	data, err := decodeJSON(body)
	if err != nil {
		return nil, fmt.Errorf("response body is not JSON")
	}
	value, _, err := lookupJSONPath(data, path)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// PickText is Pick for terminal output: a string is printed as is, without
// quotes, and anything else as compact JSON (as jq -r).
func PickText(value json.RawMessage) string {
	var s string
	if len(value) > 0 && value[0] == '"' && json.Unmarshal(value, &s) == nil {
		return s
	}
	return string(value)
}

// decodeJSON decodes body keeping numbers exact (large ids and amounts stay
// as written instead of becoming 1e+06).
func decodeJSON(body []byte) (any, error) {
	var data any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return data, nil
}

// lookupJSONPath walks a minimal JSONPath: dotted keys with optional [n]
// array indexes, e.g. $.data.items[0].id. found is false when a key or
// index is missing; err is set when the path does not fit the data's shape.
func lookupJSONPath(data any, path string) (value any, found bool, err error) {
	path = strings.TrimPrefix(strings.TrimPrefix(path, "$"), ".")
	path = strings.ReplaceAll(path, "[", ".[")

	current := data
	for _, part := range strings.Split(path, ".") {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			idx, err := strconv.Atoi(part[1 : len(part)-1])
			arr, ok := current.([]any)
			if err != nil || !ok {
				return nil, false, fmt.Errorf("cannot index %s", part)
			}
			if idx < 0 || idx >= len(arr) {
				return nil, false, nil
			}
			current = arr[idx]
			continue
		}
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("cannot traverse path at %s", part)
		}
		next, ok := m[part]
		if !ok || next == nil {
			return nil, ok, nil
		}
		current = next
	}
	return current, true, nil
}
