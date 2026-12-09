// The module in Nina's own module host (nina-live wasmplug), as she loads it: its tools called as her tasks call
// them, the timetable service's answers served from the plugin's invented testdata. NINA_TRAVEL_LIVE=1: the real
// service too, three requests (TestTheRealService).
package moduletest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nina-ai-dev/nina-live/wasmplug"
	"github.com/nina-ai-dev/nina-travel-plugin/plugin"
)

var wasm []byte

// TestMain builds the module with plain Go for wasip1 (NINA_TEST_WASM: a module built already, as CI's TinyGo one).
func TestMain(m *testing.M) {
	if f := os.Getenv("NINA_TEST_WASM"); f != "" {
		var err error
		if wasm, err = os.ReadFile(f); err != nil {
			panic(err)
		}
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "ntp-wasm")
	if err != nil {
		panic(err)
	}
	out := filepath.Join(dir, "nina-travel.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, "../cmd/nina-travel")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		panic("building the module: " + err.Error())
	}
	if wasm, err = os.ReadFile(out); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// service: the timetable service's answers from testdata, by what the URL contains (the first that matches, in
// order); every request and its User-Agent kept.
type service struct {
	files [][2]string
	code  int
	reqs  []string
	agent []string
}

func (s *service) RoundTrip(r *http.Request) (*http.Response, error) {
	s.reqs = append(s.reqs, r.Method+" "+r.URL.String())
	s.agent = append(s.agent, r.Header.Get("User-Agent"))
	for _, f := range s.files {
		if strings.Contains(r.URL.String(), f[0]) {
			b, err := os.ReadFile(filepath.Join("..", "plugin", "testdata", f[1]))
			if err != nil {
				return nil, err
			}
			code := 200
			if s.code != 0 {
				code = s.code
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}, Request: r}, nil
		}
	}
	return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("no such thing")), Header: http.Header{}, Request: r}, nil
}

func invented() *service {
	return &service{files: [][2]string{{"geocode?type=STOP&numResults=1&text=Neustadt", "geocode-neustadt.json"},
		{"geocode?type=STOP&numResults=1&text=Nowhere", "geocode-none.json"}, {"/api/v1/geocode", "geocode.json"},
		{"fromPlace=xx-LATE", "plan-late.json"}, {"/api/v6/plan", "plan.json"}, {"/api/v6/stoptimes", "stoptimes.json"}}}
}

func load(t *testing.T, out http.RoundTripper, config string) (*wasmplug.Plugin, *bytes.Buffer) {
	t.Helper()
	data := t.TempDir()
	if config != "" {
		os.WriteFile(filepath.Join(data, "config"), []byte(config), 0o600)
	}
	var log bytes.Buffer
	p, err := wasmplug.Load(context.Background(), wasm, wasmplug.Config{Name: "travel", Data: data, Out: out, Log: &log, Tick: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(context.Background()) })
	return p, &log
}

type stop struct{ Name, ID, TZ, Platform string }

type disruption struct{ Head, Text, Effect string }

type answer struct {
	Stops []struct {
		ID, Name, In, Country, TZ string
		Lat, Lon                  float64
		Means                     []string
	}
	Journeys []struct {
		Journey                   int
		Departs, Arrives, Planned string
		Disrupted                 bool
		Disruption                string
		Minutes, Changes          int
		Legs                      []struct {
			Means, Line, Direction, Carrier, Trip string
			From, To                              stop
			Departs, Arrives                      string
			Delay                                 *int `json:"delay_minutes"`
			Cancelled                             bool
			Walk                                  int `json:"walk_metres"`
			Disruptions                           []disruption
		}
	}
	Departures []struct {
		Means, Line, Direction, Carrier, Planned, Expected, Platform string
		Delay                                                        *int `json:"delay_minutes"`
		Cancelled                                                    bool
		Disruptions                                                  []disruption
	}
	Held *struct {
		Runs, Disrupted     bool
		Disruption, Arrives string
		Changes             []string
	}
	Stop, TZ, Times, Source string
}

func call(t *testing.T, p *wasmplug.Plugin, tool, args string) answer {
	t.Helper()
	b, err := p.Tool(context.Background(), []byte(tool), []byte(args))
	if err != nil {
		t.Fatalf("%s %s: %v", tool, args, err)
	}
	var a answer
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatalf("%s: not JSON: %v: %s", tool, err, b)
	}
	if !strings.Contains(a.Source, "transitous.org/sources") {
		t.Errorf("%s: its source not named: %q", tool, a.Source)
	}
	return a
}

