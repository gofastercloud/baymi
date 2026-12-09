// Command baymi ("Blinkt and you'll miss it") is a standalone Pimoroni Blinkt!
// server and CLI client using the Linux GPIO v2 chardev ABI and localhost HTTP API.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofastercloud/baymi"
)

func printUsage() {
	fmt.Fprintf(os.Stderr, `baymi — Blinkt and you'll miss it (Pimoroni Blinkt! server & CLI)

Usage:
  baymi <command> [flags]

Server / hardware commands (Linux with /dev/gpiochip0):
  serve   Run the Blinkt control daemon on localhost (default %s)
  demo    Cycle through sample colours and animations directly on hardware
  off     Turn all 8 LEDs off

Client commands (talk to a running baymi or blinkt-status server):
  set     Claim or refresh a named Blinkt lease
  effect  Trigger a short one-shot overlay animation
  clear   Release one or all active leases
  state   Print current active owner, effect, and leases as JSON
`, baymi.DefaultAddr)
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func waitCtx(ctx context.Context, d time.Duration, notify <-chan struct{}) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-notify:
		return true
	case <-t.C:
		return true
	}
}

func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", baymi.DefaultAddr, "localhost HTTP control API bind address")
	chip := fs.String("chip", "/dev/gpiochip0", "Linux GPIO character device path")
	brightness := fs.Int("brightness", 2, "LED brightness (1-31)")
	reverse := fs.Bool("reverse", false, "reverse LED order")
	idleColor := fs.String("idle-color", "off", "colour shown when no lease is active")
	frame := fs.Float64("frame", 0.05, "seconds per animation frame")
	_ = fs.Parse(args)

	idleRGB, err := baymi.ParseColor(*idleColor)
	if err != nil {
		fmt.Fprintf(os.Stderr, "baymi serve: --idle-color: %v\n", err)
		return 2
	}

	strip, err := baymi.OpenGPIO(*chip, baymi.DataPin, baymi.ClockPin, *brightness, *reverse)
	if err != nil {
		fmt.Fprintf(os.Stderr, "baymi serve: %v\n", err)
		return 1
	}
	defer strip.Close()
	defer func() { _ = strip.Show(baymi.Solid(baymi.Off)) }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	arbiter := baymi.NewArbiter("idle")
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "baymi serve: listen %s: %v\n", *listen, err)
		return 1
	}
	srv := &http.Server{
		Handler:           baymi.NewHandler(arbiter),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "baymi serve: %v\n", err)
		}
	}()

	frameDur := time.Duration(*frame * float64(time.Second))
	if frameDur <= 0 {
		frameDur = 50 * time.Millisecond
	}
	idlePixels := baymi.Solid(idleRGB)
	var shown []baymi.RGB

	for {
		if ctx.Err() != nil {
			return 0
		}
		pixels, active, animating := arbiter.Render(time.Now())
		if !active {
			pixels = idlePixels
		}
		if !baymi.EqualPixels(pixels, shown) {
			_ = strip.Show(pixels)
			shown = append([]baymi.RGB(nil), pixels...)
		}
		wait := time.Second
		if animating {
			wait = frameDur
		}
		if !waitCtx(ctx, wait, arbiter.Notify()) {
			return 0
		}
	}
}

func runOff(args []string) int {
	fs := flag.NewFlagSet("off", flag.ExitOnError)
	chip := fs.String("chip", "/dev/gpiochip0", "Linux GPIO character device path")
	_ = fs.Parse(args)

	strip, err := baymi.OpenGPIO(*chip, baymi.DataPin, baymi.ClockPin, 1, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "baymi off: %v\n", err)
		return 1
	}
	defer strip.Close()
	if err := strip.Show(baymi.Solid(baymi.Off)); err != nil {
		fmt.Fprintf(os.Stderr, "baymi off: %v\n", err)
		return 1
	}
	return 0
}

func runDemo(args []string) int {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	chip := fs.String("chip", "/dev/gpiochip0", "Linux GPIO character device path")
	brightness := fs.Int("brightness", 2, "LED brightness (1-31)")
	reverse := fs.Bool("reverse", false, "reverse LED order")
	_ = fs.Parse(args)

	strip, err := baymi.OpenGPIO(*chip, baymi.DataPin, baymi.ClockPin, *brightness, *reverse)
	if err != nil {
		fmt.Fprintf(os.Stderr, "baymi demo: %v\n", err)
		return 1
	}
	defer strip.Close()
	defer func() { _ = strip.Show(baymi.Solid(baymi.Off)) }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	arbiter := baymi.NewArbiter("idle")
	steps := []struct {
		name string
		fn   func(now time.Time)
		dur  time.Duration
	}{
		{"pulse blue (planning)", func(now time.Time) {
			_, _ = arbiter.SetLease(baymi.LeaseRequest{Source: "demo", Mode: "pulse", Color: "blue"}, now)
		}, 3 * time.Second},
		{"pulse amber (building)", func(now time.Time) {
			_, _ = arbiter.SetLease(baymi.LeaseRequest{Source: "demo", Mode: "pulse", Color: "amber"}, now)
		}, 3 * time.Second},
		{"flash red (attention)", func(now time.Time) {
			_, _ = arbiter.SetLease(baymi.LeaseRequest{Source: "demo", Mode: "flash", Color: "red"}, now)
		}, 3 * time.Second},
		{"bar cyan (4/8)", func(now time.Time) {
			_, _ = arbiter.SetLease(baymi.LeaseRequest{Source: "demo", Mode: "bar", Color: "cyan", Count: 4}, now)
		}, 2 * time.Second},
		{"effect wipe-right green", func(now time.Time) {
			_, _ = arbiter.TriggerEffect(baymi.EffectRequest{Mode: "wipe-right", Color: "green", DurationSeconds: 1.5}, now)
		}, 1600 * time.Millisecond},
	}

	for _, st := range steps {
		fmt.Println(st.name)
		now := time.Now()
		st.fn(now)
		end := now.Add(st.dur)
		for time.Now().Before(end) {
			if ctx.Err() != nil {
				return 0
			}
			if px, ok, _ := arbiter.Render(time.Now()); ok {
				_ = strip.Show(px)
			}
			if !waitCtx(ctx, 40*time.Millisecond, nil) {
				return 0
			}
		}
	}
	return 0
}

