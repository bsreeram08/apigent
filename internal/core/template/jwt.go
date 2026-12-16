package template

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// jwtPrefix starts a {{$jwt(VAR).claim}} placeholder: the value of a claim
// in the payload of the JWT held by variable VAR.
const jwtPrefix = "$jwt("

// jwtPattern matches the inner text of a $jwt placeholder: the variable name
// and the dotted claim path.
var jwtPattern = regexp.MustCompile(`^\$jwt\((\w+)\)\.([\w.-]+)$`)

// jwt fills a {{$jwt(VAR).claim}} placeholder. Unlike the other dynamic
// functions it gives the same value every time, so it is filled in every
// mode, dry runs (DynamicKeep) included.
func (r *resolver) jwt(match, inner string) string {
	m := jwtPattern.FindStringSubmatch(inner)
	if m == nil {
		if r.strict && r.dynamic == DynamicResolve {
			r.add(Issue{Kind: IssueDynamic, Name: inner, Message: "$jwt must be written {{$jwt(VARIABLE).claim}}"})
		}
		return match
	}
	token, ok := r.vars[m[1]]
	if !ok {
		if r.strict {
			r.add(Issue{Kind: IssueMissing, Name: m[1]})
		}
		return match
	}
	value, err := JWTClaim(token, m[2])
	if err != nil {
		if r.strict {
			r.add(Issue{Kind: IssueDynamic, Name: inner, Message: fmt.Sprintf("$jwt(%s).%s: %v", m[1], m[2], err)})
		}
		return match
	}
	// A claim is a value like any other: it is not filled again, and a
	// placeholder inside it is a resolution problem.
	if r.strict {
		if nested := templatePattern.FindAllString(value, -1); len(nested) > 0 {
			for _, p := range nested {
				r.add(Issue{Kind: IssueLeftover, Name: m[1], Message: fmt.Sprintf("claim %s of %q contains unresolved placeholder %s", m[2], m[1], p)})
			}
			return match
		}
	}
	return value
}

// JWTClaim returns the claim at path (dotted, e.g. "user.id") in the payload
// of token. The signature is not checked: the claim is read, not trusted.
// Strings are returned as they are, other values as JSON. Errors never
// contain the token.
func JWTClaim(token, path string) (string, error) {
	parts := strings.Split(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "Bearer ")), ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("value is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", fmt.Errorf("JWT payload is not base64url")
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var node any
	if err := dec.Decode(&node); err != nil {
		return "", fmt.Errorf("JWT payload is not JSON")
	}
	for _, key := range strings.Split(path, ".") {
		obj, ok := node.(map[string]any)
		if !ok {
			return "", fmt.Errorf("claim %q not found", path)
		}
		if node, ok = obj[key]; !ok {
			return "", fmt.Errorf("claim %q not found", path)
		}
	}
	switch v := node.(type) {
	case string:
		return v, nil
	case nil:
		return "", fmt.Errorf("claim %q is null", path)
	default:
		out, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
}
