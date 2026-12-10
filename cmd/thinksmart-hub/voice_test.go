package main

import (
	"os"
	"testing"
)

func TestWakeFixture(t *testing.T) {
	path := os.Getenv("DIM_WAKE_FIXTURE")
	if path == "" {
		t.Skip("requires sampled speech")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(make([]byte, 64000), data...)
	data = append(data, make([]byte, 128000)...)
	w := newWakeDetector()
	for len(data) >= 2048 {
		samples, level := bytesToFloat32(data[:2048])
		if w.feed(samples, level) {
			return
		}
		data = data[2048:]
	}
	t.Fatal("wake phrase missed")
}
