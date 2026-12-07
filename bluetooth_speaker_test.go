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
	target := setting("DIM_BT_ROUTE_TARGET", sink())
	go func() { done <- routePhoneAudio(ctx, source, target) }()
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
				if strings.Contains(line, "dim-bt-speaker") || strings.Contains(line, target+":playback") ||
					strings.Contains(line, source) {
					t.Log(line)
				}
			}
			if strings.Contains(links, "output.dim-bt-speaker:output") && strings.Contains(links, "> "+target+":playback") {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("speaker playback did not attach to the requested sink")
}

func TestSpeakerActivityCooldown(t *testing.T) {
	var activity speakerActivity
	now := time.Now()
	phone := speakerDevice{Address: "phone", Connected: true, Streaming: true}
	activity.update([]speakerDevice{phone}, now)
	phone.Streaming = false
	activity.update([]speakerDevice{phone}, now.Add(19*time.Second))
	if activity.address == "" {
		t.Fatal("cooldown ended too early")
	}
	activity.update([]speakerDevice{phone}, now.Add(20*time.Second))
	if activity.address != "" {
		t.Fatal("cooldown did not end")
	}
	phone.Streaming = true
	activity.update([]speakerDevice{phone}, now)
	activity.update(nil, now)
	if activity.address != "" {
		t.Fatal("disconnect did not clear cooldown")
	}
}
