// Package plugin is Nina's travel plugin: stops, journeys and departures of public transport, read from Transitous
// (api.transitous.org: the community's MOTIS server over open timetables, no key). It answers in the terms of her
// ontology's travel field (nina-narratives ontology/fields/travel.yaml): stop, journey, leg, departure, disruption.
// It only reads: it reserves nothing.
package plugin

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Version is plugin.yaml's (the release checks the tag against plugin.yaml; a test checks this against it).
const Version = "0.2.0"

// UserAgent names the client as Transitous's usage policy asks: application, version, a way of contact.
const UserAgent = "nina-travel-plugin/" + Version + " (+https://github.com/nina-ai-dev/nina-travel-plugin)"

// Source is the attribution each answer carries (Transitous's policy; its sources include OpenStreetMap).
const Source = "Transitous, https://transitous.org/sources/ (timetables of its sources; OpenStreetMap contributors)"

// Base is Transitous's API (settings: base, for another MOTIS 2 server).
const Base = "https://api.transitous.org"

// PlansADay: the journeys asked in a day at most (Transitous: more than 720 /plan a day needs its consent).
const PlansADay = 300

// Host is Nina's facilities as the plugin uses them.
type Host interface {
	HTTP(req, o []byte) (status, n int, err error)
	JSON(doc []byte, path string, o []byte) (int, error)
	ConfigGet(o []byte) (int, error)
	Log(line string)
	Now() time.Time
}

type Plugin struct {
	H Host

	base  string
	buf   []byte // a service's answer: made once
	sub   []byte // one member of it (a journey, a departure)
	val   []byte // one value
	out   []byte
	day   int64 // the day (UTC) plans counts
	plans int
}

const (
	maxAnswer = 768 << 10
	maxMember = 256 << 10
)

// Start reads its settings.
func (p *Plugin) Start() error {
	p.buf, p.sub, p.val = make([]byte, maxAnswer), make([]byte, maxMember), make([]byte, 4<<10)
	p.base = Base
	if n, err := p.H.ConfigGet(p.buf); err == nil && n > 0 {
		doc := append([]byte(nil), p.buf[:n]...)
		if v, ok := p.get(doc, "base"); ok && strings.TrimSpace(v) != "" {
			v = strings.TrimRight(strings.TrimSpace(v), "/")
			if !strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "http://") {
				return errors.New("base is not an http(s) address")
			}
			p.base = v
		}
	}
	return nil
}

// Tick: nothing on a schedule.
func (p *Plugin) Tick(time.Time) {}

// UI: no card.
func (p *Plugin) UI(method, path string, body []byte) (int, []byte) {
	return 404, []byte("no route " + path)
}

// Tool: travel_stops, travel_journeys, travel_departures.
func (p *Plugin) Tool(name string, args []byte) (string, error) {
	var err error
	switch name {
	case "travel_stops":
		err = p.stops(args)
	case "travel_journeys":
		err = p.journeys(args)
	case "travel_departures":
		err = p.departures(args)
	default:
		return "", errors.New("no tool " + name)
	}
	if err != nil {
		p.H.Log("travel: " + name + ": " + err.Error())
		return "", err
	}
	return string(p.out), nil
}

// get: a value of a document (a string unquoted, anything else as its JSON); missing or null: not ok.
func (p *Plugin) get(doc []byte, path string) (string, bool) {
	n, err := p.H.JSON(doc, path, p.val)
	if err != nil || string(p.val[:n]) == "null" {
		return "", false
	}
	return string(p.val[:n]), true
}

// count: the members of an array (missing: 0).
func (p *Plugin) count(doc []byte, path string) int {
	v, ok := p.get(doc, path+"#")
	if !ok {
		return 0
	}
	n, _ := strconv.Atoi(v)
	return n
}

// member: one member of a document, in p.sub (valid until the next member).
func (p *Plugin) member(doc []byte, path string) ([]byte, bool) {
	n, err := p.H.JSON(doc, path, p.sub)
	if err != nil {
		return nil, false
	}
	return p.sub[:n], true
}

// top: the "top" argument, between 1 and most.
func (p *Plugin) top(args []byte, def, most int) int {
	if v, ok := p.get(args, "top"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return min(n, most)
		}
	}
	return def
}

