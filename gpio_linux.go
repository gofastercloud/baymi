//go:build linux

package baymi

import (
	"fmt"
	"syscall"
	"unsafe"
)

// Linux GPIO character device v2 ABI constants from <linux/gpio.h>.
const (
	gpioMaxNameSize        = 32
	gpioV2LinesMax         = 64
	gpioV2LineNumAttrsMax  = 10
	gpioV2LineFlagOutput   = uint64(1) << 3
	gpioV2LineAttrIDOutput = uint32(2)

	// _IOWR(0xB4, 0x07, sizeof(struct gpio_v2_line_request) == 592)
	gpioV2GetLineIoctl = uintptr((3 << 30) | (592 << 16) | (0xB4 << 8) | 0x07)
	// _IOWR(0xB4, 0x0F, sizeof(struct gpio_v2_line_values) == 16)
	gpioV2LineSetValuesIoctl = uintptr((3 << 30) | (16 << 16) | (0xB4 << 8) | 0x0F)
)

type gpioV2LineValues struct {
	Bits uint64
	Mask uint64
}

type gpioV2LineAttribute struct {
	ID      uint32
	Padding uint32
	Value   uint64
}

type gpioV2LineConfigAttribute struct {
	Attr gpioV2LineAttribute
	Mask uint64
}

type gpioV2LineConfig struct {
	Flags    uint64
	NumAttrs uint32
	Padding  [5]uint32
	Attrs    [gpioV2LineNumAttrsMax]gpioV2LineConfigAttribute
}

type gpioV2LineRequest struct {
	Offsets         [gpioV2LinesMax]uint32
	Consumer        [gpioMaxNameSize]byte
	Config          gpioV2LineConfig
	NumLines        uint32
	EventBufferSize uint32
	Padding         [5]uint32
	FD              int32
}

// GPIOStrip drives an APA102 Blinkt! strip over Linux GPIO v2 chardev (/dev/gpiochip0).
type GPIOStrip struct {
	fd      int
	level   uint8
	reverse bool
}

// OpenGPIO requests the data and clock lines as outputs (initially low) on chipPath.
func OpenGPIO(chipPath string, dataPin, clockPin uint32, brightness int, reverse bool) (*GPIOStrip, error) {
	if chipPath == "" {
		chipPath = "/dev/gpiochip0"
	}
	chipFD, err := syscall.Open(chipPath, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", chipPath, err)
	}
	defer syscall.Close(chipFD)

	var req gpioV2LineRequest
	req.Offsets[0] = dataPin
	req.Offsets[1] = clockPin
	req.NumLines = 2
	copy(req.Consumer[:], "baymi")
	req.Config.Flags = gpioV2LineFlagOutput
	req.Config.NumAttrs = 1
	req.Config.Attrs[0] = gpioV2LineConfigAttribute{
		Attr: gpioV2LineAttribute{
			ID:    gpioV2LineAttrIDOutput,
			Value: 0, // both DATA and CLOCK start LOW (inactive)
		},
		Mask: 0b11,
	}

	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(chipFD),
		gpioV2GetLineIoctl,
		uintptr(unsafe.Pointer(&req)),
	)
	if errno != 0 {
		return nil, fmt.Errorf("GPIO_V2_GET_LINE_IOCTL on %s (pins %d,%d): %w", chipPath, dataPin, clockPin, errno)
	}

	return &GPIOStrip{
		fd:      int(req.FD),
		level:   ClampBrightness(brightness),
		reverse: reverse,
	}, nil
}

func (g *GPIOStrip) setValues(mask, bits uint64) error {
	vals := gpioV2LineValues{Bits: bits, Mask: mask}
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(g.fd),
		gpioV2LineSetValuesIoctl,
		uintptr(unsafe.Pointer(&vals)),
	)
	if errno != 0 {
		return fmt.Errorf("GPIO_V2_LINE_SET_VALUES_IOCTL: %w", errno)
	}
	return nil
}

// Show clocks the APA102 frame for pixels out onto the GPIO data and clock lines.
func (g *GPIOStrip) Show(pixels []RGB) error {
	ordered := pixels
	if g.reverse {
		ordered = make([]RGB, len(pixels))
		for i := range pixels {
			ordered[i] = pixels[len(pixels)-1-i]
		}
	}
	stream := Bits(ordered, g.level)
	for _, bit := range stream {
		// Line index 0 = DATA (mask 0b01), index 1 = CLOCK (mask 0b10).
		if err := g.setValues(0b01, uint64(bit)); err != nil {
			return err
		}
		if err := g.setValues(0b10, 0b10); err != nil {
			return err
		}
		if err := g.setValues(0b10, 0); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the requested GPIO line file descriptor.
func (g *GPIOStrip) Close() error {
	if g.fd >= 0 {
		err := syscall.Close(g.fd)
		g.fd = -1
		return err
	}
	return nil
}
