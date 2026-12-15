# nina-travel-plugin

Public transport for [Nina](https://github.com/nina-ai-dev/nina-live): stops, journeys and departures, read from
[Transitous](https://transitous.org), the community's MOTIS server over open timetables of many countries. No key and
no account. It only reads: it reserves and pays nothing.

It is the first plugin built *ontology first* (nina-narratives `methodology/ONTOLOGY-FIRST.md`,
`TRAVEL-PROTOTYPE.md`): the travel field was written into her ontology before any provider
(`ontology/fields/travel.yaml`), and this plugin answers in that field's terms.

| Tool | The field's operation | Answer |
|---|---|---|
| `travel_stops {text, top}` | find stops | stops: id, name, town, country, time zone, position, the means that call there |
| `travel_journeys {from \| from_id, to \| to_id, at, arrive_by, top}` | find journeys | journeys: departs, arrives, minutes, changes, legs (means, line, direction, carrier, from and to with platforms, delay, cancelled, walk, disruptions) |
| `travel_departures {stop \| stop_id, top}` | next departures | departures: line, direction, means, carrier, planned, expected, delay, platform, cancelled, disruptions |

Times are UTC; each stop names its time zone. Each answer names its source.

## How Nina takes it in

A WASM module in her own process (her contract: nina-live `wasmplug/ABI.md`), the same file on a Pi, a PC and a
phone. Installed from a marketplace while she runs, it needs no restart: she loads the module, serves its tools over
MCP, and offers them to her tasks' agent (her pi-core loop) as its port ties them (`port.llp`, its rows `port.rows`: what each tool is in her ontology's terms): all three are
reads, so her rules are not asked; a tool the port does not name is hidden. The journey she watches for the person is
her host's setting, in `host.yaml`. It needs a nina-live that reads a plugin's port (s-bc9a6dee O4). Her charter gets its `line:`.

## Using Transitous

Transitous is run by volunteers for free and open-source, non-commercial applications
([its usage policy](https://transitous.org/api/)). This plugin names itself in its User-Agent (name, version, this
repository), names Transitous as its source in every answer, and asks for at most 300 journeys a day (the policy's
line is 720). Another MOTIS 2 server can be set instead: its settings' `base`.

## Build and test

    CGO_ENABLED=0 go test ./...                      # with the module in Nina's own module host, on invented answers
    NINA_TRAVEL_LIVE=1 go test -run TheRealService ./moduletest    # three requests to Transitous itself
    tinygo build -target=wasip1 -buildmode=c-shared -no-debug -opt=z -o nina-travel.wasm ./cmd/nina-travel

GPL-3.0 (LICENSE). Timetable data: see NOTICE.
