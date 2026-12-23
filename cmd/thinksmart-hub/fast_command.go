package main

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

var localCommands = map[string]string{
	"暂停": "pause", "暂停播放": "pause", "暂停音乐": "pause",
	"继续": "resume", "继续播放": "resume", "继续音乐": "resume",
	"停止播放": "stop", "停止音乐": "stop", "下一首": "next", "上一首": "previous",
	"声音大一点": "10%+", "音量大一点": "10%+", "声音小一点": "10%-", "音量小一点": "10%-",
	"关屏": "off", "熄屏": "off", "关闭屏幕": "off",
}

func fastCommand(ctx context.Context, turn *voiceTurn, text string) bool {
	action := localCommands[strings.TrimFunc(text, func(char rune) bool {
		return unicode.IsPunct(char) || unicode.IsSpace(char)
	})]
	if action == "" || ctx.Err() != nil {
		return false
	}
	start := time.Now()
	control, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	defer cancel()
	var err error
	switch action {
	case "off":
		err = updateScreen("off", "")
	case "10%+", "10%-":
		err = exec.CommandContext(control, "wpctl", "set-volume", "-l", "1.0", "@DEFAULT_AUDIO_SINK@", action).Run()
	default:
		reply, commandErr := musicCommand(control, musicRequest{Command: action})
		err = commandErr
		if reply.Error != "" {
			log.Printf("[fast] player rejected %s: %s", action, reply.Error)
		}
		if reply.Error != "" || err != nil {
			return false
		}
	}
	if err != nil {
		log.Printf("[fast] %s: %v", action, err)
		return false
	}
	turn.localDone.Store(true)
	log.Printf("[fast] action=%s control_ms=%d", action, time.Since(start).Milliseconds())
	panel.change(func(state *panelState) {
		if ctx.Err() == nil {
			state.reply = "已执行"
		}
	})
	<-playCue(ctx, "confirm", confirmCue)
	return true
}

var confirmCue = cuePCM(cueNote{820, 1030, 85, .23})
