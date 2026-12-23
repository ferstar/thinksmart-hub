package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

type announcementVolumeKey struct{}

func speechVolume(ctx context.Context) string {
	if volume, _ := ctx.Value(announcementVolumeKey{}).(string); volume != "" {
		return volume
	}
	return "1"
}

func announceVoice(ctx context.Context, turn *voiceTurn, tts *sherpa.OfflineTts, item announcement) {
	defer close(turn.done)
	defer turn.cancel()
	turn.localDone.Store(true)
	log.Printf("[announcement] reminder=%t", item.Reminder)
	if item.Reminder {
		<-playCue(ctx, "reminder", wakeCue)
	}
	sentences := make(chan utterance, 1)
	sentences <- utterance{text: item.Text, cue: "announcement"}
	close(sentences)
	<-speak(ctx, turn, tts, sentences, currentVoiceSettings().TTS)
}

func refreshWeather(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	last := ""
	for {
		request, _ := http.NewRequestWithContext(ctx, "GET", "https://api.open-meteo.com/v1/forecast?latitude=34.34&longitude=108.94&current=temperature_2m,weather_code", nil)
		client := http.Client{Timeout: 6 * time.Second}
		response, err := client.Do(request)
		text := "西安 · 天气暂不可用"
		if err == nil {
			var payload struct {
				Current *struct {
					Temperature float64 `json:"temperature_2m"`
					Code        int     `json:"weather_code"`
				} `json:"current"`
			}
			if response.StatusCode == 200 && json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&payload) == nil && payload.Current != nil {
				last = fmt.Sprintf("西安 · %s %.0f°C", weatherName(payload.Current.Code), payload.Current.Temperature)
				text = last
			}
			response.Body.Close()
		}
		if last != "" && text != last {
			text = last + "（缓存）"
		}
		panel.change(func(state *panelState) { state.weather = text })
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func weatherName(code int) string {
	switch {
	case code == 0:
		return "晴"
	case code <= 2:
		return "多云"
	case code == 3:
		return "阴"
	case code <= 48:
		return "雾"
	case code <= 57:
		return "毛毛雨"
	case code <= 67:
		return "雨"
	case code <= 77:
		return "雪"
	case code <= 82:
		return "阵雨"
	case code <= 86:
		return "阵雪"
	default:
		return "雷阵雨"
	}
}
