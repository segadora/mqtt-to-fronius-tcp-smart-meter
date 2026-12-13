# MQTT to Fronius TCP Smart Meter

A standalone Go program that runs a **Modbus TCP server** exposing
values pulled from **MQTT** as a **SunSpec-compliant virtual power
meter** - so a Fronius inverter (or any other SunSpec Modbus TCP
client) can read it as a third-party/external meter. One instance
serves exactly one meter. Configure it with a single YAML file, with
environment variables, or with both.

This is the standalone-Go rewrite of what started as a Home Assistant
custom integration. The Python/pymodbus version hit several real bugs
in pymodbus's newer internals (per-unit-ID request routing, register
encoding) that made it unreliable. This version implements the Modbus
TCP layer itself - it's a small protocol, and only function code 3
(Read Holding Registers) is needed for SunSpec - so there's no
dependency on a Modbus library at all, only an MQTT client and a YAML
parser.

## Plug picker (GitHub Pages)

Writing a compose file by hand for every plug is tedious, so there's a
web page that does it: the **Z2M plug picker** at
<https://segadora.github.io/mqtt-to-fronius-tcp-smart-meter/> (static,
published from `public/` by the `pages.yml` workflow).

Connect it to your Zigbee2MQTT frontend (its own WebSocket API, not
your MQTT broker - so the broker needs no websocket listener), give it
the auth token if your Z2M has `frontend.auth_token` set, and it lists
your devices live: everything that reports power is selectable, with
its current watts shown while you browse. Tick the plugs, fill in your
broker address and macvlan details, and it generates an
env-configured `docker-compose.yml` in the same style as
`docker-compose.example.yml` - one meter container per plug, each with
its own IP, unit ID and **own MQTT username/password** (numbered from
the prefix you give it, e.g. `mqttuser1`, `mqttuser2`...). Create those
users on the broker - that's what makes per-meter ACLs possible; the
page only numbers them. You can also paste your current compose file
into the page first: its existing meter services are kept untouched
and new plugs are merged in continuing the file's own numbering
(`meter4`/`mqttuser4` are followed by `meter5`/`mqttuser5`), with
non-colliding ids, IPs and client ids.

