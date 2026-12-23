package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

type voiceAction string

const (
	manualSpeak voiceAction = "speak"
	manualAbort voiceAction = "abort"
	manualEnd   voiceAction = "end"
)

var voiceActions = make(chan voiceAction, 4)

type wakeDetector struct {
	model   *sherpa.KeywordSpotter
	stream  *sherpa.OnlineStream
	preroll [][]float32
	tail    int
	last    time.Time
}

func newWakeDetector() *wakeDetector {
	if err := validateWakeKeywords(kwsDir+"/tokens.txt", kwFile); err != nil {
		log.Fatalf("[wake] %v", err)
	}
	cfg := sherpa.KeywordSpotterConfig{FeatConfig: sherpa.FeatureConfig{SampleRate: sampleRate, FeatureDim: 80}, ModelConfig: sherpa.OnlineModelConfig{Transducer: sherpa.OnlineTransducerModelConfig{Encoder: kwsDir + "/encoder.onnx", Decoder: kwsDir + "/decoder.onnx", Joiner: kwsDir + "/joiner.onnx"}, Tokens: kwsDir + "/tokens.txt", NumThreads: 1, Provider: "cpu"}, MaxActivePaths: 8, KeywordsScore: 2, KeywordsThreshold: .25, KeywordsFile: kwFile}
	model := sherpa.NewKeywordSpotter(&cfg)
	if model == nil {
		log.Fatal("cannot load wake model")
	}
	return &wakeDetector{model: model, stream: sherpa.NewKeywordStream(model)}
}

func validateWakeKeywords(tokensPath, keywordsPath string) error {
	tokenFile, err := os.Open(tokensPath)
	if err != nil {
		return err
	}
	defer tokenFile.Close()
	tokens := make(map[string]bool)
	scanner := bufio.NewScanner(tokenFile)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) > 0 {
			tokens[fields[0]] = true
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	keywordFile, err := os.Open(keywordsPath)
	if err != nil {
		return err
	}
	defer keywordFile.Close()
	scanner = bufio.NewScanner(keywordFile)
	for line := 1; scanner.Scan(); line++ {
		for _, token := range strings.Fields(scanner.Text()) {
			if strings.ContainsAny(token[:1], "@:#") {
				continue
			}
			if !tokens[token] {
				return fmt.Errorf("keyword line %d: unknown token %q", line, token)
			}
		}
	}
	return scanner.Err()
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
		if keyword := w.model.GetResult(w.stream).Keyword; keyword != "" {
			w.reset()
			if time.Since(w.last) < 2*time.Second {
				return false
			}
			w.last = time.Now()
			log.Print("[wake] matched")
			return true
		}
	}
	return false
}

