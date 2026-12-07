package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSpeakerRouteFixture(t *testing.T) {
	source := os.Getenv("DIM_BT_ROUTE_FIXTURE")
	if source == "" {
		t.Skip("requires a PipeWire source")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- routePhoneAudio(ctx, source) }()
	defer func() {
		cancel()
		<-done
	}()
	for attempt := 0; attempt < 20; attempt++ {
		output, err := exec.Command("pw-link", "-l").Output()
		if err != nil {
			t.Fatal(err)
		}
		links := string(output)
		if strings.Contains(links, source) && strings.Contains(links, "dim-bt-speaker") {
			for _, line := range strings.Split(links, "\n") {
				if strings.Contains(line, "dim-bt-speaker") || strings.Contains(line, sink()+":playback") ||
					strings.Contains(line, source) {
					t.Log(line)
				}
			}
			if strings.Contains(links, "output.dim-bt-speaker:output") && strings.Contains(links, "> "+sink()+":playback") {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("speaker playback did not attach to the echo-cancel sink")
}
