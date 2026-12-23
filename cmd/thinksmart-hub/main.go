package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

const (
	sampleRate     = 16000
	chunkFloats    = 512
	vadModel       = "/home/ubuntu/xiaozhi-hub-server/main/xiaozhi-server/models/snakers4_silero-vad/src/silero_vad/data/silero_vad.onnx"
	asrDir         = "/home/ubuntu/.local/share/dim/sensevoice"
	kwsDir         = "/opt/thinksmart/client/current/models/kws-zh"
	kwFile         = "/home/ubuntu/.config/dim/keywords.txt"
	edgeTTS        = "/home/ubuntu/xiaozhi-hub-server/main/xiaozhi-server/.venv/bin/edge-tts"
	dimHome        = "/home/ubuntu/.local/share/dim"
	voiceWorkspace = "/home/ubuntu/.config/dim/voice-workspace"
	modelCfg       = "/home/ubuntu/.config/dim/model.json"
)

type ACP struct {
	modelRevision uint64
	mu            sync.Mutex
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	lines         chan string
	stop          chan struct{}
	exited        chan struct{}
	reqID         int
	sessionID     string
}

func NewACP(ctx context.Context) (*ACP, error) {
	revision := modelRevision.Load()
	config, err := readModelConfiguration()
	if err != nil {
		return nil, err
	}
	rememberProfile, err := prepareModelDaemon(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("dimcode", "acp", "--home", dimHome, "--model-config", modelCfg)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	a := &ACP{cmd: cmd, stdin: stdin, lines: make(chan string, 128), stop: make(chan struct{}), exited: make(chan struct{})}
	go func() {
		defer close(a.exited)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			select {
			case a.lines <- sc.Text():
			case <-a.stop:
				return
			}
		}
		close(a.lines)
	}()
	initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err = a.call(initCtx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}, nil)
	cancel()
	if err != nil {
		a.Close()
		return nil, err
	}
	effort, _ := config.thinking()
	if err := a.openVoiceSession(ctx, config.Default, effort); err != nil {
		a.Close()
		return nil, err
	}
	a.modelRevision = revision
	if err := rememberProfile(); err != nil {
		log.Printf("[dim] remember model profile: %v", err)
	}
	log.Printf("[dim] ACP model %s/%s", config.Default.Provider, config.Default.Model)
	return a, nil
}

func (a *ACP) Close() {
	close(a.stop)
	a.stdin.Close()
	a.cmd.Process.Kill()
	a.cmd.Wait()
}

func (a *ACP) call(ctx context.Context, method string, params any, onChunk func(string), progress ...func(string, string)) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.reqID++
	rid := a.reqID
	req := map[string]any{"jsonrpc": "2.0", "id": rid, "method": method, "params": params}
	b, _ := json.Marshal(req)
	_, err := a.stdin.Write(append(b, 0x0a))
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	cancelled := ctx.Done()
	var grace <-chan time.Time
	for {
		var line string
		select {
		case <-cancelled:
			if method != "session/prompt" {
				return nil, ctx.Err()
			}
			notice, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": a.sessionID}})
			if _, err := a.stdin.Write(append(notice, 10)); err != nil {
				return nil, err
			}
			cancelled = nil
			grace = time.After(900 * time.Millisecond)
			continue
		case <-grace:
			return nil, errors.New("ACP cancel acknowledgement timed out")
		case entry, ok := <-a.lines:
			if !ok {
				return nil, errors.New("ACP stdout closed")
			}
			line = entry
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if m, _ := msg["method"].(string); m == "session/request_permission" {
			if id, ok := msg["id"]; ok {
				resp := map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result":  map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow_once"}},
				}
				if ctx.Err() != nil {
					resp["result"] = map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
				}
				rb, _ := json.Marshal(resp)
				a.mu.Lock()
				_, _ = a.stdin.Write(append(rb, 0x0a))
				a.mu.Unlock()
			}
			continue
		}
		if m, _ := msg["method"].(string); m == "session/update" && onChunk != nil && ctx.Err() == nil {
			if p, ok := msg["params"].(map[string]any); ok {
				if u, ok := p["update"].(map[string]any); ok {
					kind, _ := u["sessionUpdate"].(string)
					title, _ := u["title"].(string)
					switch kind {
					case "tool_call", "tool_call_update", "agent_message_chunk":
						if len(progress) != 0 {
							progress[0](kind, title)
						}
					}
					if kind == "tool_call" {
						log.Printf("[tool] %s", title)
					}
					if u["sessionUpdate"] == "agent_message_chunk" {
						if c, ok := u["content"].(map[string]any); ok && c["type"] == "text" {
							if t, ok := c["text"].(string); ok && t != "" {
								onChunk(t)
							}
						}
					}
				}
			}
		}
		if idFloat, ok := msg["id"].(float64); ok && int(idFloat) == rid {
			// session/update has no prompt id. Retire a cancelled transport
			// even when its terminal response reports success. The next
			// connection resumes the persisted voice session.
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errObj, hasErr := msg["error"]; hasErr {
				return nil, fmt.Errorf("acp error: %v", errObj)
			}
			res, _ := msg["result"].(map[string]any)
			return res, nil
		}
	}
}