Two caveats: the page is served over HTTPS, so browsers will only let
it reach Z2M over `wss://` - put TLS in front of the Z2M frontend
(a reverse proxy, or Z2M's own `ssl_cert`/`ssl_key` frontend settings),
or skip the live connection entirely and type friendly names by hand,
which generates the identical file.

## What it implements

- **SunSpec Model 1** (Common block) and **Model 213** (`ac_meter`,
  three-phase float meter), with the exact same register layout as the
  earlier Python version - verified field-by-field against a real,
  working Fronius meter emulator. Model 213 is sent for single-phase
  setups too (see `meter.go` for why).
- **Fronius-specific layout**: Fronius inverters don't do generic
  SunSpec model discovery - they expect fixed register offsets
  matching their own Smart Meter product, which has a **65-register**
  Common block (no trailing "Pad" register), one short of the SunSpec
  spec's nominal 66. This shifts the meter model to start at register
  40069 instead of 40070. See `sunspec.go` for the full writeup.
- **One virtual meter per instance**, on the configured Modbus unit ID.
  Any unit ID a client queries gets the same meter - real SunSpec
  clients are lenient about this, and it means the setup works
  regardless of exactly which unit ID the Fronius is configured with.
  To emulate several meters, run one instance per meter (each on its
  own IP or port).
- **Single or three phase**. Single phase populates only the
  phase-A/summary points; three phase populates all three phases plus
  an approximated line-to-line voltage (L-L = L-N × √3, assuming a
  balanced system - most smart plugs/CT clamps only ever report
  line-to-neutral).
- **Live values, always fresh**: registers are computed directly from
  the latest MQTT message on each configured topic, at the moment a
  client reads them - no polling loop, no cache, no staleness.
- **Logs every request it receives** (unit ID, function code, address,
  quantity) so if a client connects but still doesn't detect the
  meter, you can see exactly what it asked for in the container/service
  logs - no packet capture needed.
- Implements **Modbus function 0x2B (Read Device Identification)** in
  addition to register reads - some clients use this to validate a
  device before trusting its data, and reject anything that doesn't
  answer it (even if the actual SunSpec register data is perfect).
- **Out-of-range reads return zero, never an error** - real Fronius
  firmware is known to probe a few addresses outside the SunSpec block
  itself; rather than special-case specific addresses, any read outside
  a meter's actual data just comes back as zeros.

## Building

Requires Go 1.27.5+.

```
go mod tidy
go build -o mqtt-to-fronius-tcp-smart-meter .
```

`go mod tidy` resolves and locks the exact dependency versions (an MQTT
client and a YAML parser) - the versions pinned in `go.mod` are a
starting point, not gospel; let `go mod tidy` correct them if needed.

To run the test suite:

```
go vet ./...
go test -race ./...
node --test test/   # plug picker (public/)
```

Or with Docker:

```
docker build -t mqtt-to-fronius-tcp-smart-meter .
docker run -d --network host -v $(pwd)/config.yaml:/etc/mqtt-to-fronius-tcp-smart-meter/config.yaml mqtt-to-fronius-tcp-smart-meter
```

(`--network host` is the simplest way to get Modbus TCP port 502
reachable from your LAN; alternatively map `-p 502:502` if you don't
need it on the host's exact address.)

## Configuration

Copy `config.example.yaml` to `config.yaml` and edit it. There are
three sections, and `meter` (singular) describes the one meter this
instance serves:

```yaml
mqtt:
  broker: "tcp://homeassistant.local:1883"
  client_id: "mqtt-to-fronius-tcp-smart-meter"
  username: "mqtt_user"
  password: "mqtt_password"

server:
  host: "0.0.0.0"
  port: 502

meter:
  name: "Whole Home"
  unit_id: 1
  phase_mode: three_phase   # or single_phase
  frequency: 50
  voltage_l1: { topic: "..." }
  current_l1: { topic: "..." }
  power_l1:   { topic: "..." }
  # ...L2/L3 required if phase_mode is three_phase, omitted if single_phase
  energy_export: { topic: "..." }   # optional
  energy_import: { topic: "..." }   # optional
```

> Upgrading from an older version? The multi-meter `meters:` list is
> gone - rename it to `meter:` and keep a single entry. The program
> refuses to start if it finds a `meters:` list, with a message saying
> exactly that.

Each of `voltage_l1`, `current_l1`, `power_l1` (and their L2/L3
counterparts, and the optional energy fields) is a **value source**:

```yaml
topic: "some/mqtt/topic"      # required
json_key: "attributes.power"  # optional, dot-separated path into a JSON payload
multiplier: 0.001             # optional, default 1.0 - converts to V/A/W/Wh
```

- If the topic publishes a plain number as its payload (e.g. `"230.5"`),
  omit `json_key`.
- If it publishes JSON (e.g. `{"power": 123.4, "unit": "W"}`), set
  `json_key: "power"`. Nested keys use dots, e.g. `"attributes.power"`.
- Use `multiplier` to convert whatever unit the topic actually publishes
  in into the SunSpec base unit: e.g. `0.001` if a current sensor
  publishes milliamps, `1000` if a power sensor publishes kilowatts.

### Configuring with environment variables instead

Every value above can also come from an environment variable, so a
container can be configured entirely from its Docker Compose service
definition with **no YAML file mounted at all** - a missing config file
is not an error. Where both set the same value, the env var wins, so
you can also mount a shared config file and override just the
per-deployment bits.

A Fronius inverter addresses a meter by IP address, and there is
exactly one emulated meter per instance. The env form reflects that:
flat names, no list.

| Env var | YAML equivalent |
| --- | --- |
| `MQTT_BROKER` | `mqtt.broker` |
| `MQTT_CLIENT_ID` | `mqtt.client_id` |
| `MQTT_USERNAME` | `mqtt.username` |
| `MQTT_PASSWORD` | `mqtt.password` |
| `SERVER_HOST` | `server.host` |
| `SERVER_PORT` | `server.port` |
| `METER_NAME` | `meter.name` |
| `METER_UNIT_ID` | `meter.unit_id` |
| `METER_PHASE_MODE` | `meter.phase_mode` |
| `METER_FREQUENCY` | `meter.frequency` |

Each value source is a `_TOPIC` / `_JSON_KEY` / `_MULTIPLIER` trio over
the same field names: `VOLTAGE_L1`, `VOLTAGE_L2`, `VOLTAGE_L3`,
`CURRENT_L1`…`L3`, `POWER_L1`…`L3`, `ENERGY_IMPORT`, `ENERGY_EXPORT`.
So `power_l1: { topic: "x", json_key: "power" }` becomes
`POWER_L1_TOPIC=x` plus `POWER_L1_JSON_KEY=power`.

An env var set to the empty string counts as unset - Compose's `FOO:`
with no value, and `FOO: ${BAR}` with `BAR` undefined, both mean "not
configured" rather than "configured as empty".

`docker-compose.example.yml` is a complete two-container, env-only
deployment - one container (and one macvlan IP) per meter, no volumes:

```yaml
services:
  unit-3:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    container_name: unit-3
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_USERNAME: "mqttuser1"
      MQTT_PASSWORD: "mqttuser1"
      METER_NAME: "Network Plug"
      METER_UNIT_ID: "3"
      METER_PHASE_MODE: "single_phase"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/network_power_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.15.201
```

### Getting Home Assistant entities onto MQTT topics

If your source data lives in Home Assistant, the simplest way to get it
onto plain MQTT topics this program can read is:

- **MQTT Statestream** (`mqtt_statestream:` in HA's `configuration.yaml`)
  publishes every entity's state to a topic automatically
  (`<base_topic>/sensor/<entity_id>/state` by default).
- Or a plain HA automation with an `mqtt.publish` action per entity you
  care about, on `state_changed`.
- Devices that already publish to MQTT directly (ESPHome, Tasmota,
  Shelly in MQTT mode, etc.) can be pointed at just as easily - skip
  Home Assistant entirely for those.

## Running

```
./mqtt-to-fronius-tcp-smart-meter -config config.yaml
```

Binding to port 502 (below 1024) typically requires root, or on Linux
you can grant the binary the capability instead of running as root:

```
sudo setcap 'cap_net_bind_service=+ep' ./mqtt-to-fronius-tcp-smart-meter
```

A systemd unit is included (`mqtt-to-fronius-tcp-smart-meter.service`) - copy it to
`/etc/systemd/system/`, adjust the paths/user, then:

```
sudo systemctl daemon-reload
sudo systemctl enable --now mqtt-to-fronius-tcp-smart-meter
```

## Verifying independently

Before pointing Fronius at it, check it with any Modbus tool, e.g.
`mbpoll`:

```
mbpoll -m tcp -a 1 -r 40000 -c 4 -t 4:hex -p 502 <host>
```

You should see the `SunS` marker (`5375 6e53`) followed by the Model 1
header (`0001 0041`) - length `0041` (65), matching the Fronius-specific
layout, not `0042` (66).

## Configuring the Fronius side

On the Fronius Datamanager/GEN24 web UI, look for the Modbus/meter
settings that let you add a **generic/third-party Modbus TCP meter**
(exact wording varies by firmware), and point it at:

- **IP address**: wherever this program is running
- **Port**: whatever you set under `server.port`
- **Modbus unit ID**: the meter's `unit_id` (any unit ID works, but
  matching the configured one is clearest)

Exact menu wording and capability varies significantly by
Datamanager/GEN24 firmware version - Fronius's own support docs or
community forums for your specific model/firmware are the best
reference if the option isn't where you expect.

## CI/CD and releases

GitHub Actions workflows live in `.github/workflows/`:

- **`ci.yml`** runs on every push and pull request: `go vet`, a
  `gofmt -l` check (run `gofmt -w .` locally to fix), golangci-lint,
  `go test -race` with coverage, the plug picker's `node --test`
  suite, a cross-platform build, and a Docker image build (no push).
- **`release-please.yml`** runs
  [release-please](https://github.com/googleapis/release-please) on
  every push to `master`. It keeps a release pull request open that
  bumps the version and updates `CHANGELOG.md` from
  [Conventional Commits](https://www.conventionalcommits.org)
  (`feat:`, `fix:`, `feat!:` ...). Merging that pull request tags the
  release and creates the GitHub Release; the same workflow then
  cross-compiles binaries with [GoReleaser](https://goreleaser.com)
  (Linux, macOS and Windows on amd64/arm64, plus armv7), attaches them
  with checksums to the release, and pushes a multi-arch Docker image
  to GitHub Container Registry as
  `ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter`.
- **`pages.yml`** publishes the plug picker in `public/` to GitHub
  Pages whenever it changes on `master`.

`.github/dependabot.yml` keeps Go modules, GitHub Actions and the
Docker base image up to date with weekly grouped pull requests.

## Limitations

- Read-only: any writes a client sends are accepted at the protocol
  level (well, actually - this server doesn't implement any write
  function codes at all, so a write attempt gets an "illegal function"
  response) but nothing here ever changes based on them.
- Only function code 3 (Read Holding Registers) is implemented - this
  is all SunSpec needs, but if some other tool expects coils, discrete
  inputs, or input registers to be populated, those come back as zero.
- This hasn't been tested against a physical Fronius inverter by the
  author - the register map is verified against the official SunSpec
  specification and cross-checked against a known-working community
  implementation, but please verify carefully before relying on it for
  anything safety-critical (e.g. export limiting tied to grid
  compliance).

## License

[MIT](LICENSE)
