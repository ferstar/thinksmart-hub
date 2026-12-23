package main

import (
	"context"
	"log"
	"time"
)

// Each stage owns its fields. Read the summary after both speech workers exit.
// All offsets start at the endpoint except firstText, which starts at prompt.
type turnTiming struct {
	id                                     uint64
	start, prompt                          time.Time
	path, backend, progressBackend, result string
	dial, fallback, recognition, control   time.Duration
	firstText, firstTool, clause           time.Duration
	render, progress, played               time.Duration
	tools                                  int
	playFailed                             bool
}

func (t *turnTiming) finish(ctx context.Context) {
	switch ctx.Err() {
	case context.Canceled:
		t.result = "cancelled"
	case context.DeadlineExceeded:
		t.result = "deadline"
	}
	if t.result == "" {
		t.result = "filtered"
	}
	log.Printf("[turn] id=%d result=%s asr=%s dial=%d fallback=%d asr_ms=%d control=%d tools=%d tool=%d text_after_prompt=%d clause=%d progress=%d/%s render=%d/%s player_exit=%d total_ms=%d",
		t.id, t.result, t.path, t.dial.Milliseconds(), t.fallback.Milliseconds(), t.recognition.Milliseconds(), t.control.Milliseconds(),
		t.tools, t.firstTool.Milliseconds(), t.firstText.Milliseconds(), t.clause.Milliseconds(), t.progress.Milliseconds(), t.progressBackend, t.render.Milliseconds(), t.backend, t.played.Milliseconds(), time.Since(t.start).Milliseconds())
}
