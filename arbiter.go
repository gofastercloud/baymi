package baymi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultAddr is the default localhost bind address for the baymi control API.
const DefaultAddr = "127.0.0.1:8789"

// NamedColours maps human-friendly colour names to RGB values.
var NamedColours = map[string]RGB{
	"red":     {255, 0, 0},
	"amber":   {255, 110, 0},
	"orange":  {255, 90, 0},
	"yellow":  {255, 220, 0},
	"green":   {0, 255, 0},
	"cyan":    {0, 220, 255},
	"blue":    {0, 80, 255},
	"purple":  {160, 0, 255},
	"magenta": {255, 0, 180},
	"pink":    {255, 40, 120},
	"white":   {255, 255, 255},
	"off":     {0, 0, 0},
	"black":   {0, 0, 0},
}

// ParseColor parses a named colour (e.g. "blue", "amber") or hex string ("#ff0080" or "ff0080").
func ParseColor(raw string) (RGB, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return RGB{}, errors.New("empty colour")
	}
	if c, ok := NamedColours[s]; ok {
		return c, nil
	}
	hex := strings.TrimPrefix(s, "#")
	if len(hex) != 6 {
		return RGB{}, fmt.Errorf("unknown colour %q (use a named colour or #RRGGBB)", raw)
	}
	r, err1 := strconv.ParseUint(hex[0:2], 16, 8)
	g, err2 := strconv.ParseUint(hex[2:4], 16, 8)
	b, err3 := strconv.ParseUint(hex[4:6], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return RGB{}, fmt.Errorf("invalid hex colour %q", raw)
	}
	return RGB{R: uint8(r), G: uint8(g), B: uint8(b)}, nil
}

func scaleRGB(c RGB, factor float64) RGB {
	if factor <= 0 {
		return Off
	}
	if factor > 1 {
		factor = 1
	}
	return RGB{
		R: uint8(math.Round(float64(c.R) * factor)),
		G: uint8(math.Round(float64(c.G) * factor)),
		B: uint8(math.Round(float64(c.B) * factor)),
	}
}

// LeaseRequest is the JSON payload for POST /v1/lease.
type LeaseRequest struct {
	Source     string   `json:"source"`
	Mode       string   `json:"mode"`
	Color      string   `json:"color,omitempty"`
	Background string   `json:"background,omitempty"`
	Count      int      `json:"count,omitempty"`
	Period     float64  `json:"period,omitempty"`
	Pixels     []string `json:"pixels,omitempty"`
	Priority   *int     `json:"priority,omitempty"`
	TTLSeconds *float64 `json:"ttl_seconds,omitempty"`
	Label      string   `json:"label,omitempty"`
}

// Lease represents an active Blinkt ownership claim.
type Lease struct {
	Source     string
	Mode       string
	Color      RGB
	Background RGB
	Count      int
	Period     float64
	Pixels     []RGB
	Priority   int
	Label      string
	StartedAt  time.Time
	UpdatedAt  time.Time
	ExpiresAt  time.Time // zero means persistent until cleared
}

// LeaseSnapshot is the JSON-serialisable view of an active lease.
type LeaseSnapshot struct {
	Source     string  `json:"source"`
	Mode       string  `json:"mode"`
	Color      string  `json:"color,omitempty"`
	Count      int     `json:"count,omitempty"`
	Period     float64 `json:"period,omitempty"`
	Priority   int     `json:"priority"`
	Label      string  `json:"label,omitempty"`
	ExpiresInS *int    `json:"expires_in_seconds,omitempty"`
}

