<p align="center">
  <img src="assets/banner.png" alt="baymi — Blinkt and you'll miss it" width="100%">
</p>

# baymi

*Blinkt and you'll miss it.*

A small Go library, HTTP arbiter, and CLI for sharing a [Pimoroni Blinkt!](https://shop.pimoroni.com/products/blinkt) (8 APA102 LEDs on BCM 23 and 24) between multiple processes on a Raspberry Pi.

## The problem it solves

Linux's GPIO v2 character device (`/dev/gpiochip0`) only lets one process hold the Blinkt's data and clock pins at a time. If your Pi already runs a default LED daemon (for example, showing Blocky DNS stats), another tool or shell hook cannot simply open the pins to flash an alert.

`baymi` keeps one process in charge of the hardware and puts a small localhost HTTP API in front of it. Any other process can borrow the strip with a named **lease** (`source`, `priority`, and `ttl`):

- Highest active priority wins; ties go to the most recent update.
- If a caller crashes or forgets to release its lease, the TTL expires and the LEDs drop back to the next lease or the default view.
- One-shot **effects** (`wipe-right`, `wipe-left`, `flash`, `rainbow`) play briefly on top of whatever is currently showing, then hand control straight back.

It talks directly to the Linux GPIO v2 chardev ioctl ABI in pure Go (`CGO_ENABLED=0`) with only the standard library. No `libgpiod`, no Python, and no root access required beyond being in the `gpio` group.

## Install

```sh
go install github.com/gofastercloud/baymi/cmd/baymi@latest
```

Prebuilt static binaries for `linux/arm64` and `linux/amd64` are attached to each [GitHub release](https://github.com/gofastercloud/baymi/releases), or you can cross-compile locally:

```sh
make build-all   # writes dist/linux-arm64/baymi and dist/linux-amd64/baymi
```

## Quick start

Start the standalone server on your Pi (or embed `baymi.Arbiter` in your own daemon, shown below):

```sh
baymi serve --listen 127.0.0.1:8789 --brightness 2
```

Then borrow the LEDs from any script or shell hook:

```sh
# Pulse blue while planning (reverts after 2m if not refreshed or cleared)
baymi set --source flightdeck --mode pulse --color blue --ttl 2m --label planning

# Pulse amber while building
baymi set --source flightdeck --mode pulse --color amber --ttl 2m --label building

# Higher-priority flashing red when an agent needs attention
baymi set --source flightdeck --mode flash --color red --priority 50 --ttl 30s --label attention

# Light 3 of 8 LEDs (for example, active worker count)
baymi set --source flightdeck --mode bar --color cyan --count 3 --ttl 2m

# Set all 8 pixels individually
baymi set --source custom --mode pixels --pixels red,amber,yellow,green,cyan,blue,purple,white

# Play a brief overlay when a worker opens or closes
baymi effect --mode wipe-right --color green --duration 1s --source flightdeck
baymi effect --mode wipe-left --color amber --duration 1s --source flightdeck

# Release the lease or check what currently owns the strip
baymi clear --source flightdeck
baymi state
```

You can also run `baymi demo` to cycle through sample patterns on hardware, or `baymi off` to blank the LEDs.

By default, client commands connect to `BAYMI_ADDR`, then `BLINKT_ADDR`, then `127.0.0.1:8789` (or pass `--addr`).

## Using baymi from Go

```sh
go get github.com/gofastercloud/baymi@latest
```

### Borrowing a running server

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

	_, _ = client.TriggerEffect(ctx, baymi.EffectRequest{
		Mode:            "wipe-right",
		Color:           "green",
		DurationSeconds: 1.0,
		Source:          "flightdeck",
	})

	_, _ = client.ClearLease(ctx, "flightdeck")
}
```

### Embedding the arbiter in your own daemon

If you already have a daemon driving the Blinkt with its own default display, embed `baymi.Arbiter` and serve `baymi.NewHandler(arbiter)`:

```go
strip, err := baymi.OpenGPIO("/dev/gpiochip0", baymi.DataPin, baymi.ClockPin, 2, false)
if err != nil {
	log.Fatal(err)
}
defer strip.Close()

arbiter := baymi.NewArbiter("blocky") // fallback name reported by GET /v1/state
go http.ListenAndServe(baymi.DefaultAddr, baymi.NewHandler(arbiter))

// Inside your render loop:
if pixels, active, animating := arbiter.Render(time.Now()); active {
	_ = strip.Show(pixels)
	// Sleep frameDur while animating (or poll interval if static),
	// waking immediately on <-arbiter.Notify() so updates feel instant.
} else {
	_ = strip.Show(yourDefaultPixels)
}
```

## HTTP API

The server listens on `http://127.0.0.1:8789` by default and speaks JSON:

| Endpoint | What it does |
| --- | --- |
| `GET /v1/state` | Returns `active_source`, `active_effect`, and all unexpired `leases` |
| `POST /v1/lease` | Creates or refreshes a lease for `source` |
| `DELETE /v1/lease/<source>` | Releases a single lease (`DELETE /v1/lease?source=<source>` also works) |
| `DELETE /v1/leases` | Clears all leases and effects |
| `POST /v1/effect` | Plays a one-shot overlay animation |

### `POST /v1/lease`

| Field | Type | Default | Notes |
| --- | --- | --- | --- |
| `source` | `string` | required | Caller name; cannot match the reserved fallback name (`idle` by default) |
| `mode` | `string` | `"solid"` | `solid`, `pulse`, `flash`, `bar`, `rainbow`, or `pixels` |
| `color` | `string` | — | Named colour or `#RRGGBB` / `RRGGBB` |
| `background` | `string` | `"off"` | Background colour for `bar` and `flash` |
| `count` | `int` | `0` | Lit LED count (`0`–`8`) for `bar` mode |
| `period` | `float64` | mode default | Cycle time in seconds (`pulse`: `2.0`, `flash`: `0.6`, `rainbow`: `1.2`) |
| `pixels` | `[]string` | — | Exactly 8 colours for `pixels` mode |
| `priority` | `int` | `10` | Higher wins; ties break by most recent update |
| `ttl_seconds` | `float64` | `60` | Seconds before auto-expiry (`0` stays active until cleared) |
| `label` | `string` | `""` | Optional note surfaced in `GET /v1/state` |

Named colours: `red`, `amber`, `orange`, `yellow`, `green`, `cyan`, `blue`, `purple`, `magenta`, `pink`, `white`, `off`, `black`.

### `POST /v1/effect`

| Field | Type | Default | Notes |
| --- | --- | --- | --- |
| `mode` | `string` | `"wipe-right"` | `wipe-right`, `wipe-left`, `flash`, or `rainbow` |
| `color` | `string` | — | Required for `wipe-right`, `wipe-left`, and `flash` |
| `duration_seconds` | `float64` | `1.0` | Clamped to `0.1`–`10.0` seconds |
| `source` | `string` | `""` | Optional caller name |
| `label` | `string` | `""` | Optional note |

## Running under systemd

```ini
[Unit]
Description=baymi Pimoroni Blinkt! server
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
