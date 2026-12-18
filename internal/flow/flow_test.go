package flow

import (
	"strings"
	"testing"
)

const checkout = `
name: checkout
steps:
  - id: login
    request: auth-login
  - id: order
    request: create-order
    vars:
      token: "Bearer {{login.body.access_token}}"
      amount: "{{amount}}"
    assert: ["status=201"]
  - id: pay
    request: pay-order
    vars:
      orderId: "{{order.body.data.items[0].id}}"
      loc: "{{order.header.Location}}"
      code: "{{order.status}}"
`

func TestParseReadsStepsAndRefs(t *testing.T) {
	f, err := Parse([]byte(checkout))
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "checkout" || len(f.Steps) != 3 || f.Steps[1].Assert[0] != "status=201" {
		t.Fatalf("flow = %+v", f)
	}
	refs := f.Refs(f.Steps[2])
	want := map[string]Ref{
		"order.body.data.items[0].id": {Step: "order", Kind: "body", Arg: "$.data.items[0].id"},
		"order.header.Location":       {Step: "order", Kind: "header", Arg: "Location"},
		"order.status":                {Step: "order", Kind: "status"},
	}
	if len(refs) != len(want) {
		t.Fatalf("refs = %+v", refs)
	}
	for name, ref := range want {
		if refs[name] != ref {
			t.Errorf("ref %s = %+v, want %+v", name, refs[name], ref)
		}
	}
	if got := f.Refs(f.Steps[1]); len(got) != 1 {
		t.Fatalf("{{amount}} is a variable, not a reference: %+v", got)
	}
}

func TestParseRejects(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"no name", "steps: [{id: a, request: r}]", "name is required"},
		{"no steps", "name: x", "no steps"},
		{"bad id", "name: x\nsteps: [{id: 1a, request: r}]", "id \"1a\""},
		{"dup id", "name: x\nsteps: [{id: a, request: r}, {id: a, request: s}]", "used twice"},
		{"no request", "name: x\nsteps: [{id: a}]", "request is required"},
		{"unknown field", "name: x\nsteps: [{id: a, request: r, varz: {}}]", "varz"},
		{"bad assert", "name: x\nsteps: [{id: a, request: r, assert: [\"nonsense\"]}]", "step \"a\""},
		{"later step", "name: x\nsteps: [{id: a, request: r, vars: {v: '{{b.body.id}}'}}, {id: b, request: s}]", "does not run before"},
		{"self", "name: x\nsteps: [{id: a, request: r, vars: {v: '{{a.status}}'}}]", "does not run before"},
		{"unknown step", "name: x\nsteps: [{id: a, request: r}, {id: b, request: s, vars: {v: '{{logn.body.id}}'}}]", "no step \"logn\""},
		{"bad kind", "name: x\nsteps: [{id: a, request: r}, {id: b, request: s, vars: {v: '{{a.headers.X}}'}}]", "not a reference"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestOutputValue(t *testing.T) {
	o := Output{
		Status:  201,
		Headers: map[string][]string{"Location": {"/orders/9"}, "Set-Cookie": {"sid=abc"}},
		Body:    []byte(`{"data":{"id":9,"name":"x","token":"tok-test-777","none":null},"list":[{"id":"a"}]}`),
		Secrets: []string{"tok-test-777"},
	}
	for _, tc := range []struct {
		ref    string
		want   string
		secret bool
	}{
		{"order.status", "201", false},
		{"order.body.data.id", "9", false},
		{"order.body.data.name", "x", false},
		{"order.body.list[0].id", "a", false},
		{"order.body.data.token", "tok-test-777", true},
		{"order.body.data", `{"id":9,"name":"x","none":null,"token":"tok-test-777"}`, true},
		{"order.header.location", "/orders/9", false},
		{"order.header.Set-Cookie", "sid=abc", true},
	} {
		ref, ok := ParseRef(tc.ref)
		if !ok {
			t.Fatalf("ParseRef(%q) failed", tc.ref)
		}
		got, secret, err := o.Value(ref)
		if err != nil || got != tc.want || secret != tc.secret {
			t.Errorf("%s = %q secret=%v err=%v; want %q secret=%v", tc.ref, got, secret, err, tc.want, tc.secret)
		}
	}
	for _, missing := range []string{"order.body.data.none", "order.body.nope", "order.header.X-None"} {
		ref, _ := ParseRef(missing)
		if _, _, err := o.Value(ref); err == nil {
			t.Errorf("%s: want an error for a missing value", missing)
		}
	}
	ref, _ := ParseRef("order.body.id")
	if _, _, err := (Output{Body: []byte("not json")}).Value(ref); err == nil {
		t.Error("a path into a body that is not JSON is an error")
	}
}
