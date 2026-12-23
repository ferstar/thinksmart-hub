package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// deploymentLANASRURL is an optional per-device linker setting for legacy installations.
var deploymentLANASRURL string

func lanTranscript(ctx context.Context, samples []float32, timing *turnTiming) (string, error) {
	url := strings.TrimSpace(setting("DIM_ASR_URL", deploymentLANASRURL))
	if url == "" {
		return "", errors.New("LAN ASR address not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 950*time.Millisecond)
	defer cancel()
	dial := websocket.Dialer{HandshakeTimeout: 220 * time.Millisecond}
	conn, res, err := dial.DialContext(ctx, url, nil)
	timing.dial = time.Since(timing.start)
	if err != nil {
		if res != nil {
			res.Body.Close()
		}
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	conn.SetWriteDeadline(deadline)
	conn.SetReadDeadline(deadline)
	conn.SetReadLimit(64 << 10)
	var pcm bytes.Buffer
	pcm.Grow(len(samples) * 4)
	if err := binary.Write(&pcm, binary.LittleEndian, samples); err != nil {
		return "", err
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, pcm.Bytes()); err != nil {
		return "", err
	}
	if err := conn.WriteJSON(map[string]bool{"eof": true}); err != nil {
		return "", err
	}
	var reply struct {
		Text string `json:"text"`
	}
	if err := conn.ReadJSON(&reply); err != nil {
		return "", err
	}
	text := strings.TrimSpace(reply.Text)
	if text == "" {
		return "", errors.New("empty transcript")
	}
	return text, nil
}

func screenHint(action string) {
	if err := updateScreen(action, ""); err != nil {
		log.Printf("[screen] %s: %v", action, err)
	}
}
