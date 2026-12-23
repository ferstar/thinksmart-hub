package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

const progressPhrase = "还在查，马上好。"
const timeoutPhrase = "刚才处理超时了，要不再试一次？"

func cannedVoiceFile(text string) string {
	name := ""
	switch text {
	case progressPhrase:
		name = "progress.mp3"
	case timeoutPhrase:
		name = "timeout.mp3"
	default:
		return ""
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(modelCfg), "voice-cues", name))
	if err != nil {
		return ""
	}
	file, err := os.CreateTemp("", "dim-prompt-*.mp3")
	if err != nil {
		return ""
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(file.Name())
		return ""
	}
	return file.Name()
}

func streamVoiceReply(ctx context.Context, turn *voiceTurn, client *ACP, tts *sherpa.OfflineTts, text string, start time.Time, mode string) error {
	replyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sentences := make(chan string, 8)
	finished := speak(replyCtx, turn, tts, sentences, start, mode)
	watchDone := make(chan struct{})
	promptDone := make(chan struct{})
	watchStart := time.Now()
	var lastProgress atomic.Int64
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		heartbeat := false
		for {
			select {
			case <-replyCtx.Done():
				return
			case <-promptDone:
				return
			case <-ticker.C:
				elapsed := time.Since(watchStart)
				if elapsed-time.Duration(lastProgress.Load()) >= 20*time.Second {
					turn.timedOut.Store(true)
					log.Print("[voice] stalled ACP turn; sending cancellation")
					cancel()
					return
				}
				if !heartbeat && elapsed >= 6500*time.Millisecond && !turn.spoken.Load() {
					select {
					case sentences <- progressPhrase:
						heartbeat = true
						log.Print("[voice] progress heartbeat queued")
					default:
					}
				}
			}
		}
	}()
	err := client.AskStreaming(replyCtx, text, sentences, func(kind, title string) {
		lastProgress.Store(int64(time.Since(watchStart)))
		panel.change(func(s *panelState) {
			if replyCtx.Err() != nil {
				return
			}
			switch kind {
			case "tool_call", "tool_call_update":
				if !turn.spoken.Load() {
					title = strings.TrimSpace(title)
					if title == "" || title == "exec" || strings.ContainsAny(title, "\r\n") || len([]rune(title)) > 18 {
						if s.progress == "" {
							s.progress = "正在查询"
						}
					} else {
						s.progress = title
					}
				}
			case "agent_message_chunk":
				s.progress = ""
			}
		})
	})
	close(promptDone)
	<-watchDone
	close(sentences)
	<-finished
	if turn.timedOut.Load() && ctx.Err() == nil {
		panel.change(func(s *panelState) {
			if ctx.Err() == nil {
				s.progress = "处理超时"
			}
		})
		fallback := make(chan string, 1)
		fallback <- timeoutPhrase
		close(fallback)
		fallbackCtx, stop := context.WithTimeout(ctx, 9*time.Second)
		defer stop()
		<-speak(fallbackCtx, turn, tts, fallback, time.Now(), mode)
	}
	return err
}