// Stops by name: each with its id, its town and the means that call there. CONTROL: no name, no request.
func TestStopsByName(t *testing.T) {
	s := invented()
	p, _ := load(t, s, "")
	a := call(t, p, "travel_stops", `{"text": "Altstadt", "top": 2}`)
	if len(a.Stops) != 2 || a.Stops[0].ID != "xx-TEST_xx:1000:1" || a.Stops[0].Name != "Altstadt Hbf" || a.Stops[0].In != "Altstadt" ||
		a.Stops[0].TZ != "Europe/Berlin" || a.Stops[0].Lat != 50.1 || len(a.Stops[0].Means) != 3 || a.Stops[0].Means[0] != "highspeed_rail" ||
		a.Stops[1].Name != `Altstadt "Markt"` || a.Stops[1].In != "" {
		t.Errorf("stops: %+v", a.Stops)
	}
	if b, _ := p.Tool(context.Background(), []byte("travel_stops"), []byte(`{"text": "Altstadt", "top": 2}`)); !strings.Contains(string(b), `"lat":50.10000,"lon":10.20000`) {
		t.Errorf("its degrees as written: %s", b)
	}
	s.reqs = s.reqs[:1]
	if len(s.reqs) != 1 || s.reqs[0] != "GET https://api.transitous.org/api/v1/geocode?type=STOP&numResults=2&text=Altstadt" {
		t.Errorf("asked: %v", s.reqs)
	}
	if _, err := p.Tool(context.Background(), []byte("travel_stops"), []byte(`{"text": " "}`)); err == nil || len(s.reqs) != 1 {
		t.Errorf("CONTROL: stops without a name: %v, asked %v", err, s.reqs)
	}
}

// Journeys between two stops, by name or id: its legs in the field's terms (a late train with its platform and what
// is reported against it, a walk with its distance, a cancelled train), each request under the plugin's own name.
// CONTROL: a place nobody finds, a time that is none and a tool it has not are refused; nothing is planned for them.
func TestJourneysWithTheirLegs(t *testing.T) {
	s := invented()
	p, log := load(t, s, "")
	a := call(t, p, "travel_journeys", `{"from_id": "xx-TEST_xx:1000:1", "to": "Neustadt", "at": "2026-12-10T09:00:00+01:00", "arrive_by": true, "top": 2}`)
	want := []string{"GET https://api.transitous.org/api/v1/geocode?type=STOP&numResults=1&text=Neustadt",
		"GET https://api.transitous.org/api/v6/plan?fromPlace=xx-TEST_xx%3A1000%3A1&toPlace=xx-TEST_xx%3A2000%3A1&numItineraries=2&maxItineraries=2&time=2026-12-10T09%3A00%3A00%2B01%3A00&arriveBy=true"}
	if strings.Join(s.reqs, "\n") != strings.Join(want, "\n") {
		t.Errorf("asked:\n%s", strings.Join(s.reqs, "\n"))
	}
	for _, ua := range s.agent {
		if ua != plugin.UserAgent || !strings.HasPrefix(ua, "nina-travel-plugin/"+plugin.Version+" (+https://") {
			t.Errorf("its User-Agent: %q", ua)
		}
	}
	if len(a.Journeys) != 2 {
		t.Fatalf("journeys: %+v", a)
	}
	j := a.Journeys[0]
	if j.Journey != 1 || j.Departs != "2026-12-10T08:27:00Z" || j.Arrives != "2026-12-10T09:58:00Z" || j.Minutes != 91 || j.Changes != 1 || len(j.Legs) != 3 {
		t.Fatalf("the first journey: %+v", j)
	}
	l := j.Legs[0]
	if l.Means != "highspeed_rail" || l.Line != "TX 597" || l.Direction != "Südhafen" || l.Carrier != "Testbahn AG" ||
		l.From != (stop{"Altstadt Hbf", "xx-TEST_xx:1000:1", "Europe/Berlin", "9"}) || l.To.Platform != "2" ||
		l.Departs != "2026-12-10T08:31:00Z" || l.Delay == nil || *l.Delay != 4 || l.Cancelled ||
		len(l.Disruptions) != 1 || l.Disruptions[0].Head != "Works near Mittelstadt" || l.Disruptions[0].Effect != "SIGNIFICANT_DELAYS" ||
		!strings.Contains(l.Disruptions[0].Text, "<b>until Friday</b>") {
		t.Errorf("the train: %+v", l)
	}
	if w := j.Legs[1]; w.Means != "walk" || w.Walk != 213 || w.Line != "" || w.Delay != nil {
		t.Errorf("the walk: %+v", w)
	}
	if b := j.Legs[2]; b.Means != "bus" || b.Line != "Bus 40" || b.Delay != nil || b.To.Name != "Neustadt Bahnhof" {
		t.Errorf("the bus (no live data: no delay said): %+v", b)
	}
	if c := a.Journeys[1].Legs[0]; !c.Cancelled || c.Delay == nil || *c.Delay != 0 || c.From.Platform != "3" {
		t.Errorf("the cancelled train: %+v", c)
	}
	n := len(s.reqs)
	for _, bad := range []string{`{"from": "Nowhere", "to": "Neustadt"}`, `{"from": "Altstadt"}`, `{"from": "Altstadt", "to": "Neustadt", "at": "tomorrow 8"}`} {
		if _, err := p.Tool(context.Background(), []byte("travel_journeys"), []byte(bad)); err == nil {
			t.Errorf("CONTROL: %s taken", bad)
		}
	}
	for _, r := range s.reqs[n:] {
		if strings.Contains(r, "/plan") {
			t.Errorf("CONTROL: planned for a refused request: %s", r)
		}
	}
	if !strings.Contains(log.String(), `no stop found for "Nowhere"`) {
		t.Errorf("her log: %s", log)
	}
	if _, err := p.Tool(context.Background(), []byte("travel_reserve"), []byte(`{}`)); err == nil {
		t.Error("CONTROL: a tool it has not")
	}
}

