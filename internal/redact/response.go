package redact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Response rules name response values a saved request keeps out of its
// execution records (types.SavedRequest.RedactResponse):
//
//	jsonpath:$.data.password     a JSON value; [n], [*] and .* select array
//	                             items and object members
//	header:Set-Cookie            every value of a response header
//
// The live response is printed as received; only what is stored is masked.

const (
	rulePrefixJSONPath = "jsonpath:"
	rulePrefixHeader   = "header:"
)

// ValidResponseRule reports why rule is not a valid response rule, or nil.
func ValidResponseRule(rule string) error {
	switch {
	case strings.HasPrefix(rule, rulePrefixJSONPath):
		_, err := parsePath(strings.TrimPrefix(rule, rulePrefixJSONPath))
		return err
	case strings.HasPrefix(rule, rulePrefixHeader):
		if strings.TrimSpace(strings.TrimPrefix(rule, rulePrefixHeader)) == "" {
			return fmt.Errorf("redact rule %q names no header", rule)
		}
		return nil
	}
	return fmt.Errorf("redact rule %q must be jsonpath:<path> or header:<name>", rule)
}

// Response applies rules to a response body and headers. It returns the
// body with every value a jsonpath rule selects replaced by Mask, the
// headers with the values of every header rule replaced, and the values it
// masked, so other copies of them can be masked too. A body that is not
// JSON is masked whole when a jsonpath rule applies to it, since the value
// cannot be found in it. Invalid rules are skipped (they are checked when a
// request is saved).
func Response(body string, headers map[string][]string, rules []string) (string, map[string][]string, []string) {
	var paths [][]pathStep
	var headerNames []string
	for _, rule := range rules {
		switch {
		case strings.HasPrefix(rule, rulePrefixJSONPath):
			if steps, err := parsePath(strings.TrimPrefix(rule, rulePrefixJSONPath)); err == nil {
				paths = append(paths, steps)
			}
		case strings.HasPrefix(rule, rulePrefixHeader):
			if name := strings.TrimSpace(strings.TrimPrefix(rule, rulePrefixHeader)); name != "" {
				headerNames = append(headerNames, name)
			}
		}
	}

	var values []string
	if len(headerNames) > 0 && headers != nil {
		out := make(map[string][]string, len(headers))
		for key, vals := range headers {
			out[key] = vals
			for _, name := range headerNames {
				if strings.EqualFold(key, name) {
					values = append(values, vals...)
					masked := make([]string, len(vals))
					for i := range masked {
						masked[i] = Mask
					}
					out[key] = masked
					break
				}
			}
		}
		headers = out
	}

	if len(paths) == 0 || strings.TrimSpace(body) == "" {
		return body, headers, values
	}
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil || dec.More() {
		return Mask, headers, append(values, body)
	}
	found := false
	for _, steps := range paths {
		root = maskPath(root, steps, func(v any) {
			found = true
			values = append(values, valueText(v))
		})
	}
	if !found {
		return body, headers, values
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if strings.Contains(strings.TrimSpace(body), "\n") {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(root); err != nil {
		return Mask, headers, append(values, body)
	}
	return strings.TrimSuffix(buf.String(), "\n"), headers, values
}

// valueText is v as it would be written: strings as they are, other values
// as JSON.
func valueText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// pathStep is one step of a JSON path: an object member (key), an array
// item (index), or every member or item (wildcard).
type pathStep struct {
	key      string
	index    int
	isIndex  bool
	wildcard bool
}

// parsePath parses $.a.b, $.a[0], $.a[*].b, $['a b'] and $.a.* paths.
func parsePath(path string) ([]pathStep, error) {
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, "$") {
		return nil, fmt.Errorf("JSON path %q must start with $", path)
	}
	rest := path[1:]
	var steps []pathStep
	for rest != "" {
		switch {
		case strings.HasPrefix(rest, "."):
			rest = rest[1:]
			end := strings.IndexAny(rest, ".[")
			if end < 0 {
				end = len(rest)
			}
			name := rest[:end]
			rest = rest[end:]
			switch name {
			case "":
				return nil, fmt.Errorf("JSON path %q has an empty member name", path)
			case "*":
				steps = append(steps, pathStep{wildcard: true})
			default:
				steps = append(steps, pathStep{key: name})
			}
		case strings.HasPrefix(rest, "["):
			end := strings.Index(rest, "]")
			if end < 0 {
				return nil, fmt.Errorf("JSON path %q has an unclosed [", path)
			}
			inner := strings.TrimSpace(rest[1:end])
			rest = rest[end+1:]
			switch {
			case inner == "*":
				steps = append(steps, pathStep{wildcard: true})
			case len(inner) >= 2 && (inner[0] == '\'' || inner[0] == '"') && inner[len(inner)-1] == inner[0]:
				steps = append(steps, pathStep{key: inner[1 : len(inner)-1]})
			default:
				n, err := strconv.Atoi(inner)
				if err != nil {
					return nil, fmt.Errorf("JSON path %q: [%s] is not an index, * or a quoted name", path, inner)
				}
				steps = append(steps, pathStep{index: n, isIndex: true})
			}
		default:
			return nil, fmt.Errorf("JSON path %q: expected . or [ at %q", path, rest)
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("JSON path %q selects the whole body; use --no-record-body", path)
	}
	return steps, nil
}

// maskPath replaces the values steps select in node with Mask, calling
// found with each original value, and returns the node.
func maskPath(node any, steps []pathStep, found func(any)) any {
	if len(steps) == 0 {
		if node == nil {
			return nil
		}
		found(node)
		return Mask
	}
	step, rest := steps[0], steps[1:]
	switch n := node.(type) {
	case map[string]any:
		if step.isIndex {
			return node
		}
		if step.wildcard {
			for key, child := range n {
				n[key] = maskPath(child, rest, found)
			}
			return n
		}
		if child, ok := n[step.key]; ok {
			n[step.key] = maskPath(child, rest, found)
		}
	case []any:
		if step.wildcard {
			for i, child := range n {
				n[i] = maskPath(child, rest, found)
			}
			return n
		}
		if step.isIndex {
			i := step.index
			if i < 0 {
				i += len(n)
			}
			if i >= 0 && i < len(n) {
				n[i] = maskPath(n[i], rest, found)
			}
		}
	}
	return node
}
