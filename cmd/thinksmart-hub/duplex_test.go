package main

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

func TestDuplexResidualEcho(t *testing.T) {
	var d duplexInput
	d.observeRaw(.08)
	if !d.strong(.01) {
		t.Fatal("gated quiet speech during thinking")
	}
	turn := new(voiceTurn)
	turn.beginPlayback("今天北京天气晴朗")
	d.observePlayback(turn)
	if d.strong(.02) || !d.strong(.04) {
		t.Fatal("expected rejection of attenuated playback and acceptance of near speech")
	}
	d.rawAt = time.Now().Add(-time.Second)
	if !d.strong(.01) {
		t.Fatal("stale raw audio blocked speech")
	}
}

func TestDuplexShortCommands(t *testing.T) {
	for _, command := range []string{"停！", "停止", "等等。"} {
		text := duplexTranscript(command, "今天天气晴", false)
		if !isInterruption(text) {
			t.Errorf("lost interruption %q", command)
		}
		if duplexTranscript(command, "请"+speechLetters(command)+"一下", true) != "" {
			t.Errorf("echo triggered interruption for %q", command)
		}
	}
	for _, phrase := range []string{"停止音乐", "等等我有个问题", "停一下再继续"} {
		if isInterruption(phrase) {
			t.Errorf("swallowed longer request %q", phrase)
		}
	}
	if duplexTranscript("等", "", true) != "等" || duplexTranscript("等", "", false) != "" {
		t.Fatal("expected only an early interruption for the prefix 等")
	}
	if duplexTranscript("停", "听听这个", true) != "" || duplexTranscript("啊", "", true) != "" {
		t.Fatal("isolated noise or playback homophone triggered interruption")
	}
}

