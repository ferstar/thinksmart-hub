package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

type promptSink struct{ bytes.Buffer }

func (*promptSink) Close() error { return nil }

func TestVoiceTimeline(t *testing.T) {
	const tool = `{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","title":"private-title"}}}`
	const answer = `{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"首句。"}}}}`
	const done = `{"id":1,"result":{}}`
	for _, scenario := range []string{"short", "slow", "stalled", "cancel", "error"} {
		t.Run(scenario, func(t *testing.T) {
			var logs bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&logs)
			defer log.SetOutput(prev)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				panel.transition("thinking")
				defer panel.transition("idle")
				input := new(promptSink)
				client := &ACP{stdin: input, lines: make(chan string, 16)}
				turn := &voiceTurn{timing: turnTiming{start: time.Now()}}
				reply := make(chan error, 1)
				go func() { reply <- streamVoiceReply(ctx, turn, client, nil, "private-question", "local") }()
				synctest.Wait()
				switch scenario {
				case "slow":
					for i := 0; i < 5; i++ {
						time.Sleep(13 * time.Second)
						client.lines <- tool
						synctest.Wait()
					}
					if turn.timedOut.Load() || turn.answerReady.Load() || panel.state.progress != "正在查询" {
						t.Fatal("incorrect live tool status")
					}
					if strings.Count(logs.String(), "heartbeat queued") != 1 {
						t.Fatal("expected one progress cue")
					}
				case "stalled":
					time.Sleep(21 * time.Second)
					synctest.Wait()
					if !turn.timedOut.Load() || !strings.Contains(input.String(), "session/cancel") {
						t.Fatal("stalled prompt was not cancelled")
					}
					if err := <-reply; err == nil {
						t.Fatal("missing acknowledgement timeout")
					}
					return
				case "cancel":
					cancel()
					synctest.Wait()
				case "error":
					client.lines <- `{"id":1,"error":{"message":"private-error"}}`
					if err := <-reply; err == nil {
						t.Fatal("missing error")
					}
					return
				}
				time.Sleep(time.Millisecond)
				client.lines <- answer
				synctest.Wait()
				if scenario == "cancel" {
					if panel.state.reply != "" || turn.answerReady.Load() {
						t.Fatal("stale preview")
					}
				} else {
					if panel.state.reply != "首句。" || !turn.answerReady.Load() {
						t.Fatal("missing preview")
					}
					if turn.timing.render != 0 || turn.timing.clause == 0 || turn.timing.firstText == 0 {
						t.Fatal("mixed text and playback clocks")
					}
				}
				client.lines <- done
				<-reply
				turn.timing.finish(ctx)
			})
			if strings.Contains(logs.String(), "private-") || strings.Contains(logs.String(), "首句") {
				t.Fatal("content in turn log")
			}
		})
	}
}

func TestPCMReader(t *testing.T) {
	samples := []float32{0, .1, -.2, 1, -1}
	var want bytes.Buffer
	if err := binary.Write(&want, binary.LittleEndian, samples); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	r := pcmReader{samples: samples}
	for {
		var b [7]byte
		n, err := r.Read(b[:])
		got.Write(b[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatal("different PCM")
	}
}

func TestMusicLostReply(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	listener, err := net.Listen("unix", filepath.Join(dir, "mygo-music-voice.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	commands := make(chan string, 2)
	go func() {
		defer close(commands)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var request musicRequest
			if json.NewDecoder(conn).Decode(&request) == nil {
				commands <- request.Command
			}
			conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	turn := new(voiceTurn)
	if !fastCommand(ctx, turn, "下一首。") || turn.timing.result != "unconfirmed" {
		t.Fatal("relative action retried or reported successful")
	}
	if <-commands != "next" {
		t.Fatal("wrong player action")
	}
	if fastCommand(ctx, turn, "不要下一首") {
		t.Fatal("negative matched")
	}
	_, err = musicCommand(ctx, musicRequest{Command: "status"})
	if !errors.Is(err, errMusicUnconfirmed) {
		t.Fatal("missing uncertain outcome")
	}
	if musicConfirmed("pause", musicStatus{State: "paused", Deferred: true}) {
		t.Fatal("temporary hold counted as a pause")
	}
	if !musicConfirmed("resume", musicStatus{State: "paused", Deferred: true}) {
		t.Fatal("deferred resume ignored")
	}
}

func TestEdgeSessionFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var worker edgeReply
	defer worker.close()
	if worker.synthesize(ctx, "测试", "test") != "" {
		t.Fatal("cancelled worker produced audio")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary file leaked")
	}
}

func TestJoinSentences(t *testing.T) {
	for _, pair := range [][2]string{{"金额1，", "000元。"}, {"请确认：", "可以。"}, {"OK.", "Next."}, {strings.Repeat("长", 32) + "。", "结束。"}} {
		if _, ok := joinSentences(utterance{text: pair[0]}, utterance{text: pair[1]}); ok {
			t.Fatal("unsafe join")
		}
	}
	a, b := utterance{text: "短句。"}, utterance{text: "再一句！"}
	if joined, ok := joinSentences(a, b); !ok || joined.text != a.text+b.text {
		t.Fatal("sentence lost")
	}
	b.cue = "progress"
	if _, ok := joinSentences(a, b); ok {
		t.Fatal("joined progress cue")
	}
}

func TestReplyPCMContinuity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := make(chan clauseAudio, 2)
	frames <- clauseAudio{backend: "local", utterance: utterance{text: "后句"}, containsWake: true, pcm: &sherpa.GeneratedAudio{Samples: []float32{.25, .5}, SampleRate: 16000}}
	frames <- clauseAudio{backend: "local", pcm: &sherpa.GeneratedAudio{Samples: []float32{1}, SampleRate: 22050}}
	close(frames)
	q := &clauseQueue{ready: frames}
	r := replyPCM{pcmReader: pcmReader{samples: []float32{0}}, ctx: ctx, turn: &voiceTurn{}, queue: q, rate: 16000}
	data, err := io.ReadAll(&r)
	if err != nil || len(data) != 12 || !r.turn.echoKeyword.Load() {
		t.Fatal("broken continuous stream")
	}
	if next, ok := q.next(); !ok || next.pcm.SampleRate != 22050 {
		t.Fatal("lost format change")
	}
	cancel()
	if _, err = r.Read(make([]byte, 8)); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel not observed")
	}
}