// EffectRequest is the JSON payload for POST /v1/effect.
type EffectRequest struct {
	Mode            string  `json:"mode"`
	Color           string  `json:"color,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	Source          string  `json:"source,omitempty"`
	Label           string  `json:"label,omitempty"`
}

// Effect represents a short one-shot animation played over the current state.
type Effect struct {
	Mode      string
	Color     RGB
	Source    string
	Label     string
	StartedAt time.Time
	ExpiresAt time.Time
}

// EffectSnapshot is the JSON-serialisable view of an active effect.
type EffectSnapshot struct {
	Mode        string `json:"mode"`
	Color       string `json:"color,omitempty"`
	Source      string `json:"source,omitempty"`
	Label       string `json:"label,omitempty"`
	RemainingMS int64  `json:"remaining_ms"`
}

// StateSnapshot is returned by GET /v1/state.
type StateSnapshot struct {
	ActiveSource string          `json:"active_source"`
	ActiveEffect *EffectSnapshot `json:"active_effect,omitempty"`
	Leases       []LeaseSnapshot `json:"leases"`
}

// Arbiter coordinates Blinkt ownership between external callers and a default fallback view.
type Arbiter struct {
	defaultSource string

	mu     sync.Mutex
	leases map[string]*Lease
	effect *Effect
	notify chan struct{}
}

// NewArbiter creates a Blinkt lease arbiter. If defaultSource is empty, "idle" is used
// (pass e.g. "blocky" when embedding baymi inside a daemon with its own default display).
func NewArbiter(defaultSource ...string) *Arbiter {
	def := "idle"
	if len(defaultSource) > 0 && strings.TrimSpace(defaultSource[0]) != "" {
		def = strings.TrimSpace(defaultSource[0])
	}
	return &Arbiter{
		defaultSource: def,
		leases:        make(map[string]*Lease),
		notify:        make(chan struct{}, 1),
	}
}

// Notify returns a channel signalled whenever leases or effects change.
func (a *Arbiter) Notify() <-chan struct{} {
	return a.notify
}

func (a *Arbiter) signal() {
	select {
	case a.notify <- struct{}{}:
	default:
	}
}

func (a *Arbiter) pruneLocked(now time.Time) {
	for src, l := range a.leases {
		if !l.ExpiresAt.IsZero() && !now.Before(l.ExpiresAt) {
			delete(a.leases, src)
		}
	}
	if a.effect != nil && !now.Before(a.effect.ExpiresAt) {
		a.effect = nil
	}
}

func snapshotLease(l *Lease, now time.Time) LeaseSnapshot {
	snap := LeaseSnapshot{
		Source:   l.Source,
		Mode:     l.Mode,
		Priority: l.Priority,
		Label:    l.Label,
	}
	if l.Mode != "rainbow" && l.Mode != "pixels" {
		snap.Color = l.Color.FormatHex()
	}
	if l.Mode == "bar" {
		snap.Count = l.Count
	}
	if l.Period > 0 {
		snap.Period = l.Period
	}
	if !l.ExpiresAt.IsZero() {
		rem := int(math.Ceil(l.ExpiresAt.Sub(now).Seconds()))
		if rem < 0 {
			rem = 0
		}
		snap.ExpiresInS = &rem
	}
	return snap
}

func snapshotEffect(e *Effect, now time.Time) *EffectSnapshot {
	if e == nil {
		return nil
	}
	rem := e.ExpiresAt.Sub(now).Milliseconds()
	if rem < 0 {
		rem = 0
	}
	snap := &EffectSnapshot{
		Mode:        e.Mode,
		Source:      e.Source,
		Label:       e.Label,
		RemainingMS: rem,
	}
	if e.Mode != "rainbow" {
		snap.Color = e.Color.FormatHex()
	}
	return snap
}

// SetLease validates and upserts a lease for req.Source.
func (a *Arbiter) SetLease(req LeaseRequest, now time.Time) (LeaseSnapshot, error) {
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return LeaseSnapshot{}, errors.New("source is required")
	}
	if strings.EqualFold(source, a.defaultSource) {
		return LeaseSnapshot{}, fmt.Errorf("source %q is reserved for the default fallback", a.defaultSource)
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "solid"
	}

	var col, bg RGB
	var pixels []RGB
	var err error
	period := req.Period

	switch mode {
	case "solid", "pulse", "flash", "bar":
		col, err = ParseColor(req.Color)
		if err != nil {
			return LeaseSnapshot{}, fmt.Errorf("color: %w", err)
		}
		if req.Background != "" {
			bg, err = ParseColor(req.Background)
			if err != nil {
				return LeaseSnapshot{}, fmt.Errorf("background: %w", err)
			}
		}
		if mode == "pulse" && period <= 0 {
			period = 2.0
		}
		if mode == "flash" && period <= 0 {
			period = 0.6
		}
	case "rainbow":
		if period <= 0 {
			period = 1.2
		}
	case "pixels":
		if len(req.Pixels) != LEDs {
			return LeaseSnapshot{}, fmt.Errorf("pixels mode requires exactly %d colours, got %d", LEDs, len(req.Pixels))
		}
		pixels = make([]RGB, LEDs)
		for i, raw := range req.Pixels {
			pixels[i], err = ParseColor(raw)
			if err != nil {
				return LeaseSnapshot{}, fmt.Errorf("pixels[%d]: %w", i, err)
			}
		}
	default:
		return LeaseSnapshot{}, fmt.Errorf("unsupported mode %q (valid: solid, pulse, flash, bar, rainbow, pixels)", mode)
	}

	count := req.Count
	if count < 0 {
		count = 0
	}
	if count > LEDs {
		count = LEDs
	}

	priority := 10
	if req.Priority != nil {
		priority = *req.Priority
	}

	ttlSec := 60.0
	if req.TTLSeconds != nil {
		ttlSec = *req.TTLSeconds
	}
	if ttlSec < 0 {
		return LeaseSnapshot{}, errors.New("ttl_seconds must be >= 0")
	}

	var expiresAt time.Time
	if ttlSec > 0 {
		expiresAt = now.Add(time.Duration(ttlSec * float64(time.Second)))
	}

	a.mu.Lock()
	a.pruneLocked(now)
	startedAt := now
	if prev, ok := a.leases[source]; ok && prev.Mode == mode {
		startedAt = prev.StartedAt
	}
	lease := &Lease{
		Source:     source,
		Mode:       mode,
		Color:      col,
		Background: bg,
		Count:      count,
		Period:     period,
		Pixels:     pixels,
		Priority:   priority,
		Label:      strings.TrimSpace(req.Label),
		StartedAt:  startedAt,
		UpdatedAt:  now,
		ExpiresAt:  expiresAt,
	}
	a.leases[source] = lease
	snap := snapshotLease(lease, now)
	a.mu.Unlock()

	a.signal()
	return snap, nil
}

// ClearLease removes the lease for source, returning true if one existed.
func (a *Arbiter) ClearLease(source string) bool {
	source = strings.TrimSpace(source)
	a.mu.Lock()
	_, existed := a.leases[source]
	if existed {
		delete(a.leases, source)
	}
	a.mu.Unlock()
	if existed {
		a.signal()
	}
	return existed
}

// ClearAll removes all active leases and any active effect, restoring the default view immediately.
func (a *Arbiter) ClearAll() {
	a.mu.Lock()
	a.leases = make(map[string]*Lease)
	a.effect = nil
	a.mu.Unlock()
	a.signal()
}

// TriggerEffect schedules a short one-shot overlay animation.
func (a *Arbiter) TriggerEffect(req EffectRequest, now time.Time) (EffectSnapshot, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "wipe-right"
	}

	var col RGB
	var err error
	switch mode {
	case "wipe-right", "wipe-left", "flash":
		col, err = ParseColor(req.Color)
		if err != nil {
			return EffectSnapshot{}, fmt.Errorf("color: %w", err)
		}
	case "rainbow":
		// colour unused
	default:
		return EffectSnapshot{}, fmt.Errorf("unsupported effect mode %q (valid: wipe-right, wipe-left, flash, rainbow)", mode)
	}

	dur := req.DurationSeconds
	if dur <= 0 {
		dur = 1.0
	}
	if dur < 0.1 {
		dur = 0.1
	}
	if dur > 10.0 {
		dur = 10.0
	}

	eff := &Effect{
		Mode:      mode,
		Color:     col,
		Source:    strings.TrimSpace(req.Source),
		Label:     strings.TrimSpace(req.Label),
		StartedAt: now,
		ExpiresAt: now.Add(time.Duration(dur * float64(time.Second))),
	}

	a.mu.Lock()
	a.effect = eff
	snap := *snapshotEffect(eff, now)
	a.mu.Unlock()

	a.signal()
	return snap, nil
}

func (a *Arbiter) winningLeaseLocked() *Lease {
	var best *Lease
	for _, l := range a.leases {
		if best == nil || l.Priority > best.Priority || (l.Priority == best.Priority && l.UpdatedAt.After(best.UpdatedAt)) {
			best = l
		}
	}
	return best
}

// State returns the current active owner, active effect, and all unexpired leases.
func (a *Arbiter) State(now time.Time) StateSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.pruneLocked(now)
	list := make([]*Lease, 0, len(a.leases))
	for _, l := range a.leases {
		list = append(list, l)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Priority != list[j].Priority {
			return list[i].Priority > list[j].Priority
		}
		return list[i].UpdatedAt.After(list[j].UpdatedAt)
	})

	activeSource := a.defaultSource
	if len(list) > 0 {
		activeSource = list[0].Source
	}

	snaps := make([]LeaseSnapshot, 0, len(list))
	for _, l := range list {
		snaps = append(snaps, snapshotLease(l, now))
	}
	return StateSnapshot{
		ActiveSource: activeSource,
		ActiveEffect: snapshotEffect(a.effect, now),
		Leases:       snaps,
	}
}

// Render returns the pixels for the highest-priority active effect or lease.
// If active is false, the caller should render its default display.
func (a *Arbiter) Render(now time.Time) (pixels []RGB, active bool, animating bool) {
	a.mu.Lock()
	a.pruneLocked(now)
	eff := a.effect
	lease := a.winningLeaseLocked()
	a.mu.Unlock()

	if eff != nil {
		return renderEffect(eff, now), true, true
	}
	if lease != nil {
		px, anim := renderLease(lease, now)
		return px, true, anim
	}
	return nil, false, false
}

func renderLease(l *Lease, now time.Time) ([]RGB, bool) {
	elapsed := now.Sub(l.StartedAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	switch l.Mode {
	case "solid":
		return Solid(l.Color), false
	case "pulse":
		wave := 0.5 - 0.5*math.Cos(2.0*math.Pi*elapsed/l.Period)
		return Solid(scaleRGB(l.Color, 0.08+0.92*wave)), true
	case "flash":
		phase := math.Mod(elapsed, l.Period) / l.Period
		if phase < 0.5 {
			return Solid(l.Color), true
		}
		return Solid(l.Background), true
	case "bar":
		out := Solid(l.Background)
		for i := 0; i < l.Count && i < LEDs; i++ {
			out[i] = l.Color
		}
		return out, false
	case "rainbow":
		out := make([]RGB, LEDs)
		offset := elapsed / l.Period
		for i := 0; i < LEDs; i++ {
			hue := math.Mod(float64(i)/float64(LEDs)+offset, 1.0)
			out[i] = HSVToRGB(hue, 1.0, 1.0)
		}
		return out, true
	case "pixels":
		out := make([]RGB, LEDs)
		copy(out, l.Pixels)
		return out, false
	default:
		return Solid(l.Color), false
	}
}

func renderEffect(e *Effect, now time.Time) []RGB {
	total := e.ExpiresAt.Sub(e.StartedAt).Seconds()
	if total <= 0 {
		return Solid(Off)
	}
	progress := now.Sub(e.StartedAt).Seconds() / total
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}

	switch e.Mode {
	case "wipe-right", "wipe-left":
		out := Solid(Off)
		// Head sweeps smoothly across LEDs 0..7 (or 7..0) with a trailing tail.
		head := progress * float64(LEDs+2)
		for i := 0; i < LEDs; i++ {
			pos := float64(i)
			if e.Mode == "wipe-left" {
				pos = float64(LEDs - 1 - i)
			}
			dist := head - pos
			if dist >= 0 && dist <= 3.0 {
				out[i] = scaleRGB(e.Color, 1.0-(dist/3.0))
			}
		}
		return out
	case "flash":
		phase := math.Mod(progress*3.0, 1.0)
		if phase < 0.5 {
			return Solid(e.Color)
		}
		return Solid(Off)
	case "rainbow":
		out := make([]RGB, LEDs)
		for i := 0; i < LEDs; i++ {
			hue := math.Mod(float64(i)/float64(LEDs)+progress*2.0, 1.0)
			out[i] = HSVToRGB(hue, 1.0, 1.0)
		}
		return out
	default:
		return Solid(e.Color)
	}
}

// NewHandler returns an HTTP handler exposing the baymi v1 control API.
func NewHandler(arbiter *Arbiter) http.Handler {
	mux := http.NewServeMux()

	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}

	mux.HandleFunc("/v1/state", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, arbiter.State(time.Now()))
	})

	mux.HandleFunc("/v1/lease", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req LeaseRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid JSON: %v", err)})
				return
			}
			snap, err := arbiter.SetLease(req, time.Now())
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, snap)
		case http.MethodDelete:
			src := strings.TrimSpace(r.URL.Query().Get("source"))
			if src == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source query parameter is required"})
				return
			}
			removed := arbiter.ClearLease(src)
			writeJSON(w, http.StatusOK, map[string]any{"source": src, "cleared": removed})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	})

	mux.HandleFunc("/v1/lease/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		src := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/lease/"))
		if src == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source path segment is required"})
			return
		}
		removed := arbiter.ClearLease(src)
		writeJSON(w, http.StatusOK, map[string]any{"source": src, "cleared": removed})
	})

	mux.HandleFunc("/v1/leases", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		arbiter.ClearAll()
		writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
	})

	mux.HandleFunc("/v1/effect", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req EffectRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid JSON: %v", err)})
			return
		}
		snap, err := arbiter.TriggerEffect(req, time.Now())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, snap)
	})

	return mux
}
