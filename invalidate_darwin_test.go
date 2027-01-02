package main

import "testing"

func TestInvalidateDoesNothingUnlessCaptured(t *testing.T) {
	var inval invalidator
	if err := inval.invalidate("/a"); err != nil {
		t.Errorf("before capture: %v", err)
	}

	// no mount is running, so there is no handle to capture
	if err := inval.capture(); err == nil {
		t.Fatal("capture succeeded outside a mount")
	}
	if err := inval.invalidate("/a"); err != nil {
		t.Errorf("after a failed capture: %v", err)
	}

	inval.ready = true
	inval.release()
	if err := inval.invalidate("/a"); err != nil {
		t.Errorf("after release: %v", err)
	}
}
