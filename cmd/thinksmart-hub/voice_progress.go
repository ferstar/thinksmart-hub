package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

const progressPhrase = "还在查，马上好。"
const timeoutPhrase = "刚才处理超时了，要不再试一次？"

type utterance struct {
	text string
	cue  string
}

func (line utterance) cachedFile() string {
	if line.cue == "" {
		return ""
	}
	path := filepath.Join(filepath.Dir(modelCfg), "voice-cues", line.cue+".mp3")
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return path
	}
	return ""
}

func streamVoiceReply(ctx context.Context, turn *voiceTurn, client *ACP, tts *sherpa.OfflineTts, text string, mode string) error {
	replyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sentences := make(chan utterance, 8)
	finished := speak(replyCtx, turn, tts, sentences, mode)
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
				if !heartbeat && elapsed >= 6500*time.Millisecond && !turn.answerReady.Load() {
					select {
					case sentences <- utterance{text: progressPhrase, cue: "progress"}:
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
		if kind == "tool_call" {
			turn.timing.tools++
			if turn.timing.tools == 1 {
				turn.timing.firstTool = time.Since(turn.timing.start)
			}
		}
		if turn.answerReady.Load() {
			return
		}
		panel.change(func(s *panelState) {
			if replyCtx.Err() != nil || turn.answerReady.Load() {
				return
			}
			switch kind {
			case "tool_call", "tool_call_update":
				switch title {
				case "read", "grep", "glob":
					s.progress = "正在查找资料"
				case "exec":
					s.progress = "正在执行操作"
				default:
					if s.progress == "" || kind == "tool_call" {
						s.progress = "正在查询"
					}
				}
			case "agent_message_chunk":
				s.progress = ""
			}
		})
	}, &turn.timing)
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
		fallback := make(chan utterance, 1)
		fallback <- utterance{text: timeoutPhrase, cue: "timeout"}
		close(fallback)
		fallbackCtx, stop := context.WithTimeout(ctx, 9*time.Second)
		defer stop()
		<-speak(fallbackCtx, turn, tts, fallback, mode)
	}
	return err
}