// ask: a GET of Transitous; its answer in p.buf.
func (p *Plugin) ask(path string) ([]byte, error) {
	st, n, err := p.H.HTTP([]byte("GET "+p.base+path+"\nUser-Agent: "+UserAgent+"\nAccept: application/json\n\n"), p.buf)
	if err != nil {
		return nil, errors.New("the timetable service did not answer: " + err.Error())
	}
	if st != 200 {
		return nil, errors.New("the timetable service answered " + strconv.Itoa(st) + ": " + firstLine(string(p.buf[:min(n, 200)])))
	}
	return p.buf[:n], nil
}

// stops: travel_stops {"text", "top"} → {"stops": [{id, name, in, country, tz, lat, lon, means}], "source"}.
func (p *Plugin) stops(args []byte) error {
	text, ok := p.get(args, "text")
	if text = strings.TrimSpace(text); !ok || text == "" {
		return errors.New(`travel_stops: {"text": "a stop's or station's name"}`)
	}
	doc, err := p.ask("/api/v1/geocode?type=STOP&numResults=" + strconv.Itoa(p.top(args, 5, 10)) + "&text=" + queryEscape(text))
	if err != nil {
		return err
	}
	o := append(p.out[:0], `{"stops":[`...)
	for i, n := 0, p.count(doc, ""); i < n; i++ {
		m := strconv.Itoa(i) + "."
		id, ok := p.get(doc, m+"id")
		if !ok {
			continue
		}
		if o[len(o)-1] != '[' {
			o = append(o, ',')
		}
		o = appendStr(append(o, `{"id":`...), id)
		o = p.field(o, doc, m+"name", "name")
		for j, k := 0, p.count(doc, m+"areas"); j < k; j++ { // the area it is usually named with (a town)
			a := m + "areas." + strconv.Itoa(j) + "."
			if v, _ := p.get(doc, a+"default"); v == "true" {
				o = p.field(o, doc, a+"name", "in")
				break
			}
		}
		o = p.field(o, doc, m+"country", "country")
		o = p.field(o, doc, m+"tz", "tz")
		o = p.degrees(o, doc, m+"lat", "lat")
		o = p.degrees(o, doc, m+"lon", "lon")
		if v, ok := p.get(doc, m+"modes"); ok {
			o = append(append(o, `,"means":`...), strings.ToLower(v)...)
		}
		o = append(o, '}')
	}
	p.out = appendStr(append(o, `],"source":`...), Source)
	p.out = append(p.out, '}')
	return nil
}

// field: ,"key":"value" when the document has it.
func (p *Plugin) field(o, doc []byte, path, key string) []byte {
	if v, ok := p.get(doc, path); ok && v != "" {
		o = appendStr(append(append(append(o, ',', '"'), key...), '"', ':'), v)
	}
	return o
}

// raw: ,"key":value (a number, true or false) when the document has it.
func (p *Plugin) raw(o, doc []byte, path, key string) []byte {
	if v, ok := p.get(doc, path); ok && v != "" {
		o = append(append(append(append(o, ',', '"'), key...), '"', ':'), v...)
	}
	return o
}

// degrees: ,"key":12.34567 (her JSON facility gives a number as it likes: 1.234567E1).
func (p *Plugin) degrees(o, doc []byte, path, key string) []byte {
	if v, ok := p.get(doc, path); ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			o = strconv.AppendFloat(append(append(append(o, ',', '"'), key...), '"', ':'), f, 'f', 5, 64)
		}
	}
	return o
}

// place: a stop given by its id, or by a name (the first stop Transitous finds for it).
func (p *Plugin) place(args []byte, key string) (id string, err error) {
	if v, ok := p.get(args, key+"_id"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), nil
	}
	text, ok := p.get(args, key)
	if text = strings.TrimSpace(text); !ok || text == "" {
		return "", errors.New(key + `: a stop's name, or ` + key + `_id: its id (travel_stops)`)
	}
	doc, err := p.ask("/api/v1/geocode?type=STOP&numResults=1&text=" + queryEscape(text))
	if err != nil {
		return "", err
	}
	if id, ok = p.get(doc, "0.id"); !ok {
		return "", errors.New("no stop found for " + strconv.Quote(text))
	}
	return id, nil
}

