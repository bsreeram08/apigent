package extract

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Pick returns the part of a response that expr selects, as a JSON value:
//
//	$.data.id, data.id, jsonpath:$.data.id   a value in the JSON body
//	header:Location                          a response header (first value)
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
				return json.Marshal(values[0])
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
