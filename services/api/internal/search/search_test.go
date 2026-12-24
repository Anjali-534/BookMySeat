package search

import "testing"

func TestNormalise(t *testing.T) {
	cases := map[string]string{
		"  Laugh-Track!! ": "laugh track",
		"SPICE   Route":    "spice route",
		"'; DROP TABLE x":  "drop table x",
		"a:* | b & !c":     "a b c",
		"Café 21":          "café 21",
		"   ":              "",
	}
	for in, want := range cases {
		if got := Normalise(in); got != want {
			t.Errorf("Normalise(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrefixQuery(t *testing.T) {
	if got := PrefixQuery("laugh tra"); got != "laugh:* & tra:*" {
		t.Fatalf("got %q", got)
	}
	if got := PrefixQuery("dune"); got != "dune:*" {
		t.Fatalf("got %q", got)
	}
}