func (a *ACP) AskStreaming(ctx context.Context, text string, sentences chan<- string, progress func(string, string)) error {
	var buf strings.Builder
	first := true
	flush := func(force bool) {
		s := strings.TrimSpace(buf.String())
		if s == "" {
			return
		}
		if force {
			buf.Reset()
			select {
			case sentences <- s:
			case <-ctx.Done():
			}
			return
		}
		start, length := 0, 0
		for offset, char := range s {
			length++
			strong := strings.ContainsRune("。！？；!?\n", char) || (char == 46 && strings.HasPrefix(s[offset:], ". "))
			limit := 18
			if first {
				limit = 5
			}
			if !strong && !(length >= limit && strings.ContainsRune("，,：:；; ", char)) && length < 48 {
				continue
			}
			end := offset + len(string(char))
			if part := strings.TrimSpace(s[start:end]); part != "" {
				select {
				case sentences <- part:
					first = false
				case <-ctx.Done():
					return
				}
			}
			start = end
			length = 0
		}
		if start > 0 {
			buf.Reset()
			buf.WriteString(s[start:])
		}
	}
	_, err := a.call(ctx, "session/prompt", map[string]any{
		"sessionId": a.sessionID,
		"prompt":    []map[string]any{{"type": "text", "text": datedVoicePrompt(time.Now(), text)}},
	}, func(chunk string) {
		buf.WriteString(chunk)
		flush(false)
	}, progress)
	if ctx.Err() == nil {
		flush(true)
	}
	return err
}

func cleanForTTS(s string) string {
	r := strings.NewReplacer("*", "", "#", "", "`", "", ">", "", "~", "", "|", " ")
	return strings.TrimSpace(r.Replace(s))
}

func synthSentence(ctx context.Context, text, voice string) string {
	text = cleanForTTS(text)
	if text == "" {
		return ""
	}
	file, err := os.CreateTemp("", "dim_tts_*.mp3")
	if err != nil {
		log.Print(err)
		return ""
	}
	tmp := file.Name()
	file.Close()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, edgeTTS, "--voice", voice, "--text", text, "--write-media", tmp)
	if err := cmd.Run(); err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			log.Printf("[tts] synthesis failed: %v", err)
		}
		os.Remove(tmp)
		return ""
	}
	if info, err := os.Stat(tmp); err != nil || info.Size() == 0 {
		os.Remove(tmp)
		return ""
	}
	return tmp
}

func playFile(ctx context.Context, path string) {
	if path == "" {
		return
	}
	defer os.Remove(path)
	if err := exec.CommandContext(ctx, "pw-play", "--target="+sink(), "--volume="+speechVolume(ctx), "--latency=32ms", path).Run(); err != nil && ctx.Err() == nil {
		log.Printf("[tts] playback failed: %v", err)
	}
}

