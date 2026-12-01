package main

import "testing"

func TestWindowMaxSizeLiftsTheLinuxMonitorCap(t *testing.T) {
	if w, h := windowMaxSize("linux"); w < 16384 || h < 16384 {
		t.Fatalf("linux limit %dx%d would cap the window below large monitors", w, h)
	}
	for _, goos := range []string{"windows", "darwin"} {
		if w, h := windowMaxSize(goos); w != 0 || h != 0 {
			t.Fatalf("%s must keep no limit, got %dx%d", goos, w, h)
		}
	}
}
