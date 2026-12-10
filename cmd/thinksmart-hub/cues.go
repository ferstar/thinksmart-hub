package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"log"
	"math"
	"os/exec"
	"time"
)

type cueNote struct {
	hz, endHz float64
	ms        int
	peak      float64
}

func cuePCM(notes ...cueNote) []byte {
	const rate = 48000
	var pcm []byte
	for _, note := range notes {
		frames := rate * note.ms / 1000
		for frame := 0; frame < frames; frame++ {
			progress := float64(frame) / float64(frames-1)
			seconds := float64(frame) / rate
			phase := 2 * math.Pi * seconds * (note.hz + (note.endHz-note.hz)*progress/2)
			attack := math.Min(1, seconds/.012)
			envelope := attack * attack * math.Pow(1-progress, 1.5)
			sample := int16(32767 * note.peak * envelope * (0.92*math.Sin(phase) + 0.08*math.Sin(2*phase)))
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(sample))
		}
	}
	return pcm
}

var (
	wakeCue  = cuePCM(cueNote{554, 554, 86, .13}, cueNote{740, 740, 126, .12})
	thinkCue = cuePCM(cueNote{784, 784, 96, .30})
	idleCue  = cuePCM(cueNote{659, 659, 100, .29}, cueNote{494, 494, 145, .27})
)

func playCue(root context.Context, name string, pcm []byte) <-chan struct{} {
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ctx, cancel := context.WithTimeout(root, 1500*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, "pw-play", "--target="+sink(), "--latency=32ms", "--rate=48000", "--channels=1", "--format=s16", "-")
		cmd.Stdin = bytes.NewReader(pcm)
		if err := cmd.Run(); err != nil && root.Err() == nil {
			log.Printf("[cue] %s: %v", name, err)
		}
	}()
	return finished
}