func TestDuplexEcho(t *testing.T) {
	const reply = "今天北京天气晴朗明天继续升温"
	for _, tc := range []struct{ input, want string }{
		{"天气。", ""},
		{"明天继续升温", ""},
		{"北京天气晴郎明天", ""},
		{"北京的天气晴朗", ""},
		{"今天北京天气，暂停", "暂停"},
		{"明天继续升温换个话题", "换个话题"},
		{"重新讲一遍", "重新讲一遍"},
		{"啊！", ""},
	} {
		if got := withoutEcho(tc.input, reply); got != tc.want {
			t.Errorf("withoutEcho(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}

	var d duplexInput
	turn := new(voiceTurn)
	turn.beginPlayback("还在查，")
	turn.beginPlayback("马上好。")
	d.observePlayback(turn)
	if withoutEcho("在查马上好", d.echo) != "" {
		t.Fatal("missed echo across clause boundary")
	}
	for range echoTailFrames {
		d.observePlayback(nil)
		if d.echo == "" {
			t.Fatal("lost playback reference during tail")
		}
	}
	d.observePlayback(nil)
	if d.echo != "" {
		t.Fatal("stale playback reference")
	}
}

type promptWriter chan string

func (c promptWriter) Write(p []byte) (int, error) {
	c <- string(p)
	return len(p), nil
}

func (c promptWriter) Close() error { return nil }

func TestDuplexCancelLateReply(t *testing.T) {
	writes := make(promptWriter, 4)
	client := &ACP{stdin: writes, lines: make(chan string, 4), sessionID: "test"}
	sentences := make(chan string, 2)
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		done <- client.AskStreaming(ctx, "测试", sentences, func(string, string) {})
	}()
	if prompt := <-writes; !strings.Contains(prompt, "session/prompt") {
		t.Fatal(prompt)
	}
	const chunk = `{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"旧回答。残句"}}}}`
	client.lines <- chunk
	select {
	case first := <-sentences:
		if first != "旧回答。" {
			t.Fatal(first)
		}
	case <-ctx.Done():
		t.Fatal("missing first clause")
	}
	cancel()
	select {
	case notice := <-writes:
		if !strings.Contains(notice, "session/cancel") {
			t.Fatal(notice)
		}
	case <-time.After(time.Second):
		t.Fatal("ACP not cancelled")
	}
	client.lines <- chunk
	client.lines <- `{"id":1,"result":{"stopReason":"cancelled"}}`
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled transport may be reused: %v", err)
	}
	if len(sentences) != 0 {
		t.Fatal("stale reply reached TTS")
	}
}

func TestDuplexPlaybackStops(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	ready := filepath.Join(dir, "ready")
	t.Setenv("PLAYER_READY", ready)
	if err := os.WriteFile(filepath.Join(dir, "pw-play"), []byte("#!/bin/sh\n: > \"$PLAYER_READY\"\nexec /bin/sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "audio.mp3")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		playFile(ctx, path)
		close(done)
	}()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("player failed to start")
		}
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	cancel()
	select {
	case <-done:
		t.Logf("mock player cancellation %v", time.Since(start))
	case <-time.After(500 * time.Millisecond):
		t.Fatal("player still running after cancellation")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cancelled audio file retained")
	}
}

// These are public test_wavs from the small Chinese streaming CTC archive.
// Mixing happens after the simulated AEC stage, without opening any device.
func TestDuplexFixture(t *testing.T) {
	dir, silero := os.Getenv("DIM_DUPLEX_FIXTURE"), os.Getenv("DIM_VAD_FIXTURE")
	if dir == "" || silero == "" {
		t.Skip("requires public Zipformer CTC archive and Silero VAD")
	}
	load := time.Now()
	model := loadDuplexASR(dir)
	if model == nil {
		t.Fatal("missing streaming model")
	}
	defer sherpa.DeleteOnlineRecognizer(model)
	t.Logf("load=%v", time.Since(load))
	vad := newVoiceVAD(silero, 550)
	defer sherpa.DeleteVoiceActivityDetector(vad)
	read := func(name string) []float32 {
		wave := sherpa.ReadWave(filepath.Join(dir, "test_wavs", name))
		if wave == nil || wave.SampleRate != sampleRate {
			t.Fatalf("invalid fixture %s", name)
		}
		return wave.Samples
	}
	user, echo := read("0.wav"), read("1.wav")
	const playback = "重点来想谈三个问题首先呢就是这一轮全球金融动荡的表现"
	var d = duplexInput{model: model}
	defer d.reset()
	for _, tc := range []struct {
		name              string
		user, echo, noise float32
		want              string
	}{
		{"thinking", 1, 0, 0, "对我做"},
		{"onlyEcho", 0, .25, 0, ""},
		{"overlap", 1, .05, 0, "对我做"},
		{"noise", 0, 0, .05, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vad.Reset()
			d.reset()
			var turn voiceTurn
			if tc.echo != 0 {
				turn.beginPlayback(playback)
			}
			rng := rand.New(rand.NewPCG(7, 9))
			frames := make([]float32, sampleRate*3+max(len(user), len(echo)))
			for i, x := range user {
				frames[sampleRate+i] += x * tc.user
			}
			for i, x := range echo {
				frames[sampleRate+i] += x * tc.echo
			}
			for i := range frames {
				frames[i] += tc.noise * (2*rng.Float32() - 1)
			}
			var interrupts, onset, confirmed, end, audible int
			var final string
			start := time.Now()
			for i := 0; i+chunkFloats <= len(frames); i += chunkFloats {
				block := frames[i : i+chunkFloats]
				var power float64
				for _, x := range block {
					power += float64(x * x)
				}
				rms := math.Sqrt(power / chunkFloats)
				if rms >= .00316 && audible == 0 {
					audible = i
				}
				vad.AcceptWaveform(block)
				speech, endpoint := vad.IsSpeech(), !vad.IsEmpty()
				if speech && onset == 0 {
					onset = i
				}
				d.observePlayback(&turn)
				barge, text := d.feed(block, rms, speech, endpoint)
				if barge {
					interrupts++
					confirmed = i
					turn.playing.Store(false)
				}
				if endpoint {
					vad.Reset()
				}
				if text != "" {
					end = i
					final += text
				}
			}
			t.Logf("RTF=%.3f, interrupts=%d, text=%q", time.Since(start).Seconds()*sampleRate/float64(len(frames)), interrupts, final)
			if interrupts > 0 {
				t.Logf("first partial after first loud frame=%dms, after VAD=%dms, before endpoint=%dms", (confirmed+chunkFloats-audible)/16, (confirmed-onset)/16, (end-confirmed)/16)
			}
			if tc.want == "" {
				if interrupts != 0 || final != "" {
					t.Fatal("false interruption")
				}
			} else if interrupts != 1 || !strings.HasPrefix(final, tc.want) || confirmed <= onset || confirmed >= end {
				t.Fatal("missing early interruption or lost utterance start")
			}
		})
	}
	t.Run("rapid", func(t *testing.T) {
		testRapidInterruptions(t, model, silero, user, echo)
	})
}