// journeys: travel_journeys {"from"|"from_id", "to"|"to_id", "at", "arrive_by", "top", "trips"} →
// {"journeys": [{departs, arrives, planned, minutes, changes, disrupted, disruption, legs: [{means, line, direction,
// carrier, trip, from, to, departs, arrives, delay_minutes, cancelled, walk_metres, disruptions}]}], "held", "times",
// "source"}.
//
// A journey held (trips: its rides' trip ids, at: its planned leaving time; nina-narratives ontology/fields/travel.yaml
// watch:): the answer's held says whether that journey still runs as it was (runs), whether it is disrupted and in the
// carrier's terms why (a ride cancelled, a change no longer reached, or the journey no longer offered), when it arrives
// and when each of its later rides leaves (changes); its journeys are that one, or what is offered now instead.
func (p *Plugin) journeys(args []byte) error {
	at, _ := p.get(args, "at")
	if at = strings.TrimSpace(at); at != "" && !isTime(at) {
		return errors.New(`at: a time as 2026-12-10T08:00:00+01:00`)
	}
	trips := p.strs(args, "trips")
	if len(trips) > 0 && at == "" {
		return errors.New(`trips: with at, the held journey's planned leaving time (its planned)`)
	}
	from, err := p.place(args, "from")
	if err != nil {
		return err
	}
	to, err := p.place(args, "to")
	if err != nil {
		return err
	}
	if day := p.H.Now().Unix() / 86400; day != p.day {
		p.day, p.plans = day, 0
	}
	if p.plans >= PlansADay {
		return errors.New("no more journeys asked today (" + strconv.Itoa(PlansADay) + " a day: the timetable service is a community's, kept light)")
	}
	p.plans++
	top := p.top(args, 3, 5)
	n := strconv.Itoa(top)
	if len(trips) > 0 {
		n = "5" // the journey held is looked for among the next few
	}
	u := "/api/v6/plan?fromPlace=" + queryEscape(from) + "&toPlace=" + queryEscape(to) + "&numItineraries=" + n + "&maxItineraries=" + n
	if at != "" {
		u += "&time=" + queryEscape(at)
	}
	if v, _ := p.get(args, "arrive_by"); v == "true" {
		u += "&arriveBy=true"
	}
	doc, err := p.ask(u)
	if err != nil {
		return err
	}
	k := p.count(doc, "itineraries")
	found := -1
	var heldLook look
	if len(trips) > 0 {
		for i := 0; i < k && found < 0; i++ {
			if j, ok := p.member(doc, "itineraries."+strconv.Itoa(i)); ok {
				if l := p.look(j); slicesEqual(l.trips, trips) {
					found, heldLook = i, l
				}
			}
		}
	}
	o := append(p.out[:0], `{"journeys":[`...)
	shown := 0
	for i := 0; i < k; i++ {
		if (found >= 0 && i != found) || (found < 0 && shown >= top) {
			continue
		}
		j, ok := p.member(doc, "itineraries."+strconv.Itoa(i))
		if !ok {
			continue
		}
		l := p.look(j)
		if shown > 0 {
			o = append(o, ',')
		}
		shown++
		o = append(o, `{"journey":`...)
		o = strconv.AppendInt(o, int64(i+1), 10)
		o = p.field(o, j, "startTime", "departs")
		o = p.field(o, j, "endTime", "arrives")
		if l.planned != "" {
			o = appendStr(append(o, `,"planned":`...), l.planned)
		}
		if l.disruption != "" {
			o = appendStr(append(o, `,"disrupted":true,"disruption":`...), l.disruption)
		}
		if v, ok := p.get(j, "duration"); ok {
			if s, err := strconv.Atoi(v); err == nil {
				o = strconv.AppendInt(append(o, `,"minutes":`...), int64((s+30)/60), 10)
			}
		}
		o = p.raw(o, j, "transfers", "changes")
		o = append(o, `,"legs":[`...)
		for l, m := 0, p.count(j, "legs"); l < m; l++ {
			if l > 0 {
				o = append(o, ',')
			}
			o = p.leg(o, j, "legs."+strconv.Itoa(l)+".")
		}
		o = append(o, ']', '}')
	}
	o = append(o, ']')
	if len(trips) > 0 {
		o = append(o, `,"held":{"runs":`...)
		switch {
		case found < 0:
			o = appendStr(append(o, `false,"disrupted":true,"disruption":`...), "the journey held no longer runs as it was: "+
				"the carrier no longer offers its rides at their times")
		case heldLook.disruption != "":
			o = appendStr(append(o, `true,"disrupted":true,"disruption":`...), heldLook.disruption)
		default:
			o = append(o, `true,"disrupted":false`...)
		}
		if found >= 0 {
			if heldLook.arrives != "" {
				o = appendStr(append(o, `,"arrives":`...), heldLook.arrives)
			}
			o = append(o, `,"changes":[`...)
			for i, c := range heldLook.changes {
				if i > 0 {
					o = append(o, ',')
				}
				o = appendStr(o, c)
			}
			o = append(o, ']')
		}
		o = append(o, '}')
	}
	o = appendStr(append(o, `,"times":"UTC (each stop names its time zone)","source":`...), Source)
	p.out = append(o, '}')
	return nil
}