// A journey held (nina-narratives ontology/fields/travel.yaml watch:): asked again with its rides' trip ids and its
// planned leaving time, the answer says whether it still runs as it was, why it is disrupted in the carrier's terms
// (a ride cancelled, a change no longer reached, no longer offered), when it arrives and when its later rides leave.
// CONTROLS: a journey asked for without trips has no held; trips without a time are refused before any request.
func TestAJourneyHeldIsReadAgain(t *testing.T) {
	s := invented()
	p, _ := load(t, s, "")
	a := call(t, p, "travel_journeys", `{"from_id": "xx-TEST_xx:1000:1", "to_id": "xx-TEST_xx:2000:1"}`)
	if a.Held != nil || a.Journeys[0].Planned != "2026-12-10T08:27:00Z" || a.Journeys[0].Legs[0].Trip != "t1" || a.Journeys[0].Disrupted {
		t.Fatalf("CONTROL: an ordinary answer: %+v", a)
	}
	if j := a.Journeys[1]; !j.Disrupted || !strings.Contains(j.Disruption, "is cancelled") {
		t.Errorf("the cancelled one is disrupted: %+v", j)
	}
	a = call(t, p, "travel_journeys", `{"from_id": "xx-TEST_xx:1000:1", "to_id": "xx-TEST_xx:2000:1", "at": "2026-12-10T08:27:00Z", "trips": ["t1"]}`)
	if h := a.Held; h == nil || !h.Runs || h.Disrupted || h.Arrives != "2026-12-10T09:58:00Z" || len(h.Changes) != 1 || h.Changes[0] != "2026-12-10T09:30:00Z" || len(a.Journeys) != 1 {
		t.Fatalf("it runs as it was: %+v %+v", a.Held, a.Journeys)
	}
	if !strings.Contains(s.reqs[len(s.reqs)-1], "numItineraries=5") {
		t.Errorf("looked for among few: %s", s.reqs[len(s.reqs)-1])
	}
	a = call(t, p, "travel_journeys", `{"from_id": "xx-TEST_xx:1000:1", "to_id": "xx-TEST_xx:2000:1", "at": "2026-12-10T08:27:00Z", "trips": "t9"}`)
	if h := a.Held; h == nil || h.Runs || !h.Disrupted || !strings.Contains(h.Disruption, "no longer runs") || len(a.Journeys) != 2 {
		t.Fatalf("no longer offered: %+v %d", a.Held, len(a.Journeys))
	}
	a = call(t, p, "travel_journeys", `{"from_id": "xx-LATE", "to_id": "xx-TEST_xx:2000:1", "at": "2026-12-10T08:27:00Z", "trips": ["t1", "t2"]}`)
	if h := a.Held; h == nil || !h.Runs || !h.Disrupted || h.Disruption != "the walk arrives at Mittelstadt Busbahnhof at 09:24 UTC, after Bus 40 from Mittelstadt Busbahnhof leaves at 09:22 UTC: the change is no longer reached" {
		t.Fatalf("a change no longer reached: %+v", a.Held)
	}
	n := len(s.reqs)
	if _, err := p.Tool(context.Background(), []byte("travel_journeys"), []byte(`{"from_id": "a", "to_id": "b", "trips": ["t1"]}`)); err == nil || len(s.reqs) != n {
		t.Errorf("CONTROL: trips without a time: %v, %d requests", err, len(s.reqs)-n)
	}
}

