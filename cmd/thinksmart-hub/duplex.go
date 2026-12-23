package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

var duplexAvailable atomic.Bool

func loadDuplexASR(dir string) *sherpa.OnlineRecognizer {
	if dir == "" {
		return nil
	}
	model, tokens := filepath.Join(dir, "model.int8.onnx"), filepath.Join(dir, "tokens.txt")
	for _, path := range []string{model, tokens} {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			log.Printf("[duplex] missing %s, using local offline ASR", filepath.Base(path))
			return nil
		}
	}
	return sherpa.NewOnlineRecognizer(&sherpa.OnlineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: sampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OnlineModelConfig{
			Zipformer2Ctc: sherpa.OnlineZipformer2CtcModelConfig{Model: model},
			Tokens:        tokens, NumThreads: 2, Provider: "cpu",
		},
		DecodingMethod: "greedy_search",
	})
}

// Keep the last two spoken clauses across playback gaps. Synthesized but
// queued text is not a valid echo reference.
type playbackText struct {
	previous, current string
}

func (t *voiceTurn) beginPlayback(text string) {
	ref := &playbackText{current: speechLetters(text)}
	if last := t.playback.Load(); last != nil {
		ref.previous = last.current
	}
	t.playback.Store(ref)
	t.playing.Store(true)
}

func speechLetters(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

func isInterruption(text string) bool {
	switch speechLetters(text) {
	case "停", "停止", "等等":
		return true
	}
	return false
}

// Ordinary one-character fragments and playback homophones stay gated.
func duplexTranscript(raw, echo string, partial bool) string {
	switch speechLetters(raw) {
	case "停":
		if !strings.ContainsAny(echo, "停听厅庭挺亭") {
			return "停"
		}
	case "等":
		if partial && !strings.ContainsAny(echo, "等灯登邓") {
			return "等"
		}
	}
	return withoutEcho(raw, echo)
}

// Match any offset within recent playback. Allow one transcription error
// per four characters, including an inserted or omitted word. A residual
// echo may precede an actual interruption in the same VAD segment.
func withoutEcho(text, playback string) string {
	heard := []rune(speechLetters(text))
	if len(heard) < 2 {
		return ""
	}
	if playback == "" {
		return strings.TrimSpace(text)
	}
	ref := []rune(playback)
	row := make([]int, len(ref)+1)
	matched := 0
	for i, r := range heard {
		diag := row[0]
		row[0] = i + 1
		best := row[0]
		for j, other := range ref {
			cost := diag
			if r != other {
				cost++
			} else {
				// Only trim through an actual match. A deletion at the
				// boundary could otherwise consume the user's first word.
				best = min(best, cost)
			}
			diag = row[j+1]
			row[j+1] = min(cost, row[j]+1, diag+1)
		}
		if best <= (i+1)/4 {
			matched = i + 1
		}
	}
	if len(heard)-matched < 2 && matched >= 2 {
		return ""
	}
	if matched >= 3 {
		return string(heard[matched:])
	}
	return strings.TrimSpace(text)
}

const (
	// 384 ms leaves room for speech in the first CTC chunk.
	prerollFrames   = 12
	echoTailFrames  = 12
	maxDuplexFrames = 12 * sampleRate / chunkFloats
)

type duplexInput struct {
	model        *sherpa.OnlineRecognizer
	stream       *sherpa.OnlineStream
	preroll      [prerollFrames][]float32
	next         int
	reference    *playbackText
	tail         int
	echo         string
	started      time.Time
	frames       int
	strongFrames int
	confirmed    bool
	rawPeak      float64
	rawAt        time.Time
}

func (d *duplexInput) resetSegment() {
	if d.stream != nil {
		sherpa.DeleteOnlineStream(d.stream)
	}
	d.stream = nil
	d.preroll = [prerollFrames][]float32{}
	d.next, d.frames, d.strongFrames = 0, 0, 0
	d.confirmed = false
	d.echo = ""
}

func (d *duplexInput) reset() {
	d.resetSegment()
	d.reference, d.tail = nil, 0
	d.rawPeak = 0
	d.rawAt = time.Time{}
}

// The two existing PipeWire captures are asynchronous. Hold a decaying
// peak across a few frames instead of assuming sample alignment. Only
// apply the relative gate while the assistant is audible, before barge-in.
func (d *duplexInput) observeRaw(rms float64) {
	d.rawPeak = max(rms, d.rawPeak*.8)
	d.rawAt = time.Now()
}

func (d *duplexInput) strong(rms float64) bool {
	if rms < .00316 {
		return false
	}
	if d.reference == nil || d.confirmed || time.Since(d.rawAt) > 160*time.Millisecond {
		return true
	}
	// Audio attenuated by more than 10 dB is likely residual far-end speech.
	return rms >= .316*d.rawPeak
}

func (d *duplexInput) observePlayback(turn *voiceTurn) {
	last := d.reference
	if turn != nil && turn.playing.Load() {
		d.reference = turn.playback.Load()
		d.tail = echoTailFrames
	} else if d.tail > 0 {
		d.tail--
	} else {
		d.reference = nil
	}
	// Pin the reference for the entire candidate, even if the turn ends
	// before ASR produces its first token.
	if d.reference != nil && !d.confirmed {
		if d.echo == "" || d.stream == nil {
			d.echo = d.reference.previous + d.reference.current
		} else if d.reference != last {
			// A single VAD segment can span several short clauses.
			ref := []rune(d.echo + d.reference.current)
			d.echo = string(ref[max(0, len(ref)-192):])
		}
	} else if d.stream == nil {
		d.echo = ""
	}
}

// feed runs on the capture loop. Only VAD-positive segments allocate a
// decoder stream. Confirmation and endpoint use the very same stream.
func (d *duplexInput) feed(samples []float32, rms float64, speech, endpoint bool) (interrupt bool, final string) {
	if d.stream == nil {
		if !speech && !endpoint {
			d.preroll[d.next] = samples
			d.next = (d.next + 1) % len(d.preroll)
			return false, ""
		}
		d.started = time.Now()
		d.stream = sherpa.NewOnlineStream(d.model)
		for i := range d.preroll {
			frame := d.preroll[(d.next+i)%len(d.preroll)]
			if frame != nil {
				d.stream.AcceptWaveform(sampleRate, frame)
			}
		}
	}
	d.frames++
	if d.strong(rms) {
		d.strongFrames++
	}
	d.stream.AcceptWaveform(sampleRate, samples)
	if endpoint {
		// Complete the last 640 ms encoder chunk, including its lookahead.
		d.stream.AcceptWaveform(sampleRate, make([]float32, sampleRate*8/10))
		d.stream.InputFinished()
		defer d.resetSegment()
	}
	decoded := false
	for d.model.IsReady(d.stream) {
		d.model.Decode(d.stream)
		decoded = true
	}
	if (!decoded || d.confirmed) && !endpoint {
		return false, ""
	}
	if d.strongFrames < 4 {
		return false, ""
	}
	text := duplexTranscript(d.model.GetResult(d.stream).Text, d.echo, !endpoint)
	if text == "" {
		return false, ""
	}
	interrupt = !d.confirmed
	d.confirmed = true
	if endpoint {
		return interrupt, text
	}
	return interrupt, ""
}

type voiceInput struct {
	samples []float32
	text    string
	asr     string
}