// look: what a journey is as a thing held: its planned leaving, its rides' trip ids, its arrival, when each later ride
// leaves (its changes), and, when it is disrupted, why in the carrier's terms (the first reason: a ride cancelled, or a
// leg arriving after the next one leaves).
type look struct {
	planned, arrives, disruption string
	trips, changes               []string
}

func (p *Plugin) look(j []byte) look {
	var l look
	l.planned, _ = p.get(j, "legs.0.scheduledStartTime")
	l.arrives, _ = p.get(j, "endTime")
	var prevEnd, prevTo, prevLine string
	for i, n := 0, p.count(j, "legs"); i < n; i++ {
		at := "legs." + strconv.Itoa(i) + "."
		mode, _ := p.get(j, at+"mode")
		line, _ := p.get(j, at+"displayName")
		from, _ := p.get(j, at+"from.name")
		start, _ := p.get(j, at+"startTime")
		end, _ := p.get(j, at+"endTime")
		if mode != "WALK" {
			if t, ok := p.get(j, at+"tripId"); ok {
				l.trips = append(l.trips, t)
			}
			if i > 0 && start != "" {
				l.changes = append(l.changes, start)
			}
			if line == "" {
				line = "the " + strings.ToLower(mode)
			}
		}
		if c, _ := p.get(j, at+"cancelled"); c == "true" && l.disruption == "" {
			l.disruption = line + " from " + from + " is cancelled"
		}
		if prevEnd != "" && start != "" && later(prevEnd, start) && l.disruption == "" {
			what := line
			if mode == "WALK" {
				what = "the walk"
			}
			l.disruption = prevLine + " arrives at " + prevTo + " at " + hm(prevEnd) + " UTC, after " + what + " from " + from +
				" leaves at " + hm(start) + " UTC: the change is no longer reached"
		}
		prevEnd, prevLine = end, line
		if mode == "WALK" {
			prevLine = "the walk"
		}
		prevTo, _ = p.get(j, at+"to.name")
	}
	return l
}

// strs: an argument that is a list of strings (or one string, its items comma-separated).
func (p *Plugin) strs(args []byte, key string) []string {
	var out []string
	if n := p.count(args, key); n > 0 {
		for i := 0; i < n; i++ {
			if v, ok := p.get(args, key+"."+strconv.Itoa(i)); ok && strings.TrimSpace(v) != "" {
				out = append(out, strings.TrimSpace(v))
			}
		}
		return out
	}
	if v, ok := p.get(args, key); ok {
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
	}
	return out
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// leg: one ride or walk of a journey.
func (p *Plugin) leg(o, j []byte, at string) []byte {
	mode, _ := p.get(j, at+"mode")
	o = appendStr(append(o, `{"means":`...), strings.ToLower(mode))
	o = p.field(o, j, at+"displayName", "line")
	o = p.field(o, j, at+"headsign", "direction")
	o = p.field(o, j, at+"agencyName", "carrier")
	if mode != "WALK" {
		o = p.field(o, j, at+"tripId", "trip")
	}
	o = p.stop(append(o, `,"from":`...), j, at+"from.")
	o = p.stop(append(o, `,"to":`...), j, at+"to.")
	dep, _ := p.get(j, at+"startTime")
	o = p.field(o, j, at+"startTime", "departs")
	o = p.field(o, j, at+"endTime", "arrives")
	if live, _ := p.get(j, at+"realTime"); live == "true" {
		planned, _ := p.get(j, at+"scheduledStartTime")
		if d, ok := delay(planned, dep); ok {
			o = strconv.AppendInt(append(o, `,"delay_minutes":`...), int64(d), 10)
		}
	}
	if v, _ := p.get(j, at+"cancelled"); v == "true" {
		o = append(o, `,"cancelled":true`...)
	}
	if mode == "WALK" {
		if v, ok := p.get(j, at+"distance"); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				o = strconv.AppendInt(append(o, `,"walk_metres":`...), int64(f+0.5), 10)
			}
		}
	}
	o = p.disruptions(o, j, at+"alerts")
	return append(o, '}')
}