type fixtureWake struct{}

func (fixtureWake) reset()                       {}
func (fixtureWake) feed([]float32, float64) bool { return true }

func testRapidInterruptions(t *testing.T, model *sherpa.OnlineRecognizer, silero string, user, other []float32) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("PATH", dir)
	if err := os.Symlink("/bin/true", filepath.Join(dir, "busctl")); err != nil {
		t.Fatal(err)
	}
	settings := defaultVoiceSettings
	settings.ASR, settings.Cues = "duplex", false
	oldSettings := liveVoiceSettings.Swap(&settings)
	defer liveVoiceSettings.Store(oldSettings)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	frames, wake := make(chan []byte), make(chan []byte)
	audio := conversationAudio{frames: frames, wakeFrames: wake, wake: fixtureWake{}, online: model, vadPath: silero}
	requests := make(chan voiceInput, 4)
	oldCtx, stopOld := context.WithCancel(ctx)
	defer stopOld()
	old := &voiceTurn{cancel: stopOld, done: make(chan struct{})}
	finish := sync.OnceFunc(func() { close(old.done) })
	old.beginPlayback("请稍候，正在处理您的请求。")
	old.timedOut.Store(true)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		first := true
		audio.run(ctx, nil, func(input voiceInput) *voiceTurn {
			requests <- input
			if first {
				first = false
				return old
			}
			done := make(chan struct{})
			close(done)
			return &voiceTurn{cancel: func() {}, done: done}
		})
	}()
	defer func() {
		finish()
		cancel()
		<-stopped
	}()
	send := func(ch chan []byte, data []byte) {
		select {
		case ch <- data:
		case <-ctx.Done():
			t.Fatal("capture blocked on cancelled turn")
		}
	}
	say := func(samples []float32) {
		pcm, err := binary.Append(nil, binary.LittleEndian, samples)
		if err != nil {
			t.Fatal(err)
		}
		pcm = append(pcm, make([]byte, sampleRate*4)...)
		for len(pcm) >= chunkFloats*4 {
			send(frames, pcm[:chunkFloats*4])
			pcm = pcm[chunkFloats*4:]
		}
	}
	expect := func(prefix string) {
		select {
		case got := <-requests:
			if got.asr != "duplex" || !strings.HasPrefix(got.text, prefix) || len(got.samples) > 0 {
				t.Fatalf("unexpected request: %+v", got)
			}
		case <-ctx.Done():
			t.Fatal("missing request")
		}
	}
	send(wake, make([]byte, chunkFloats*4))
	say(user)
	expect("对我做")
	say(other)
	if oldCtx.Err() == nil {
		t.Fatal("speech did not cancel playback")
	}
	// While the original ACP has not acknowledged cancellation, replace
	// the queued second utterance with a third, without waking again.
	say(user)
	if len(requests) != 0 {
		t.Fatal("overlapping ACP requests")
	}
	finish()
	expect("对我做")
	voiceActions <- manualEnd
	say(other)
	if len(requests) != 0 {
		t.Fatal("speech accepted after end")
	}
}
