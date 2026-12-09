//go:build !linux

package baymi

import "errors"

// ErrUnsupportedPlatform is returned by OpenGPIO on non-Linux operating systems.
var ErrUnsupportedPlatform = errors.New("Linux GPIO v2 chardev is only supported on Linux")

// GPIOStrip is a stub on non-Linux platforms so the package builds everywhere.
type GPIOStrip struct{}

// OpenGPIO returns ErrUnsupportedPlatform on non-Linux platforms.
func OpenGPIO(chipPath string, dataPin, clockPin uint32, brightness int, reverse bool) (*GPIOStrip, error) {
	return nil, ErrUnsupportedPlatform
}

// Show returns ErrUnsupportedPlatform on non-Linux platforms.
func (g *GPIOStrip) Show(pixels []RGB) error {
	return ErrUnsupportedPlatform
}

// Close is a no-op on non-Linux platforms.
func (g *GPIOStrip) Close() error {
	return nil
}
