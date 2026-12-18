// Package flow reads flows: ordered steps, each a saved request run by
// name, whose vars may use values from the responses of earlier steps.
//
//	name: checkout
//	steps:
//	  - id: login
//	    request: auth-login
//	  - id: order
//	    request: create-order
//	    vars:
//	      token: "{{login.body.access_token}}"
//	    assert: ["status=201"]
//
// A step's vars are filled like placeholders (see resolve.FillValues) and
// become the CLI scope of its request for that step. Besides variables, a
// placeholder in a var may name a reference to an earlier step:
//
//	{{STEP.status}}          the response status
//	{{STEP.header.NAME}}     a response header (values joined by ", ")
//	{{STEP.body}}            the response body
//	{{STEP.body.PATH}}       a JSON value: {{order.body.data.items[0].id}}
//
// Steps run in file order; a reference to a step that does not run before
// it is an error when the flow is read.
package flow

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/bsreeram08/apigent/internal/assertions"
	"github.com/bsreeram08/apigent/internal/core/template"
)

// Flow is a named, ordered list of steps.
type Flow struct {
	Name  string `yaml:"name" json:"name"`
	Steps []Step `yaml:"steps" json:"steps"`
}

// Step runs one saved request.
type Step struct {
	// ID names the step in references; unique within the flow.
	ID string `yaml:"id" json:"id"`
	// Request is the saved request's name.
	Request string `yaml:"request" json:"request"`
	// Vars are values for the request's variables in this step. They may
	// use variables and references to earlier steps.
	Vars map[string]string `yaml:"vars,omitempty" json:"vars,omitempty"`
	// Assert are assertions in `run --assert` form (status=201).
	Assert []string `yaml:"assert,omitempty" json:"assert,omitempty"`
}

var stepIDPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// Load reads and checks the flow file at path.
func Load(path string) (*Flow, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read flow: %w", err)
	}
	return Parse(data)
}

// Parse reads and checks a flow. Unknown fields are errors, so a typo does
// not silently drop a step's vars or assertions.
func Parse(data []byte) (*Flow, error) {
	var f Flow
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("invalid flow: %w", err)
	}
	if err := f.Check(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Check reports the first problem with f that can be found without running
// it: missing names, duplicate or malformed step ids, assertions that do
// not parse, and references to unknown or later steps.
func (f *Flow) Check() error {
	if strings.TrimSpace(f.Name) == "" {
		return fmt.Errorf("invalid flow: name is required")
	}
	if len(f.Steps) == 0 {
		return fmt.Errorf("invalid flow %q: no steps", f.Name)
	}
	index := make(map[string]int, len(f.Steps))
	for i, step := range f.Steps {
		if !stepIDPattern.MatchString(step.ID) {
			return fmt.Errorf("invalid flow %q: step %d: id %q must be letters, digits, _ or -, starting with a letter or _", f.Name, i+1, step.ID)
		}
		if _, dup := index[step.ID]; dup {
			return fmt.Errorf("invalid flow %q: step id %q is used twice", f.Name, step.ID)
		}
		index[step.ID] = i
		if strings.TrimSpace(step.Request) == "" {
			return fmt.Errorf("invalid flow %q: step %q: request is required", f.Name, step.ID)
		}
		if _, err := assertions.NewCLIParser().ParseSlice(step.Assert); err != nil {
			return fmt.Errorf("invalid flow %q: step %q: %w", f.Name, step.ID, err)
		}
	}
	for i, step := range f.Steps {
		for _, key := range sortedKeys(step.Vars) {
			for _, name := range template.ExtractVarNames(step.Vars[key]) {
				ref, ok := ParseRef(name)
				if !ok {
					if looksLikeRef(name) {
						return fmt.Errorf("invalid flow %q: step %q, var %s: %q is not a reference; use STEP.status, STEP.header.NAME, STEP.body or STEP.body.PATH", f.Name, step.ID, key, name)
					}
					continue // a variable
				}
				at, known := index[ref.Step]
				switch {
				case !known:
					if looksLikeRef(name) {
						return fmt.Errorf("invalid flow %q: step %q, var %s: no step %q", f.Name, step.ID, key, ref.Step)
					}
				case at >= i:
					return fmt.Errorf("invalid flow %q: step %q, var %s: step %q does not run before it", f.Name, step.ID, key, ref.Step)
				}
			}
		}
	}
	return nil
}

// StepIndex returns the index of the step with id, or -1.
func (f *Flow) StepIndex(id string) int {
	for i, step := range f.Steps {
		if step.ID == id {
			return i
		}
	}
	return -1
}

// Refs returns the references to earlier steps in step's vars, by
// placeholder name.
func (f *Flow) Refs(step Step) map[string]Ref {
	refs := make(map[string]Ref)
	for _, value := range step.Vars {
		for _, name := range template.ExtractVarNames(value) {
			if ref, ok := ParseRef(name); ok && f.StepIndex(ref.Step) >= 0 {
				refs[name] = ref
			}
		}
	}
	return refs
}

// Ref is a reference to part of a step's response.
type Ref struct {
	Step string
	// Kind is "status", "header" or "body".
	Kind string
	// Arg is the header name, or the body path ("" for the whole body,
	// otherwise a JSON path such as $.data.id or $[0]).
	Arg string
}

// ParseRef parses a reference name: STEP.status, STEP.header.NAME,
// STEP.body or STEP.body.PATH (also STEP.body[0].id).
func ParseRef(name string) (Ref, bool) {
	step, rest, ok := strings.Cut(name, ".")
	if !ok || !stepIDPattern.MatchString(step) {
		return Ref{}, false
	}
	switch {
	case rest == "status":
		return Ref{Step: step, Kind: "status"}, true
	case strings.HasPrefix(rest, "header.") && len(rest) > len("header."):
		return Ref{Step: step, Kind: "header", Arg: rest[len("header."):]}, true
	case rest == "body":
		return Ref{Step: step, Kind: "body"}, true
	case strings.HasPrefix(rest, "body.") && len(rest) > len("body."):
		return Ref{Step: step, Kind: "body", Arg: "$." + rest[len("body."):]}, true
	case strings.HasPrefix(rest, "body["):
		return Ref{Step: step, Kind: "body", Arg: "$" + rest[len("body"):]}, true
	}
	return Ref{}, false
}

// looksLikeRef reports whether name is shaped like a reference to a step
// (WORD.status, WORD.header..., WORD.body...), so a typo in a step id or
// kind is reported rather than taken for a variable.
func looksLikeRef(name string) bool {
	_, rest, ok := strings.Cut(name, ".")
	if !ok {
		return false
	}
	kind, _, _ := strings.Cut(rest, ".")
	kind, _, _ = strings.Cut(kind, "[")
	switch kind {
	case "status", "header", "headers", "body":
		return true
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
