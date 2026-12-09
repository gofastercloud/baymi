# baymi

**Blinkt and you'll miss it** — a zero-dependency Go library, localhost lease/effect arbiter, and CLI for sharing a [Pimoroni Blinkt!](https://shop.pimoroni.com/products/blinkt) (8 APA102 LEDs on BCM 23/24) across multiple processes on a Raspberry Pi.

## Why baymi?

Linux's GPIO v2 character device (`/dev/gpiochip0`) only allows **one** process to hold the Blinkt's data and clock lines at a time. `baymi` solves that cleanly:

- **One hardware owner** — either the standalone `baymi serve` daemon, or your own daemon embedding `baymi.Arbiter` + `baymi.NewHandler` (such as `blinkt-status` displaying Blocky DNS stats by default).
- **Named leases with priority & TTL** — any local tool, shell hook, or Go program can borrow the Blinkt by `source` (e.g. `flightdeck`, `pi-devops`, `ci`). Highest active priority wins; if a caller exits or crashes, its TTL expires and the LEDs automatically fall back to the next lease or the default view.
- **One-shot overlay effects** — play a brief animation (`wipe-right`, `wipe-left`, `flash`, `rainbow`) for discrete events (e.g. an agent opening or closing) and immediately return to whatever state was underneath.
- **Pure Go, zero external dependencies** — talks directly to the Linux GPIO v2 chardev ioctl ABI (`CGO_ENABLED=0`), no `libgpiod`, no Python, no root privileges required (just `gpio` group membership).

## Quickstart

### Install the CLI / daemon

```sh
go install github.com/gofastercloud/baymi/cmd/baymi@latest
```

Or cross-compile static binaries for a Raspberry Pi:

```sh
make build-all   # produces dist/linux-arm64/baymi and dist/linux-amd64/baymi
```

### Run the standalone server (on the Pi)

```sh
baymi serve --listen 127.0.0.1:8789 --brightness 2
```

### Drive the Blinkt from the CLI

```sh
# Pulse blue while planning (auto-expires after 2m if not refreshed or cleared)
baymi set --source flightdeck --mode pulse --color blue --ttl 2m --label planning

# Pulse amber while building
baymi set --source flightdeck --mode pulse --color amber --ttl 2m --label building

# High-priority flashing red when an agent needs attention
baymi set --source flightdeck --mode flash --color red --priority 50 --ttl 30s --label attention

# Show 3 of 8 LEDs lit (e.g. active remote agents)
baymi set --source flightdeck --mode bar --color cyan --count 3 --ttl 2m

# Set all 8 LEDs individually
baymi set --source custom --mode pixels --pixels red,amber,yellow,green,cyan,blue,purple,white

# Trigger a one-shot overlay effect (returns to active lease or idle afterwards)
baymi effect --mode wipe-right --color green --duration 1s --source flightdeck
baymi effect --mode wipe-left --color amber --duration 1s --source flightdeck

# Release a lease or inspect current state
baymi clear --source flightdeck
baymi state
```

The CLI reads `BAYMI_ADDR` (or `BLINKT_ADDR`) if set, defaulting to `127.0.0.1:8789`.

## Go Library Usage

```sh
go get github.com/gofastercloud/baymi@latest
```

### 1. Borrow a running server from any Go program

```go
package main

import (
	"context"
	"log"

	"github.com/gofastercloud/baymi"
)

func main() {
	client := baymi.DefaultClient()
	ctx := context.Background()

	ttl := 120.0
	prio := 20
	_, err := client.SetLease(ctx, baymi.LeaseRequest{
		Source:     "flightdeck",
		Mode:       "pulse",
		Color:      "blue",
		Priority:   &prio,
		TTLSeconds: &ttl,
		Label:      "planning",
	})
	if err != nil {
		log.Fatal(err)
	}

	// Play a quick green wipe when a worker spawns.
	_, _ = client.TriggerEffect(ctx, baymi.EffectRequest{
		Mode:            "wipe-right",
		Color:           "green",
		DurationSeconds: 1.0,
		Source:          "flightdeck",
	})

	// Release when done.
	_, _ = client.ClearLease(ctx, "flightdeck")
}
```

