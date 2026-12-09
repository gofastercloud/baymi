// Package baymi ("Blinkt and you'll miss it") is a zero-dependency Go library,
// localhost lease/effect arbiter, and CLI for driving a Pimoroni Blinkt!
// (8 APA102 LEDs on BCM 23 data, 24 clock) over the Linux GPIO v2 chardev ABI.
package baymi

import (
	"fmt"
	"math"
)

const (
	// LEDs is the number of APA102 LEDs on a Pimoroni Blinkt! board.
	LEDs = 8
	// DataPin is the default BCM GPIO pin for APA102 data.
	DataPin = 23
	// ClockPin is the default BCM GPIO pin for APA102 clock.
	ClockPin = 24
)

// RGB represents an 8-bit red/green/blue pixel.
type RGB struct {
	R, G, B uint8
}

// FormatHex returns c formatted as "#rrggbb".
func (c RGB) FormatHex() string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

var (
	Red   = RGB{255, 0, 0}
	Amber = RGB{255, 110, 0}
	Green = RGB{0, 255, 0}
	Off   = RGB{0, 0, 0}
)

// Strip is an abstract LED strip output (implemented by GPIOStrip on Linux).
type Strip interface {
	Show(pixels []RGB) error
	Close() error
}

// Solid returns a slice of LEDs pixels all set to c.
func Solid(c RGB) []RGB {
	out := make([]RGB, LEDs)
	for i := range out {
		out[i] = c
	}
	return out
}

// ClampBrightness clamps brightness to the APA102 5-bit range [1, 31].
func ClampBrightness(brightness int) uint8 {
	if brightness < 1 {
		return 1
	}
	if brightness > 31 {
		return 31
	}
	return uint8(brightness)
}

// Bits builds the APA102 bit stream: 32 zero start bits, one 32-bit word per LED
// (0xE0|level, B, G, R MSB-first), and 36 zero end clock bits.
func Bits(pixels []RGB, level uint8) []uint8 {
	out := make([]uint8, 32, 32+len(pixels)*32+36)
	hdr := byte(0xE0) | (level & 0x1F)
	for _, p := range pixels {
		for _, b := range [4]byte{hdr, p.B, p.G, p.R} {
			for shift := 7; shift >= 0; shift-- {
				out = append(out, (b>>uint(shift))&1)
			}
		}
	}
	out = append(out, make([]uint8, 36)...)
	return out
}

// HSVToRGB converts HSV in [0, 1] to 8-bit RGB, matching Python colorsys.hsv_to_rgb.
func HSVToRGB(h, s, v float64) RGB {
	if s == 0.0 {
		c := uint8(v * 255.0)
		return RGB{c, c, c}
	}
	i := int(math.Floor(h * 6.0))
	f := (h * 6.0) - float64(i)
	p := v * (1.0 - s)
	q := v * (1.0 - s*f)
	t := v * (1.0 - s*(1.0-f))
	i = ((i % 6) + 6) % 6

	var r, g, b float64
	switch i {
	case 0:
		r, g, b = v, t, p
	case 1:
		r, g, b = q, v, p
	case 2:
		r, g, b = p, v, t
	case 3:
		r, g, b = p, q, v
	case 4:
		r, g, b = t, p, v
	case 5:
		r, g, b = v, p, q
	}
	return RGB{uint8(r * 255.0), uint8(g * 255.0), uint8(b * 255.0)}
}

// EqualPixels reports whether two pixel slices have identical contents.
func EqualPixels(a, b []RGB) bool {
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
