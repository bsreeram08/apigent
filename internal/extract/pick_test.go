package extract

import "testing"

func TestPick(t *testing.T) {
	body := []byte(`{"data":{"id":"ord_1","amount":12345678901234567890,"items":[{"sku":"a"}],"note":null,"ok":true}}`)
	headers := map[string][]string{"Location": {"/orders/9"}}
	for _, tc := range []struct {
		expr, want, text string
	}{
		{"$.data.id", `"ord_1"`, "ord_1"},
		{"data.id", `"ord_1"`, "ord_1"},
		{"jsonpath:$.data.id", `"ord_1"`, "ord_1"},
		{"$.data.amount", `12345678901234567890`, "12345678901234567890"},
		{"$.data.items[0]", `{"sku":"a"}`, `{"sku":"a"}`},
		{"$.data.ok", `true`, "true"},
		{"$.data.note", `null`, "null"},
		{"$.data.missing", `null`, "null"},
		{"$.data.items[5]", `null`, "null"},
		{"$", string(`{"data":{"amount":12345678901234567890,"id":"ord_1","items":[{"sku":"a"}],"note":null,"ok":true}}`), ""},
		{"header:location", `"/orders/9"`, "/orders/9"},
		{"header:X-Missing", `null`, "null"},
	} {
		got, err := Pick(body, headers, tc.expr)
		if err != nil {
			t.Fatalf("Pick(%q): %v", tc.expr, err)
		}
		if string(got) != tc.want {
			t.Errorf("Pick(%q) = %s, want %s", tc.expr, got, tc.want)
		}
		if tc.text != "" && PickText(got) != tc.text {
			t.Errorf("PickText(%q) = %s, want %s", tc.expr, PickText(got), tc.text)
		}
	}
}

func TestPickErrors(t *testing.T) {
	for _, tc := range []struct {
		body, expr string
	}{
		{`not json`, "$.id"},
		{``, "$.id"},
		{`{"a":1}`, "$[0]"},
		{`{"a":"x"}`, "$.a.b"},
		{`{}`, "header:"},
	} {
		if _, err := Pick([]byte(tc.body), nil, tc.expr); err == nil {
			t.Errorf("Pick(%q, %q) should fail", tc.body, tc.expr)
		}
	}
}
