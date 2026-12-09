package plugin

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// A delay is whole minutes between the planned and the expected time, early ones negative. CONTROL: no time, no delay.
func TestADelayInMinutes(t *testing.T) {
	for _, c := range []struct {
		a, b string
		m    int
		ok   bool
	}{{"2026-12-10T08:27:00Z", "2026-12-10T08:31:00Z", 4, true}, {"2026-12-10T09:27:00+01:00", "2026-12-10T08:27:00Z", 0, true},
		{"2026-12-10T08:27:00Z", "2026-12-10T08:25:20Z", -2, true}, {"", "2026-12-10T08:25:20Z", 0, false}} {
		if m, ok := delay(c.a, c.b); m != c.m || ok != c.ok {
			t.Errorf("delay(%q, %q) = %d, %v", c.a, c.b, m, ok)
		}
	}
	if isTime("tomorrow 8") || !isTime("2026-12-10T08:00:00+01:00") {
		t.Error("CONTROL: what a time is")
	}
}

// Its strings are JSON's, its queries' values escaped.
func TestItsStringsAndQueries(t *testing.T) {
	for _, s := range []string{`Altstadt "Markt"`, "a\nb\\c\x01", "München Hbf", "bad \xff byte"} {
		var back string
		if err := json.Unmarshal(appendStr(nil, s), &back); err != nil || back != strings.ToValidUTF8(s, "�") {
			t.Errorf("%q: %q, %v", s, back, err)
		}
	}
	if got := queryEscape("xx-TEST_xx:1000:1 ä&"); got != "xx-TEST_xx%3A1000%3A1%20%C3%A4%26" {
		t.Error(got)
	}
	if clip("häää", 2) != "h…" {
		t.Error(clip("häää", 2))
	}
}

// plugin.yaml's version is the one its User-Agent says.
func TestItsVersionIsItsManifests(t *testing.T) {
	b, err := os.ReadFile("../plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\nversion: "+Version+"\n") {
		t.Errorf("plugin.yaml's version is not %s", Version)
	}
}
