package redact

import (
	"strings"
	"testing"
)

func TestResponseMasksJSONPaths(t *testing.T) {
	body := `{"data":{"user":"sa-1","password":"otp-1","keys":[{"v":"k1"},{"v":"k2"}],"n":42},"items":["a","b"]}`
	got, _, values := Response(body, nil, []string{"jsonpath:$.data.password", "jsonpath:$.data.keys[*].v", "jsonpath:$['data'].n", "jsonpath:$.items[-1]", "jsonpath:$.nope"})
	for _, leaked := range []string{"otp-1", "k1", "k2", "42", `"b"`} {
		if strings.Contains(got, leaked) {
			t.Errorf("%s left in %s", leaked, got)
		}
	}
	if !strings.Contains(got, `"user":"sa-1"`) || !strings.Contains(got, `"a"`) {
		t.Errorf("other fields must stay: %s", got)
	}
	if strings.Join(values, ",") != "otp-1,k1,k2,42,b" {
		t.Errorf("values = %v", values)
	}
}

func TestResponseKeepsLayoutAndMasksHeaders(t *testing.T) {
	body := "{\n  \"token\": \"t-1\",\n  \"url\": \"a<b\"\n}"
	got, headers, values := Response(body, map[string][]string{"Set-Cookie": {"sid=s-1"}, "X-Other": {"x"}}, []string{"jsonpath:$.token", "header:set-cookie"})
	if got != "{\n  \"token\": \"*****\",\n  \"url\": \"a<b\"\n}" {
		t.Errorf("body = %q", got)
	}
	if headers["Set-Cookie"][0] != Mask || headers["X-Other"][0] != "x" {
		t.Errorf("headers = %v", headers)
	}
	if strings.Join(values, ",") != "t-1,sid=s-1" && strings.Join(values, ",") != "sid=s-1,t-1" {
		t.Errorf("values = %v", values)
	}
}

func TestResponseMasksWholeNonJSONBody(t *testing.T) {
	got, _, values := Response("password=otp-1", nil, []string{"jsonpath:$.password"})
	if got != Mask || len(values) != 1 || values[0] != "password=otp-1" {
		t.Errorf("got %q %v", got, values)
	}
	if got, _, _ := Response("", nil, []string{"jsonpath:$.a"}); got != "" {
		t.Errorf("empty body = %q", got)
	}
}

func TestValidResponseRule(t *testing.T) {
	for _, ok := range []string{"jsonpath:$.a", "jsonpath:$.a[0].b", "jsonpath:$['a b']", "jsonpath:$.a[*]", "header:Set-Cookie"} {
		if err := ValidResponseRule(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"jsonpath:$", "jsonpath:a.b", "jsonpath:$.a[", "header:", "regex:x", "$.a"} {
		if err := ValidResponseRule(bad); err == nil {
			t.Errorf("%s should be invalid", bad)
		}
	}
}
