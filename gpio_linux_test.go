//go:build linux

package baymi

import (
	"testing"
	"unsafe"
)

func TestGPIOV2ABIStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(gpioV2LineValues{}); got != 16 {
		t.Errorf("sizeof(gpioV2LineValues) = %d, want 16", got)
	}
	if got := unsafe.Sizeof(gpioV2LineAttribute{}); got != 16 {
		t.Errorf("sizeof(gpioV2LineAttribute) = %d, want 16", got)
	}
	if got := unsafe.Sizeof(gpioV2LineConfigAttribute{}); got != 24 {
		t.Errorf("sizeof(gpioV2LineConfigAttribute) = %d, want 24", got)
	}
	if got := unsafe.Sizeof(gpioV2LineConfig{}); got != 272 {
		t.Errorf("sizeof(gpioV2LineConfig) = %d, want 272", got)
	}
	if got := unsafe.Sizeof(gpioV2LineRequest{}); got != 592 {
		t.Errorf("sizeof(gpioV2LineRequest) = %d, want 592", got)
	}
	if gpioV2GetLineIoctl != 0xC250B407 {
		t.Errorf("gpioV2GetLineIoctl = 0x%X, want 0xC250B407", gpioV2GetLineIoctl)
	}
	if gpioV2LineSetValuesIoctl != 0xC010B40F {
		t.Errorf("gpioV2LineSetValuesIoctl = 0x%X, want 0xC010B40F", gpioV2LineSetValuesIoctl)
	}
}
