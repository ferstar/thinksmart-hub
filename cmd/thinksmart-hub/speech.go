package main

import (
	"context"
	"encoding/binary"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

func setting(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func source() string { return setting("DIM_AUDIO_SOURCE", "dim_aec_mic") }
func sink() string   { return setting("DIM_AUDIO_SINK", "dim_aec_sink") }
func loadVoice() *sherpa.OfflineTts {
	dir := setting("DIM_VOICE_DIR", dimHome+"/huayan")
	if _, err := os.Stat(dir + "/voice.onnx"); err != nil {
		log.Printf("[tts] offline voice unavailable: %v", err)
		return nil
	}
	model := sherpa.OfflineTtsModelConfig{Vits: sherpa.OfflineTtsVitsModelConfig{Model: dir + "/voice.onnx", Tokens: dir + "/tokens.txt", DataDir: "/usr/lib/aarch64-linux-gnu/espeak-ng-data", NoiseScale: .667, NoiseScaleW: .8, LengthScale: 1}, NumThreads: 2, Provider: "cpu"}
	return sherpa.NewOfflineTts(&sherpa.OfflineTtsConfig{Model: model, MaxNumSentences: 1})
}

type clauseAudio struct {
	utterance
	containsWake bool
	pcm          *sherpa.GeneratedAudio
	file         string
	backend      string
}

func (chunk clauseAudio) discard() {
	if chunk.backend == "edge" {
		os.Remove(chunk.file)
	}
}

// Encode directly into the buffer supplied by os/exec instead of copying
// the entire generated waveform twice.
type pcmReader struct{ samples []float32 }

func (p *pcmReader) Read(dst []byte) (int, error) {
	if len(p.samples) == 0 {
		return 0, io.EOF
	}
	n := min(len(p.samples), len(dst)/4)
	if n == 0 {
		return 0, io.ErrShortBuffer
	}
	written, err := binary.Encode(dst, binary.LittleEndian, p.samples[:n])
	p.samples = p.samples[written/4:]
	return written, err
}

type clauseQueue struct {
	ready   <-chan clauseAudio
	pending *clauseAudio
}

func (q *clauseQueue) next() (clauseAudio, bool) {
	if q.pending != nil {
		next := *q.pending
		q.pending = nil
		return next, true
	}
	chunk, ok := <-q.ready
	return chunk, ok
}

type replyPCM struct {
	pcmReader
	ctx   context.Context
	turn  *voiceTurn
	queue *clauseQueue
	rate  int
}

func (r *replyPCM) Read(dst []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(r.samples) == 0 {
		select {
		case next, ok := <-r.queue.ready:
			if !ok {
				return 0, io.EOF
			}
			if next.pcm == nil || next.pcm.SampleRate != r.rate || next.backend != "local" || next.cue != "" {
				r.queue.pending = &next
				return 0, io.EOF
			}
			if next.containsWake {
				r.turn.echoKeyword.Store(true)
			}
			panel.speaking(r.ctx, next.text)
			r.samples = next.pcm.Samples
		default:
			return 0, io.EOF
		}
	}
	return r.pcmReader.Read(dst)
}

func (chunk clauseAudio) play(ctx context.Context, turn *voiceTurn, queue *clauseQueue) error {
	defer chunk.discard()
	if chunk.pcm == nil {
		return playFile(ctx, chunk.file)
	}
	cmd := exec.CommandContext(ctx, "pw-play", "--target="+sink(), "--volume="+speechVolume(ctx), "--latency=32ms", "--channels=1", "--format=f32", "--rate="+strconv.Itoa(chunk.pcm.SampleRate), "-")
	// A local reply stays local after the first offline block. Feed the same
	// stream while another clause is ready and keep cancellation tied to the turn.
	if chunk.cue != "" {
		cmd.Stdin = &pcmReader{samples: chunk.pcm.Samples}
		return cmd.Run()
	}
	cmd.Stdin = &replyPCM{pcmReader: pcmReader{samples: chunk.pcm.Samples}, ctx: ctx, turn: turn, queue: queue, rate: chunk.pcm.SampleRate}
	return cmd.Run()
}

// Join only complete short Chinese sentences already waiting behind the first.
// Never wait for more text or join a progress cue, number or partial clause.
func joinSentences(a, b utterance) (utterance, bool) {
	if a.cue != "" || b.cue != "" || utf8.RuneCountInString(a.text)+utf8.RuneCountInString(b.text) > 32 {
		return a, false
	}
	for _, s := range []string{a.text, b.text} {
		last, _ := utf8.DecodeLastRuneInString(s)
		if !strings.ContainsRune("。！？", last) {
			return a, false
		}
	}
	return utterance{text: a.text + b.text}, true
}

func speak(ctx context.Context, turn *voiceTurn, tts *sherpa.OfflineTts, sentences <-chan utterance, mode string) <-chan struct{} {
	finished := make(chan struct{})
	chunks := make(chan clauseAudio, 1)
	keywords, _ := os.ReadFile(kwFile)
	go func() {
		defer close(chunks)
		var edge edgeReply
		defer edge.close()
		useEdge := mode != "local"
		voice := "zh-CN-XiaoxiaoNeural"
		if mode == "yunxi" {
			voice = "zh-CN-YunxiNeural"
		}
		var pending utterance
		for {
			line := pending
			pending = utterance{}
			if line.text == "" {
				var ok bool
				line, ok = <-sentences
				if !ok {
					return
				}
			}
			if ctx.Err() != nil {
				return
			}
			line.text = cleanForTTS(line.text)
			if line.text == "" || (line.cue == "progress" && turn.answerReady.Load()) {
				continue
			}
			firstAnswer := line.cue == "" && turn.answerReady.CompareAndSwap(false, true)
			if firstAnswer {
				turn.timing.clause = time.Since(turn.timing.start)
				panel.change(func(s *panelState) {
					if ctx.Err() == nil {
						s.reply = line.text
						s.progress = ""
					}
				})
			}
			if useEdge && line.cue == "" && !firstAnswer && len(sentences) > 0 {
				next := <-sentences
				next.text = cleanForTTS(next.text)
				joined, ok := joinSentences(line, next)
				if ok {
					line = joined
				} else {
					pending = next
				}
			}
			chunk := clauseAudio{utterance: line}
			for _, entry := range strings.Split(string(keywords), "\n") {
				_, label, ok := strings.Cut(entry, "@")
				label = strings.TrimSpace(label)
				if ok && label != "" && strings.Contains(line.text, label) {
					chunk.containsWake = true
					break
				}
			}
			if line.cue == "progress" || line.cue == "timeout" {
				chunk.file = line.cachedFile()
				chunk.backend = "cache"
			}
			if chunk.file == "" && useEdge {
				chunk.file = edge.synthesize(ctx, line.text, voice)
				chunk.backend = "edge"
				if len(sentences) == 0 && pending.text == "" {
					edge.close()
				}
				if chunk.file == "" {
					useEdge = false
				}
			}
			if chunk.file == "" {
				if ctx.Err() != nil {
					return
				}
				chunk.backend = "local"
				if tts != nil {
					chunk.pcm = tts.Generate(line.text, 0, 1.06)
				}
				if chunk.pcm == nil || len(chunk.pcm.Samples) == 0 {
					chunk.backend = "failed"
				}
			}
			select {
			case chunks <- chunk:
			case <-ctx.Done():
				chunk.discard()
				return
			}
		}
	}()
	go func() {
		defer close(finished)
		t := &turn.timing
		queue := clauseQueue{ready: chunks}
		for chunk, ok := queue.next(); ok; chunk, ok = queue.next() {
			if ctx.Err() != nil || (chunk.cue == "progress" && turn.answerReady.Load()) {
				chunk.discard()
				continue
			}
			if chunk.backend == "failed" {
				t.playFailed = true
				log.Print("[tts] synthesis unavailable")
				continue
			}
			if chunk.cue == "" && t.render == 0 {
				t.render = time.Since(t.start)
				t.backend = chunk.backend
			}
			if chunk.cue == "progress" {
				t.progress = time.Since(t.start)
				t.progressBackend = chunk.backend
			}
			turn.echoKeyword.Store(chunk.containsWake)
			panel.speaking(ctx, chunk.text)
			if err := chunk.play(ctx, turn, &queue); err != nil && ctx.Err() == nil {
				t.playFailed = true
				log.Print("[tts] playback failed")
			}
			if chunk.cue == "" {
				t.played = time.Since(t.start)
			}
		}
	}()
	return finished
}