// stop: {"name", "id", "tz", "platform"}.
func (p *Plugin) stop(o, doc []byte, at string) []byte {
	name, _ := p.get(doc, at+"name")
	o = appendStr(append(o, `{"name":`...), name)
	o = p.field(o, doc, at+"stopId", "id")
	o = p.field(o, doc, at+"tz", "tz")
	o = p.field(o, doc, at+"track", "platform")
	return append(o, '}')
}

// disruptions: ,"disruptions":[{"head","text"}] from a leg's or a stop's alerts (none: nothing).
func (p *Plugin) disruptions(o, doc []byte, at string) []byte {
	n := p.count(doc, at)
	if n == 0 {
		return o
	}
	o = append(o, `,"disruptions":[`...)
	for i := 0; i < n && i < 3; i++ {
		if i > 0 {
			o = append(o, ',')
		}
		a := at + "." + strconv.Itoa(i) + "."
		head, _ := p.get(doc, a+"headerText")
		o = appendStr(append(o, `{"head":`...), head)
		if text, ok := p.get(doc, a+"descriptionText"); ok && text != "" {
			o = appendStr(append(o, `,"text":`...), clip(text, 400))
		}
		o = p.field(o, doc, a+"effect", "effect")
		o = append(o, '}')
	}
	return append(o, ']')
}

// departures: travel_departures {"stop"|"stop_id", "top"} → {"departures": [{line, direction, means, carrier,
// planned, expected, delay_minutes, platform, cancelled, disruptions}], "stop", "times", "source"}.
func (p *Plugin) departures(args []byte) error {
	id, err := p.place(args, "stop")
	if err != nil {
		return err
	}
	doc, err := p.ask("/api/v6/stoptimes?withAlerts=true&n=" + strconv.Itoa(p.top(args, 5, 20)) + "&stopId=" + queryEscape(id))
	if err != nil {
		return err
	}
	o := append(p.out[:0], `{"departures":[`...)
	for i, k := 0, p.count(doc, "stopTimes"); i < k; i++ {
		d, ok := p.member(doc, "stopTimes."+strconv.Itoa(i))
		if !ok {
			continue
		}
		if i > 0 {
			o = append(o, ',')
		}
		mode, _ := p.get(d, "mode")
		o = appendStr(append(o, `{"means":`...), strings.ToLower(mode))
		o = p.field(o, d, "displayName", "line")
		o = p.field(o, d, "headsign", "direction")
		o = p.field(o, d, "agencyName", "carrier")
		planned, _ := p.get(d, "place.scheduledDeparture")
		expected, _ := p.get(d, "place.departure")
		o = p.field(o, d, "place.scheduledDeparture", "planned")
		if live, _ := p.get(d, "realTime"); live == "true" {
			o = p.field(o, d, "place.departure", "expected")
			if m, ok := delay(planned, expected); ok {
				o = strconv.AppendInt(append(o, `,"delay_minutes":`...), int64(m), 10)
			}
		}
		o = p.field(o, d, "place.track", "platform")
		c1, _ := p.get(d, "cancelled")
		c2, _ := p.get(d, "tripCancelled")
		if c1 == "true" || c2 == "true" {
			o = append(o, `,"cancelled":true`...)
		}
		o = p.disruptions(o, d, "place.alerts")
		o = append(o, '}')
	}
	o = append(o, ']')
	o = p.field(o, doc, "place.name", "stop")
	o = p.field(o, doc, "place.tz", "tz")
	o = appendStr(append(o, `,"times":"UTC","source":`...), Source)
	p.out = append(o, '}')
	return nil
}