func conversation(root context.Context, recognizer *sherpa.OfflineRecognizer, client **ACP, tts *sherpa.OfflineTts) {
	silence := currentVoiceSettings().Silence
	vad := newVoiceVAD(silence)
	defer func() { sherpa.DeleteVoiceActivityDetector(vad) }()
	wake := newWakeDetector()
	defer sherpa.DeleteKeywordSpotter(wake.model)
	defer func() { sherpa.DeleteOnlineStream(wake.stream) }()
	frames := make(chan *micFrame, 64)
	go capture(root, source(), frames)
	wakeFrames := make(chan *micFrame, 64)
	go capture(root, setting("DIM_WAKE_SOURCE", "thinksmart_mic"), wakeFrames)
	var turn *voiceTurn
	var turnID uint64
	var done <-chan struct{}
	var until time.Time
	var followupStart time.Time
	var cleanUntil time.Time
	var cueDone <-chan struct{}
	var stopCue context.CancelFunc
	var cueTail time.Time
	listening := false
	ended := false
	var musicToken string
	var alert bool
	musicLease := time.NewTicker(5 * time.Second)
	defer musicLease.Stop()
	releaseMusic := func() {
		if musicToken == "" {
			return
		}
		token := musicToken
		musicToken = ""
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = musicCommand(ctx, musicRequest{Command: "voice-release", Query: token})
	}
	defer releaseMusic()
	holdMusic := func() {
		if musicToken == "" {
			var random [16]byte
			_, _ = rand.Read(random[:])
			musicToken = hex.EncodeToString(random[:])
		}
		_, _ = musicCommand(root, musicRequest{Command: "voice-hold", Query: musicToken})
	}
	startCue := func(name string, samples []byte) {
		if stopCue != nil {
			stopCue()
		}
		if !currentVoiceSettings().Cues {
			return
		}
		ctx, cancel := context.WithCancel(root)
		stopCue = cancel
		cueDone = playCue(ctx, name, samples)
	}
	startListening := func(seconds time.Duration) {
		if next := currentVoiceSettings().Silence; next != silence {
			replacement := newVoiceVAD(next)
			sherpa.DeleteVoiceActivityDetector(vad)
			vad, silence = replacement, next
			log.Printf("[vad] silence_ms=%d", silence)
		}
		vad.Reset()
		wake.reset()
		listening, ended = true, false
		until = time.Now().Add(seconds)
		followupStart = time.Time{}
	}
	enterIdle := func() {
		listening, ended = false, true
		followupStart = time.Time{}
		vad.Reset()
		wake.reset()
		panel.transition("idle")
		screenHint("release")
		log.Print("[state] idle")
		if turn == nil {
			releaseMusic()
		}
	}
	startFollowup := func() {
		seconds := currentVoiceSettings().Followup
		if seconds == 0 {
			enterIdle()
			return
		}
		startListening(time.Duration(seconds) * time.Second)
		followupStart = time.Now()
		panel.transition("followup")
		log.Print("[state] followup")
	}
	screenHint("release")
	defer screenHint("release")
	log.Print("[state] idle")
	panel.transition("idle")
	var frame *micFrame
	var lastRaw, lastAEC uint64
	for {
		if frame != nil {
			micFrames.Put(frame)
			frame = nil
		}
		var ok bool
		var input []byte
		var pending <-chan announcement
		if turn == nil && !listening && cueDone == nil && !alert {
			pending = announcements
		}
		select {
		case item := <-pending:
			panel.change(func(state *panelState) { state.voiceAudioBusy = true })
			holdMusic()
			screenHint("hold")
			alert = item.Reminder
			if alert {
				panel.change(func(s *panelState) { s.alarm = item.Text })
			}
			ctx, cancel := context.WithTimeout(root, 30*time.Second)
			ctx = context.WithValue(ctx, announcementVolumeKey{}, item.Volume)
			turn = &voiceTurn{cancel: cancel, done: make(chan struct{})}
			done = turn.done
			ended = true
			go announceVoice(ctx, turn, tts, item)
			continue
		case <-dismissReminder:
			if alert {
				alert = false
				panel.change(func(s *panelState) { s.alarm = "" })
				if turn != nil {
					turn.cancel()
				} else {
					enterIdle()
				}
			}
			continue
		case <-musicLease.C:
			if musicToken != "" {
				holdMusic()
			}
			continue
		case <-root.Done():
			if turn != nil {
				turn.cancel()
				<-turn.done
			}
			return
		case action := <-voiceActions:
			if alert {
				continue
			}
			log.Printf("[control] %s", action)
			if turn != nil {
				turn.cancel()
				cleanUntil = time.Now().Add(220 * time.Millisecond)
			}
			if stopCue != nil {
				stopCue()
			}
			switch action {
			case manualSpeak:
				holdMusic()
				startListening(7 * time.Second)
				screenHint("hold")
				panel.transition("listening")
				log.Print("[state] awake")
			case manualAbort:
				if listening || turn != nil {
					startFollowup()
				}
			case manualEnd:
				enterIdle()
			}
			continue
		case <-cueDone:
			stopCue()
			stopCue = nil
			cueDone = nil
			cueTail = time.Now().Add(320 * time.Millisecond)
			continue
		case <-done:
			panel.change(func(state *panelState) { state.voiceAudioBusy = false })
			returnIdle := turn != nil && (turn.timedOut.Load() || turn.localDone.Load())
			done = nil
			turn = nil
			if alert {
				screenHint("release")
				releaseMusic()
				continue
			}
			if returnIdle && !listening {
				enterIdle()
				continue
			}
			if ended {
				releaseMusic()
			}
			if !listening && !ended {
				startFollowup()
				cleanUntil = time.Now().Add(220 * time.Millisecond)
			}
			continue
		case frame, ok = <-wakeFrames:
			if alert {
				continue
			}
			if !ok {
				wakeFrames = nil
				continue
			}
			if frame == nil {
				wake.reset()
				continue
			}
			panel.Lock()
			hifi := panel.state.speaker.HiFi
			panel.Unlock()
			if lastRaw != 0 && frame.sequence != lastRaw+1 {
				wake.reset()
				vad.Reset()
			}
			lastRaw = frame.sequence
			if hifi && !listening {
				continue
			}
			if cueDone != nil || time.Now().Before(cueTail) {
				continue
			}
			if listening {
				if time.Now().Before(cleanUntil) {
					continue
				}
				input = frame.data[:]
			} else {
				samples, level := bytesToFloat32(frame.data[:])
				if !wake.feed(samples, level) || (turn != nil && turn.echoKeyword.Load()) {
					continue
				}
				if turn != nil {
					turn.cancel()
					log.Print("[state] barge")
				}
				holdMusic()
				startListening(7 * time.Second)
				log.Print("[state] awake")
				panel.transition("listening")
				screenHint("hold")
				startCue("wake", wakeCue)
				continue
			}
		case frame, ok = <-frames:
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
			if lastAEC != 0 && frame.sequence != lastAEC+1 {
				vad.Reset()
			}
			lastAEC = frame.sequence
			if !listening || (cueDone == nil && !time.Now().Before(cueTail) && !time.Now().Before(cleanUntil)) {
				continue
			}
			input = frame.data[:]
		}
		if !listening {
			continue
		}
		if !followupStart.IsZero() {
			until = followupStart.Add(time.Duration(currentVoiceSettings().Followup) * time.Second)
		}
		samples, _ := bytesToFloat32(input)
		vad.AcceptWaveform(samples)
		if vad.IsSpeech() {
			followupStart = time.Time{}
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
			followupStart = time.Time{}
			wake.reset()
			turnID++
			turn.timing = turnTiming{id: turnID, start: time.Now()}
			log.Printf("[state] endpoint id=%d", turnID)
			panel.transition("thinking")
			startCue("thinking", thinkCue)
			go runTurn(ctx, turn, recognizer, client, segment.Samples, tts)
			continue
		}
		if time.Now().After(until) {
			enterIdle()
			startCue("idle", idleCue)
		}
	}
}
