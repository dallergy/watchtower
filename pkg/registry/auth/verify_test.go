package auth

import (
	"testing"
)

func TestParseRateLimitHeader(t *testing.T) {
	cases := []struct {
		value  string
		count  int
		window string
	}{
		{"100;w=21600", 100, "6h"},
		{"200;w=3600", 200, "1h"},
		{"76;w=90", 76, "90s"},
		{"10", 10, ""},
		{"", -1, ""},
		{"abc;w=60", -1, ""},
	}
	for _, c := range cases {
		count, window := parseRateLimitHeader(c.value)
		if count != c.count || window != c.window {
			t.Errorf("parseRateLimitHeader(%q) = %d, %q; want %d, %q", c.value, count, window, c.count, c.window)
		}
	}
}
