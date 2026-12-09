package baymi

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func intPtr(v int) *int           { return &v }
func floatPtr(v float64) *float64 { return &v }

func TestBitsFormat(t *testing.T) {
	pixels := []RGB{{R: 0xAA, G: 0x55, B: 0x0F}}
	stream := Bits(pixels, 2)
	if len(stream) != 100 {
		t.Fatalf("len(stream) = %d, want 100", len(stream))
	}
	for i := 0; i < 32; i++ {
		if stream[i] != 0 {
			t.Fatalf("start bit %d = %d, want 0", i, stream[i])
		}
	}
	wantBytes := [4]byte{0xE2, 0x0F, 0x55, 0xAA}
	for bIdx, want := range wantBytes {
		var got byte
		for bit := 0; bit < 8; bit++ {
			got = (got << 1) | stream[32+bIdx*8+bit]
		}
		if got != want {
			t.Errorf("byte %d = 0x%02X, want 0x%02X", bIdx, got, want)
		}
	}
	for i := 64; i < 100; i++ {
		if stream[i] != 0 {
			t.Fatalf("end bit %d = %d, want 0", i, stream[i])
		}
	}
}

func TestParseColor(t *testing.T) {
	tests := []struct {
		in      string
		want    RGB
		wantErr bool
	}{
		{"red", RGB{255, 0, 0}, false},
		{"AMBER", RGB{255, 110, 0}, false},
		{"blue", RGB{0, 80, 255}, false},
		{"#123456", RGB{0x12, 0x34, 0x56}, false},
		{"00ff80", RGB{0x00, 0xff, 0x80}, false},
		{"off", Off, false},
		{"", RGB{}, true},
		{"not-a-colour", RGB{}, true},
		{"#12345", RGB{}, true},
	}
	for _, tc := range tests {
		got, err := ParseColor(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseColor(%q): expected error, got %+v", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseColor(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseColor(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestArbiterPriorityExpiryAndFallback(t *testing.T) {
	a := NewArbiter("blocky")
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	if px, active, _ := a.Render(t0); active || px != nil {
		t.Fatalf("expected inactive default, got active=%v px=%v", active, px)
	}
	if st := a.State(t0); st.ActiveSource != "blocky" || len(st.Leases) != 0 {
		t.Fatalf("expected blocky default state, got %+v", st)
	}

	if _, err := a.SetLease(LeaseRequest{
		Source:     "flightdeck",
		Mode:       "pulse",
		Color:      "blue",
		Priority:   intPtr(10),
		TTLSeconds: floatPtr(60),
		Label:      "planning",
	}, t0); err != nil {
		t.Fatalf("SetLease flightdeck: %v", err)
	}

	if _, err := a.SetLease(LeaseRequest{
		Source:     "pi-devops",
		Mode:       "flash",
		Color:      "red",
		Priority:   intPtr(50),
		TTLSeconds: floatPtr(10),
		Label:      "needs attention",
	}, t0); err != nil {
		t.Fatalf("SetLease pi-devops: %v", err)
	}

	if st := a.State(t0.Add(2 * time.Second)); st.ActiveSource != "pi-devops" || len(st.Leases) != 2 {
		t.Fatalf("expected pi-devops to win, got %+v", st)
	}
	px, active, anim := a.Render(t0.Add(100 * time.Millisecond))
	if !active || !anim || px[0] != Red {
		t.Fatalf("expected active flashing red, got active=%v anim=%v px[0]=%+v", active, anim, px[0])
	}

	if st := a.State(t0.Add(11 * time.Second)); st.ActiveSource != "flightdeck" || len(st.Leases) != 1 {
		t.Fatalf("expected flightdeck after pi-devops expiry, got %+v", st)
	}

	if px, active, _ := a.Render(t0.Add(61 * time.Second)); active || px != nil {
		t.Fatalf("expected fallback to blocky after all leases expire, got active=%v", active)
	}
}

func TestArbiterBarPixelsAndEffects(t *testing.T) {
	a := NewArbiter()
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	if _, err := a.SetLease(LeaseRequest{
		Source: "flightdeck",
		Mode:   "bar",
		Color:  "green",
		Count:  3,
	}, t0); err != nil {
		t.Fatalf("SetLease bar: %v", err)
	}
	px, active, anim := a.Render(t0)
	if !active || anim {
		t.Fatalf("expected static bar, got active=%v anim=%v", active, anim)
	}
	for i := 0; i < LEDs; i++ {
		want := Off
		if i < 3 {
			want = Green
		}
		if px[i] != want {
			t.Fatalf("bar pixel[%d] = %+v, want %+v", i, px[i], want)
		}
	}

	if _, err := a.TriggerEffect(EffectRequest{
		Mode:            "wipe-right",
		Color:           "cyan",
		DurationSeconds: 1.0,
		Source:          "flightdeck",
		Label:           "agent opened",
	}, t0); err != nil {
		t.Fatalf("TriggerEffect: %v", err)
	}
	if _, active, anim := a.Render(t0.Add(300 * time.Millisecond)); !active || !anim {
		t.Fatalf("expected animating effect at 300ms, got active=%v anim=%v", active, anim)
	}
	pxAfter, active, anim := a.Render(t0.Add(1100 * time.Millisecond))
	if !active || anim || pxAfter[0] != Green || pxAfter[3] != Off {
		t.Fatalf("expected bar lease to resume after effect, got active=%v anim=%v px=%v", active, anim, pxAfter)
	}

	if _, err := a.SetLease(LeaseRequest{
		Source:   "custom",
		Mode:     "pixels",
		Pixels:   []string{"red", "amber", "yellow", "green", "cyan", "blue", "purple", "white"},
		Priority: intPtr(20),
	}, t0); err != nil {
		t.Fatalf("SetLease pixels: %v", err)
	}
	pxCustom, active, _ := a.Render(t0)
	if !active || pxCustom[0] != Red || pxCustom[7] != (RGB{255, 255, 255}) {
		t.Fatalf("unexpected custom pixels: %v", pxCustom)
	}

	if _, err := a.SetLease(LeaseRequest{Source: "idle", Mode: "solid", Color: "red"}, t0); err == nil {
		t.Fatal("expected error for reserved default source 'idle'")
	}
}

func TestClientAndHTTPHandlerEndToEnd(t *testing.T) {
	a := NewArbiter("blocky")
	srv := httptest.NewServer(NewHandler(a))
	defer srv.Close()

	client := NewClient(srv.URL)
	ctx := context.Background()

	snap, err := client.SetLease(ctx, LeaseRequest{
		Source: "flightdeck",
		Mode:   "pulse",
		Color:  "amber",
		Label:  "building",
	})
	if err != nil || snap.Source != "flightdeck" || snap.Label != "building" {
		t.Fatalf("SetLease: snap=%+v err=%v", snap, err)
	}

	st, err := client.State(ctx)
	if err != nil || st.ActiveSource != "flightdeck" || len(st.Leases) != 1 {
		t.Fatalf("State: st=%+v err=%v", st, err)
	}

	eff, err := client.TriggerEffect(ctx, EffectRequest{
		Mode:            "wipe-left",
		Color:           "red",
		DurationSeconds: 0.5,
		Source:          "flightdeck",
	})
	if err != nil || eff.Mode != "wipe-left" {
		t.Fatalf("TriggerEffect: eff=%+v err=%v", eff, err)
	}

	cleared, err := client.ClearLease(ctx, "flightdeck")
	if err != nil || !cleared {
		t.Fatalf("ClearLease: cleared=%v err=%v", cleared, err)
	}

	st, err = client.State(ctx)
	if err != nil || st.ActiveSource != "blocky" || len(st.Leases) != 0 {
		t.Fatalf("State after clear: st=%+v err=%v", st, err)
	}
}
