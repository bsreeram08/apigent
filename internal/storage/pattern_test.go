package storage

import (
	"testing"

	"github.com/bsreeram08/apigent/pkg/types"
)

func TestMatchesPattern(t *testing.T) {
	req := &types.SavedRequest{
		Name:    "amex PROD create order",
		Folder:  "online/amex",
		URL:     "https://api.example.com/orders",
		Headers: []types.Header{{Key: "X-Merchant-Id", Value: "M-4242"}},
	}
	for pattern, want := range map[string]bool{
		"order":           true,
		"example.com":     true,
		"M-4242":          true,
		"m-4242":          true, // case-insensitive
		"prod":            true,
		"AMEX":            true,
		"amex prod":       true, // every term, any order
		"prod   amex":     true,
		"online":          true, // folder
		"amex m-4242":     true, // terms may match different fields
		"amex beta":       false,
		"nope":            false,
		"":                true,
		"   ":             true,
		"orders/example":  false,
		"api.example.com": true,
	} {
		if got := MatchesPattern(req, pattern); got != want {
			t.Errorf("MatchesPattern(%q) = %v, want %v", pattern, got, want)
		}
	}
}
