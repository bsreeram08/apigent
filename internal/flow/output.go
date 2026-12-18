package flow

import (
	"fmt"
	"strconv"

	"github.com/bsreeram08/apigent/internal/extract"
	"github.com/bsreeram08/apigent/internal/redact"
)

// Output is what later steps can reference of a step that got a response.
type Output struct {
	Status  int
	Headers map[string][]string
	Body    []byte
	// Secrets are the values masked in the step's execution record and
	// agent-mode output; a referenced value that holds one is secret.
	Secrets []string
}

// Value returns the value ref selects from o, as text, and whether it is
// secret: it holds one of o.Secrets, or it is a sensitively named header
// (Authorization, Set-Cookie, X-Api-Key...). A header that is absent, or a
// JSON value that is missing or null, is an error.
func (o Output) Value(ref Ref) (string, bool, error) {
	var value string
	sensitive := false
	switch ref.Kind {
	case "status":
		return strconv.Itoa(o.Status), false, nil
	case "body":
		if ref.Arg == "" {
			value = string(o.Body)
			break
		}
		raw, err := extract.Pick(o.Body, nil, ref.Arg)
		if err != nil {
			return "", false, err
		}
		if string(raw) == "null" {
			return "", false, fmt.Errorf("%s is missing or null in the response body", ref.Arg)
		}
		value = extract.PickText(raw)
	case "header":
		raw, err := extract.Pick(nil, o.Headers, "header:"+ref.Arg)
		if err != nil {
			return "", false, err
		}
		if string(raw) == "null" {
			return "", false, fmt.Errorf("no %s header in the response", ref.Arg)
		}
		value = extract.PickText(raw)
		sensitive = redact.SensitiveName(ref.Arg)
	default:
		return "", false, fmt.Errorf("unknown reference kind %q", ref.Kind)
	}
	return value, sensitive || redact.Replace(value, o.Secrets) != value, nil
}
