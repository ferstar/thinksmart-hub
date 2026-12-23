package main

import (
	"bytes"
	"context"
	"encoding/binary"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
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
	text         string
	containsWake bool
	pcm          *sherpa.GeneratedAudio
	file         string
}

func speak(ctx context.Context, turn *voiceTurn, tts *sherpa.OfflineTts, sentences <-chan string, start time.Time, mode string) <-chan struct{} {
	finished := make(chan struct{})
	chunks := make(chan clauseAudio, 1)
	keywords, _ := os.ReadFile(kwFile)
	go func() {
		defer close(chunks)
		first := true
		useEdge := mode != "local"
		voice := "zh-CN-XiaoxiaoNeural"
		if mode == "yunxi" {
			voice = "zh-CN-YunxiNeural"
		}
		for text := range sentences {
			if ctx.Err() != nil {
				return
			}
			text = cleanForTTS(text)
			if text == "" {
				continue
			}
			log.Printf("[dim] %s", text)
			if first {
				log.Printf("[latency] clause_ms=%d", time.Since(start).Milliseconds())
				first = false
			}
			var chunk clauseAudio
			chunk.text = text
			for _, line := range strings.Split(string(keywords), "\n") {
				_, label, ok := strings.Cut(line, "@")
				if ok && strings.TrimSpace(label) != "" && strings.Contains(text, strings.TrimSpace(label)) {
					chunk.containsWake = true
				}
			}
			cached := cannedVoiceFile(text)
			if cached != "" {
				chunk.file = cached
			} else if useEdge {
				chunk.file = synthSentence(ctx, text, voice)
			}
			if chunk.file == "" {
				if ctx.Err() != nil {
					return
				}
				if tts == nil {
					continue
				}
				if useEdge {
					log.Print("[tts] Edge unavailable, using offline voice for this reply")
					useEdge = false
				}
				chunk.pcm = tts.GenerateWithCallback(text, 0, 1.06, func([]float32) bool {
					return ctx.Err() == nil
				})
				if chunk.pcm == nil || len(chunk.pcm.Samples) == 0 {
					continue
				}
			}
			select {
			case chunks <- chunk:
			case <-ctx.Done():
				if chunk.file != "" {
					os.Remove(chunk.file)
				}
				return
			}
		}
	}()
	go func() {
		defer close(finished)
		first := true
		for chunk := range chunks {
			if ctx.Err() != nil {
				if chunk.file != "" {
					os.Remove(chunk.file)
				}
				continue
			}
			if first {
				backend := "edge"
				if chunk.pcm != nil {
					backend = "local"
				}
				log.Printf("[latency] render_ms=%d tts=%s", time.Since(start).Milliseconds(), backend)
				first = false
			}
			turn.beginPlayback(chunk.text)
			if chunk.text != progressPhrase {
				turn.spoken.Store(true)
			}
			panel.speaking(ctx, chunk.text)
			turn.echoKeyword.Store(chunk.containsWake)
			if chunk.pcm != nil {
				var pcm bytes.Buffer
				binary.Write(&pcm, binary.LittleEndian, chunk.pcm.Samples)
				cmd := exec.CommandContext(ctx, "pw-play", "--target="+sink(), "--volume="+speechVolume(ctx), "--latency=32ms", "--channels=1", "--format=f32", "--rate="+strconv.Itoa(chunk.pcm.SampleRate), "-")
				cmd.Stdin = &pcm
				if err := cmd.Run(); err != nil && ctx.Err() == nil {
					log.Printf("[tts] playback: %v", err)
				}
			} else {
				playFile(ctx, chunk.file)
			}
			turn.playing.Store(false)
		}
	}()
	return finished
}