func clientFromFlag(addr string) *baymi.Client {
	if strings.TrimSpace(addr) != "" {
		return baymi.NewClient(addr)
	}
	return baymi.DefaultClient()
}

func runClient(sub string, args []string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	switch sub {
	case "set":
		fs := flag.NewFlagSet("set", flag.ExitOnError)
		addr := fs.String("addr", "", "control API address (default BAYMI_ADDR / BLINKT_ADDR / 127.0.0.1:8789)")
		source := fs.String("source", "", "caller identifier (e.g. flightdeck, pi-devops)")
		mode := fs.String("mode", "solid", "render mode: solid, pulse, flash, bar, rainbow, pixels")
		color := fs.String("color", "", "primary colour name or #RRGGBB")
		bg := fs.String("background", "", "optional background colour for bar/flash")
		count := fs.Int("count", 0, "LED count (0-8) for bar mode")
		period := fs.Float64("period", 0, "animation period in seconds (0 = mode default)")
		pixels := fs.String("pixels", "", "comma-separated list of 8 colours for pixels mode")
		priority := fs.Int("priority", 10, "lease priority (higher wins)")
		ttl := fs.Duration("ttl", 60*time.Second, "lease TTL (0 = persistent until cleared)")
		label := fs.String("label", "", "optional human-readable status label")
		_ = fs.Parse(args)

		ttlSec := ttl.Seconds()
		prio := *priority
		req := baymi.LeaseRequest{
			Source:     *source,
			Mode:       *mode,
			Color:      *color,
			Background: *bg,
			Count:      *count,
			Period:     *period,
			Priority:   &prio,
			TTLSeconds: &ttlSec,
			Label:      *label,
		}
		if strings.TrimSpace(*pixels) != "" {
			for _, p := range strings.Split(*pixels, ",") {
				req.Pixels = append(req.Pixels, strings.TrimSpace(p))
			}
		}
		snap, err := clientFromFlag(*addr).SetLease(ctx, req)
		if err != nil {
			fmt.Fprintf(os.Stderr, "baymi set: %v\n", err)
			return 1
		}
		printJSON(snap)
		return 0

	case "effect":
		fs := flag.NewFlagSet("effect", flag.ExitOnError)
		addr := fs.String("addr", "", "control API address")
		mode := fs.String("mode", "wipe-right", "effect mode: wipe-right, wipe-left, flash, rainbow")
		color := fs.String("color", "", "colour name or #RRGGBB")
		dur := fs.Duration("duration", time.Second, "effect duration (0.1s-10s)")
		source := fs.String("source", "", "optional caller identifier")
		label := fs.String("label", "", "optional human-readable effect label")
		_ = fs.Parse(args)

		snap, err := clientFromFlag(*addr).TriggerEffect(ctx, baymi.EffectRequest{
			Mode:            *mode,
			Color:           *color,
			DurationSeconds: dur.Seconds(),
			Source:          *source,
			Label:           *label,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "baymi effect: %v\n", err)
			return 1
		}
		printJSON(snap)
		return 0

	case "clear":
		fs := flag.NewFlagSet("clear", flag.ExitOnError)
		addr := fs.String("addr", "", "control API address")
		source := fs.String("source", "", "lease source to release")
		all := fs.Bool("all", false, "clear all active leases and effects")
		_ = fs.Parse(args)

		c := clientFromFlag(*addr)
		if *all {
			if err := c.ClearAll(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "baymi clear: %v\n", err)
				return 1
			}
			printJSON(map[string]any{"cleared": true})
			return 0
		}
		if strings.TrimSpace(*source) == "" {
			fmt.Fprintln(os.Stderr, "baymi clear: --source or --all is required")
			return 2
		}
		removed, err := c.ClearLease(ctx, *source)
		if err != nil {
			fmt.Fprintf(os.Stderr, "baymi clear: %v\n", err)
			return 1
		}
		printJSON(map[string]any{"source": *source, "cleared": removed})
		return 0

	case "state":
		fs := flag.NewFlagSet("state", flag.ExitOnError)
		addr := fs.String("addr", "", "control API address")
		_ = fs.Parse(args)

		snap, err := clientFromFlag(*addr).State(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "baymi state: %v\n", err)
			return 1
		}
		printJSON(snap)
		return 0

	default:
		printUsage()
		return 2
	}
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	switch sub {
	case "-h", "--help", "help":
		printUsage()
		os.Exit(0)
	case "serve":
		os.Exit(runServe(args))
	case "demo":
		os.Exit(runDemo(args))
	case "off":
		os.Exit(runOff(args))
	case "set", "effect", "clear", "state":
		os.Exit(runClient(sub, args))
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", sub)
		printUsage()
		os.Exit(2)
	}
}