// The next departures from a stop: planned and, reported live, expected with its delay; a cancelled run; what is
// reported against the stop. CONTROL: the service refusing is said, with its status.
func TestDeparturesFromAStop(t *testing.T) {
	s := invented()
	p, _ := load(t, s, "")
	a := call(t, p, "travel_departures", `{"stop": "Altstadt"}`)
	if len(a.Departures) != 2 || a.Stop != "Altstadt Hbf" || a.TZ != "Europe/Berlin" {
		t.Fatalf("departures: %+v", a)
	}
	d := a.Departures[0]
	if d.Means != "suburban" || d.Line != "S3" || d.Direction != "Ostend" || d.Planned != "2026-12-09T13:26:00Z" || d.Expected != "2026-12-09T13:32:00Z" ||
		d.Delay == nil || *d.Delay != 6 || d.Platform != "15" || d.Cancelled || len(d.Disruptions) != 1 || d.Disruptions[0].Head != "Lift out of order" {
		t.Errorf("the S-Bahn: %+v", d)
	}
	if b := a.Departures[1]; !b.Cancelled || b.Expected != "" || b.Delay != nil {
		t.Errorf("the cancelled bus (no live data: nothing expected): %+v", b)
	}
	if got := s.reqs[len(s.reqs)-1]; got != "GET https://api.transitous.org/api/v6/stoptimes?withAlerts=true&n=5&stopId=xx-TEST_xx%3A1000%3A1" {
		t.Errorf("asked: %s", got)
	}
	s.code = 429
	if _, err := p.Tool(context.Background(), []byte("travel_departures"), []byte(`{"stop_id": "x"}`)); err == nil || !strings.Contains(err.Error(), "answered 429") {
		t.Errorf("CONTROL: the service refusing: %v", err)
	}
}

// It stays light on the community's service: no more journeys asked in a day than its limit, said plainly.
// Another MOTIS server from its settings. CONTROL: stops are still found past the limit.
func TestItStaysLightOnTheService(t *testing.T) {
	s := invented()
	s.files = append([][2]string{{"geocode?type=STOP&numResults=1&text=Neustadt", "geocode-neustadt.json"}}, s.files...)
	p, _ := load(t, s, `{"base": "https://motis.example.org/"}`)
	args := []byte(`{"from_id": "a", "to_id": "b", "top": 1}`)
	for i := 0; i < plugin.PlansADay; i++ {
		if _, err := p.Tool(context.Background(), []byte("travel_journeys"), args); err != nil {
			t.Fatalf("journey %d: %v", i+1, err)
		}
	}
	if !strings.HasPrefix(s.reqs[0], "GET https://motis.example.org/api/v6/plan?") {
		t.Errorf("its settings' server: %s", s.reqs[0])
	}
	n := len(s.reqs)
	if _, err := p.Tool(context.Background(), []byte("travel_journeys"), args); err == nil || !strings.Contains(err.Error(), "no more journeys asked today") || len(s.reqs) != n {
		t.Errorf("past its limit: %v, asked %d more", err, len(s.reqs)-n)
	}
	if _, err := p.Tool(context.Background(), []byte("travel_stops"), []byte(`{"text": "Altstadt"}`)); err != nil {
		t.Errorf("CONTROL: stops past the journeys' limit: %v", err)
	}
}

// NINA_TRAVEL_LIVE=1: the real service, three requests in all.
func TestTheRealService(t *testing.T) {
	if os.Getenv("NINA_TRAVEL_LIVE") == "" {
		t.Skip("NINA_TRAVEL_LIVE=1 asks Transitous itself")
	}
	p, log := load(t, nil, "")
	st := call(t, p, "travel_stops", `{"text": "Leipzig Hbf", "top": 1}`)
	if len(st.Stops) != 1 {
		t.Fatalf("stops: %+v (log %s)", st, log)
	}
	j := call(t, p, "travel_journeys", `{"from": "Berlin Hbf", "to_id": "`+st.Stops[0].ID+`", "top": 1}`)
	if len(j.Journeys) == 0 || len(j.Journeys[0].Legs) == 0 {
		t.Fatalf("journeys: %+v (log %s)", j, log)
	}
	t.Logf("%s → %s, %d min, %d changes, %d legs; first: %+v", j.Journeys[0].Departs, j.Journeys[0].Arrives, j.Journeys[0].Minutes, j.Journeys[0].Changes, len(j.Journeys[0].Legs), j.Journeys[0].Legs[0])
}