func bytesToFloat32(b []byte) ([]float32, float64) {
	n := len(b) / 4
	out := make([]float32, n)
	var sum float64
	for i := 0; i < n; i++ {
		bits := binary.LittleEndian.Uint32(b[i*4 : i*4+4])
		v := math.Float32frombits(bits)
		out[i] = v
		sum += float64(v * v)
	}
	if n == 0 {
		return out, 0
	}
	return out, math.Sqrt(sum / float64(n))
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "reminder" {
		if err := reminderCLI(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "screen" {
		if err := screenCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	settings := readVoiceSettings()
	liveVoiceSettings.Store(&settings)
	if err := syncScreenTimeout(settings); err != nil {
		log.Printf("[settings] screen timeout: %v", err)
	}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := startUtilities(root); err != nil {
		log.Printf("[utilities] %v", err)
	}
	if os.Getenv("DIM_DISPLAY") == "1" {
		if err := updateScreen("night", "false"); err != nil {
			log.Printf("[night clock] clear previous state: %v", err)
		}
		nightDone := make(chan struct{})
		go func() {
			defer close(nightDone)
			panel.runNightClock(root)
		}()
		proximityDone := make(chan struct{})
		go func() {
			defer close(proximityDone)
			runProximityWake(root)
		}()
		runDisplay(root, stop)
		stop()
		<-proximityDone
		<-nightDone
		return
	}
	runVoice(root)
}

func loadOfflineASR() *sherpa.OfflineRecognizer {
	asrCfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: sampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			SenseVoice: sherpa.OfflineSenseVoiceModelConfig{
				Model:                       asrDir + "/model.int8.onnx",
				Language:                    "auto",
				UseInverseTextNormalization: 1,
			},
			Tokens:     asrDir + "/tokens.txt",
			NumThreads: 2,
		},
		DecodingMethod: "greedy_search",
	}
	recognizer := sherpa.NewOfflineRecognizer(&asrCfg)
	if recognizer == nil {
		fmt.Fprintln(os.Stderr, "failed to create OfflineRecognizer")
		os.Exit(1)
	}
	return recognizer
}

func runVoice(root context.Context) {
	// The full duplex path already has a streaming model. Keep SenseVoice
	// out of memory until a legacy mode actually needs it. Turns serialize
	// access, including a switch back to offline recognition.
	var offline *sherpa.OfflineRecognizer
	recognizer := sync.OnceValue(func() *sherpa.OfflineRecognizer {
		offline = loadOfflineASR()
		return offline
	})
	defer func() {
		if offline != nil {
			sherpa.DeleteOfflineRecognizer(offline)
		}
	}()
	if currentVoiceSettings().ASR != "duplex" {
		recognizer()
	}
	acp, err := NewACP(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ACP init failed: %v\n", err)
		os.Exit(1)
	}

	tts := loadVoice()
	if tts != nil {
		defer sherpa.DeleteOfflineTts(tts)
	}
	listen(root, recognizer, acp, tts)
}

type voiceTurn struct {
	playback    atomic.Pointer[playbackText]
	localDone   atomic.Bool
	spoken      atomic.Bool
	timedOut    atomic.Bool
	echoKeyword atomic.Bool
	cancel      context.CancelFunc
	done        chan struct{}
	playing     atomic.Bool
}

func runTurn(ctx context.Context, turn *voiceTurn, offline func() *sherpa.OfflineRecognizer, client **ACP, input voiceInput, tts *sherpa.OfflineTts) {
	defer close(turn.done)
	defer turn.cancel()
	start := time.Now()
	settings := currentVoiceSettings()
	text, path := input.text, input.asr
	var err error
	if path == "lan" {
		text, err = lanTranscript(ctx, input.samples)
	}
	if ctx.Err() != nil {
		return
	}
	if path == "local" || err != nil {
		if err != nil {
			log.Printf("[asr] LAN fallback after %dms: %v", time.Since(start).Milliseconds(), err)
		}
		path = "local"
		recognizer := offline()
		if ctx.Err() != nil {
			return
		}
		stream := sherpa.NewOfflineStream(recognizer)
		stream.AcceptWaveform(sampleRate, input.samples)
		recognizer.Decode(stream)
		text = strings.TrimSpace(stream.GetResult().Text)
		sherpa.DeleteOfflineStream(stream)
	}
	if path == "duplex" {
		log.Printf("[asr] path=duplex chars=%d", len([]rune(text)))
	} else {
		log.Printf("[asr] path=%s decode=%s text=%s", path, time.Since(start).Round(time.Millisecond), text)
	}
	if ctx.Err() != nil || len([]rune(strings.Trim(cleanForTTS(text), "。，！？、. ,!?\t\n"))) < 2 {
		return
	}
	panel.transcript(ctx, text)
	if fastCommand(ctx, turn, text) {
		return
	}
	if *client != nil && (*client).modelRevision != modelRevision.Load() {
		(*client).Close()
		*client = nil
	}
	if *client != nil {
		select {
		case <-(*client).exited:
			(*client).Close()
			*client = nil
			log.Print("[dim] reconnecting after ACP exit")
		default:
		}
	}
	if *client == nil {
		var err error
		*client, err = NewACP(ctx)
		if err != nil {
			log.Printf("[dim] reconnect: %v", err)
			return
		}
	}
	err = streamVoiceReply(ctx, turn, *client, tts, text, start, settings.TTS)
	if err != nil || turn.timedOut.Load() {
		if err != nil {
			log.Printf("[dim] prompt: %v", err)
		}
		(*client).Close()
		*client = nil
	}
}

func capture(ctx context.Context, target string, frames chan<- []byte) {
	defer close(frames)
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, "pw-record", "--target="+target, "--latency=32ms", "--rate=16000", "--channels=1", "--format=f32", "-")
		reader, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			for ctx.Err() == nil {
				frame := make([]byte, chunkFloats*4)
				if _, err = io.ReadFull(reader, frame); err != nil {
					break
				}
				select {
				case frames <- frame:
				case <-ctx.Done():
				}
			}
			cmd.Process.Kill()
			cmd.Wait()
		}
		if ctx.Err() == nil {
			log.Printf("[mic] capture interrupted: %v; reopening", err)
			select {
			case frames <- nil:
			case <-ctx.Done():
				return
			}
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
				return
			}
		}
	}
}

func listen(root context.Context, recognizer func() *sherpa.OfflineRecognizer, acp *ACP, tts *sherpa.OfflineTts) {
	defer func() {
		if acp != nil {
			acp.Close()
		}
	}()
	conversation(root, recognizer, &acp, tts)
}

func newVoiceVAD(model string, silence int) *sherpa.VoiceActivityDetector {
	cfg := sherpa.VadModelConfig{SampleRate: sampleRate, NumThreads: 1, Provider: "cpu", SileroVad: sherpa.SileroVadModelConfig{Model: model, Threshold: 0.52, MinSpeechDuration: 0.16, MinSilenceDuration: float32(silence) / 1000, MaxSpeechDuration: 12, WindowSize: chunkFloats}}
	vad := sherpa.NewVoiceActivityDetector(&cfg, 20)
	if vad == nil {
		log.Fatal("[vad] could not load Silero model")
	}
	return vad
}
