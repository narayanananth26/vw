package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchDirReportsAChangeUntilStopped(t *testing.T) {
	dir := t.TempDir()
	events := make(chan struct{}, 100)
	stop, err := watchDir(dir, 50*time.Millisecond, func() { events <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-time.After(5 * time.Second):
		t.Fatal("no event for a new file")
	}

	stop()
	for len(events) > 0 {
		<-events
	}
	os.WriteFile(filepath.Join(dir, "x"), []byte("2"), 0o644)
	select {
	case <-events:
		t.Error("an event arrived after stop")
	case <-time.After(300 * time.Millisecond):
	}
}
