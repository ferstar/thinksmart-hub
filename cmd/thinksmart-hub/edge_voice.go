package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

//go:embed edge_voice.py
var edgeWorker string

// The synthesizer owns the worker. One request is outstanding at a time, and
// a broken pipe or timeout switches the rest of this reply to the local voice.
type edgeReply struct {
	cmd   *exec.Cmd
	send  *json.Encoder
	ready *bufio.Scanner
}

func (e *edgeReply) start(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(edgeTTS), "python"), "-I", "-B", "-c", edgeWorker)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	e.cmd = cmd
	e.send = json.NewEncoder(stdin)
	e.ready = bufio.NewScanner(stdout)
	return nil
}

func (e *edgeReply) close() {
	if e.cmd != nil {
		// All completed requests have closed their files. Never wait for interpreter
		// shutdown or a stalled network read during a cancellation.
		e.cmd.Process.Kill()
		e.cmd.Wait()
		e.cmd = nil
	}
}

func (e *edgeReply) synthesize(ctx context.Context, text, voice string) string {
	if e.cmd == nil && e.start(ctx) != nil {
		return ""
	}
	file, err := os.CreateTemp("", "dim_tts_*.mp3")
	if err != nil {
		return ""
	}
	name := file.Name()
	file.Close()
	process := e.cmd.Process
	timer := time.AfterFunc(6*time.Second, func() { process.Kill() })
	defer timer.Stop()
	if e.send.Encode([3]string{name, voice, text}) == nil && e.ready.Scan() && e.ready.Text() == "ready" {
		if info, err := os.Stat(name); err == nil && info.Size() > 0 {
			return name
		}
	}
	os.Remove(name)
	e.close()
	return ""
}