### 2. Embed the arbiter in your own hardware daemon

If your daemon already drives the Blinkt with a default view (e.g. DNS blocking stats), embed `baymi.Arbiter` and `baymi.NewHandler`:

```go
strip, err := baymi.OpenGPIO("/dev/gpiochip0", baymi.DataPin, baymi.ClockPin, 2, false)
if err != nil {
	log.Fatal(err)
}
defer strip.Close()

arbiter := baymi.NewArbiter("blocky") // default fallback name reported by GET /v1/state
go http.ListenAndServe(baymi.DefaultAddr, baymi.NewHandler(arbiter))

// Inside your render loop:
if pixels, active, animating := arbiter.Render(time.Now()); active {
	_ = strip.Show(pixels)
	// wait frameDur if animating, else poll interval; wake early on <-arbiter.Notify()
} else {
	_ = strip.Show(yourDefaultPixels)
}
```

## HTTP API (`http://127.0.0.1:8789`)

| Method & Path | Purpose |
| --- | --- |
| `GET /v1/state` | Returns `{active_source, active_effect, leases}` |
| `POST /v1/lease` | Upsert a lease for `source` |
| `DELETE /v1/lease/<source>` | Release a single lease (also accepts `DELETE /v1/lease?source=<source>`) |
| `DELETE /v1/leases` | Clear all active leases and effects |
| `POST /v1/effect` | Trigger a one-shot overlay animation |

### Lease fields (`POST /v1/lease`)

| Field | Type | Default | Notes |
| --- | --- | --- | --- |
| `source` | `string` | *(required)* | Caller identifier; cannot match the reserved fallback name |
| `mode` | `string` | `"solid"` | `solid`, `pulse`, `flash`, `bar`, `rainbow`, `pixels` |
| `color` | `string` | — | Named colour (`red`, `amber`, `orange`, `yellow`, `green`, `cyan`, `blue`, `purple`, `magenta`, `pink`, `white`, `off`) or `#RRGGBB` |
| `background` | `string` | `"off"` | Optional background colour for `bar` and `flash` |
| `count` | `int` | `0` | LEDs lit (`0..8`) for `bar` mode |
| `period` | `float64` | mode default | Cycle duration in seconds (`pulse`: `2.0`, `flash`: `0.6`, `rainbow`: `1.2`) |
| `pixels` | `[]string` | — | Exactly 8 colours for `pixels` mode |
| `priority` | `int` | `10` | Higher wins; ties break by most recent update |
| `ttl_seconds` | `float64` | `60` | Auto-expiry duration (`0` = persistent until cleared) |
| `label` | `string` | `""` | Optional human-readable status note surfaced in `/v1/state` |

### Effect fields (`POST /v1/effect`)

| Field | Type | Default | Notes |
| --- | --- | --- | --- |
| `mode` | `string` | `"wipe-right"` | `wipe-right`, `wipe-left`, `flash`, `rainbow` |
| `color` | `string` | — | Required for `wipe-right`, `wipe-left`, and `flash` |
| `duration_seconds` | `float64` | `1.0` | Clamped to `[0.1, 10.0]` |
| `source` | `string` | `""` | Optional caller identifier |
| `label` | `string` | `""` | Optional description |

## Example systemd unit

```ini
[Unit]
Description=baymi Pimoroni Blinkt! control daemon
After=local-fs.target

[Service]
ExecStart=/usr/local/bin/baymi serve --brightness 2
ExecStopPost=/usr/local/bin/baymi off
Restart=always
RestartSec=5
DynamicUser=yes
SupplementaryGroups=gpio
DevicePolicy=closed
DeviceAllow=char-gpiochip rw
CapabilityBoundingSet=
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
RestrictAddressFamilies=AF_INET AF_UNIX
IPAddressDeny=any
IPAddressAllow=localhost

[Install]
WantedBy=multi-user.target
```

## Development

```sh
make vet         # vet linux/arm64, linux/amd64, and darwin/arm64
make test        # run unit tests with -race
make build       # build native binary (dist/baymi)
make build-all   # cross-compile linux/arm64 and linux/amd64
```

## Licence

MIT — see [LICENSE](LICENSE).
