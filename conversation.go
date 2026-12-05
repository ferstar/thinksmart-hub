package main

import (
	"context"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"log"
	"time"
)

type wakeDetector struct {
	model   *sherpa.KeywordSpotter
	stream  *sherpa.OnlineStream
	preroll [][]float32
	tail    int
	last    time.Time
}

func newWakeDetector() *wakeDetector {
	cfg := sherpa.KeywordSpotterConfig{FeatConfig: sherpa.FeatureConfig{SampleRate: sampleRate, FeatureDim: 80}, ModelConfig: sherpa.OnlineModelConfig{Transducer: sherpa.OnlineTransducerModelConfig{Encoder: kwsDir + "/encoder.onnx", Decoder: kwsDir + "/decoder.onnx", Joiner: kwsDir + "/joiner.onnx"}, Tokens: kwsDir + "/tokens.txt", NumThreads: 1, Provider: "cpu"}, MaxActivePaths: 8, KeywordsScore: 2, KeywordsThreshold: .25, KeywordsFile: kwFile}
	model := sherpa.NewKeywordSpotter(&cfg)
	if model == nil {
		log.Fatal("cannot load wake model")
	}
	return &wakeDetector{model: model, stream: sherpa.NewKeywordStream(model)}
}
func (w *wakeDetector) reset() {
	sherpa.DeleteOnlineStream(w.stream)
	w.stream = sherpa.NewKeywordStream(w.model)
	w.preroll = nil
	w.tail = 0
}
func (w *wakeDetector) feed(samples []float32, rms float64) bool {
	if rms >= .00316 {
		w.tail = 32
	} else if w.tail == 0 {
		w.preroll = append(w.preroll, samples)
		if len(w.preroll) > 3 {
			w.preroll = w.preroll[1:]
		}
		return false
	} else {
		w.tail--
	}
	blocks := append(w.preroll, samples)
	w.preroll = nil
	for _, block := range blocks {
		boost := make([]float32, len(block))
		for i, v := range block {
			boost[i] = max(-1, min(1, v*3.16))
		}
		w.stream.AcceptWaveform(sampleRate, boost)
	}
	for w.model.IsReady(w.stream) {
		w.model.Decode(w.stream)
		if w.model.GetResult(w.stream).Keyword != "" {
			w.reset()
			if time.Since(w.last) < 2*time.Second {
				return false
			}
			w.last = time.Now()
			return true
		}
	}
	return false
}

func conversation(root context.Context, recognizer *sherpa.OfflineRecognizer, client **ACP, vad *sherpa.VoiceActivityDetector, tts *sherpa.OfflineTts) {
	wake := newWakeDetector()
	defer sherpa.DeleteKeywordSpotter(wake.model)
	defer func() { sherpa.DeleteOnlineStream(wake.stream) }()
	frames := make(chan []byte, 64)
	go capture(root, source(), frames)
	wakeFrames := make(chan []byte, 64)
	go capture(root, setting("DIM_WAKE_SOURCE", "thinksmart_mic"), wakeFrames)
	var turn *voiceTurn
	var done <-chan struct{}
	var until time.Time
	var cleanUntil time.Time
	var cueDone <-chan struct{}
	var cueTail time.Time
	listening := false
	screenHint("release")
	defer screenHint("release")
	log.Print("[state] idle")
	panel.transition("idle")
	for {
		var input []byte
		select {
		case <-cueDone:
			cueDone = nil
			cueTail = time.Now().Add(320 * time.Millisecond)
			continue
		case <-done:
			done = nil
			turn = nil
			if !listening {
				listening = true
				until = time.Now().Add(6 * time.Second)
				vad.Reset()
				log.Print("[state] followup")
				panel.transition("followup")
				cleanUntil = time.Now().Add(220 * time.Millisecond)
			}
			continue
		case frame, ok := <-wakeFrames:
			if !ok {
				wakeFrames = nil
				continue
			}
			if frame == nil {
				wake.reset()
				continue
			}
			if cueDone != nil || time.Now().Before(cueTail) {
				continue
			}
			if listening {
				if time.Now().Before(cleanUntil) {
					continue
				}
				input = frame
			} else {
				samples, level := bytesToFloat32(frame)
				if !wake.feed(samples, level) || (turn != nil && turn.echoKeyword.Load()) {
					continue
				}
				if turn != nil {
					turn.cancel()
					log.Print("[state] barge")
				}
				vad.Reset()
				listening = true
				until = time.Now().Add(7 * time.Second)
				log.Print("[state] awake")
				panel.transition("listening")
				screenHint("hold")
				cueDone = playCue(root, "wake", wakeCue)
				continue
			}
		case frame, ok := <-frames:
			if !ok {
				if turn != nil {
					turn.cancel()
					<-turn.done
				}
				return
			}
			if frame == nil {
				wake.reset()
				vad.Reset()
				continue
			}
			if !listening || (cueDone == nil && !time.Now().Before(cueTail) && !time.Now().Before(cleanUntil)) {
				continue
			}
			input = frame
		}
		samples, _ := bytesToFloat32(input)
		vad.AcceptWaveform(samples)
		if vad.IsSpeech() {
			until = time.Now().Add(2 * time.Second)
		}
		if !vad.IsEmpty() {
			segment := vad.Front()
			vad.Reset()
			if turn != nil {
				turn.cancel()
				<-turn.done
			}
			ctx, cancel := context.WithTimeout(root, 90*time.Second)
			turn = &voiceTurn{cancel: cancel, done: make(chan struct{})}
			done = turn.done
			listening = false
			wake.reset()
			log.Print("[state] endpoint")
			panel.transition("thinking")
			cueDone = playCue(root, "thinking", thinkCue)
			go runTurn(ctx, turn, recognizer, client, segment.Samples, tts)
			continue
		}
		if time.Now().After(until) {
			listening = false
			vad.Reset()
			wake.reset()
			log.Print("[state] idle")
			panel.transition("idle")
			cueDone = playCue(root, "idle", idleCue)
			screenHint("release")
		}
	}
}
