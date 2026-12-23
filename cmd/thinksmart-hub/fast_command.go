package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

var localCommands = map[string]string{
	"暂停": "pause", "暂停播放": "pause", "暂停音乐": "pause", "暂停播放音乐": "pause",
	"继续": "resume", "继续播放": "resume", "继续音乐": "resume", "继续播放音乐": "resume",
	"停止播放": "stop", "停止音乐": "stop", "下一首": "next", "上一首": "previous",
	"声音大一点": "10%+", "音量大一点": "10%+", "声音小一点": "10%-", "音量小一点": "10%-",
	"关屏": "off", "熄屏": "off", "关闭屏幕": "off",
}

func musicConfirmed(action string, reply musicStatus) bool {
	if reply.Error != "" {
		return false
	}
	switch action {
	case "pause":
		return reply.State == "paused" && !reply.Deferred
	case "resume":
		return reply.State == "playing" || reply.Deferred
	case "stop":
		return reply.State == "stopped"
	}
	return false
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
	confirmed := true
	switch action {
	case "off":
		err = updateScreen("off", "")
	case "10%+", "10%-":
		err = exec.CommandContext(control, "wpctl", "set-volume", "-l", "1.0", "@DEFAULT_AUDIO_SINK@", action).Run()
	default:
		reply, commandErr := musicCommand(control, musicRequest{Command: action})
		if errors.Is(commandErr, errMusicUnconfirmed) {
			// Never retry relative changes on a lost acknowledgement.
			confirmed = false
			if ctx.Err() == nil && (action == "pause" || action == "resume" || action == "stop") {
				check, stop := context.WithTimeout(ctx, 450*time.Millisecond)
				status, checkErr := musicCommand(check, musicRequest{Command: "status"})
				stop()
				confirmed = checkErr == nil && musicConfirmed(action, status)
			}
		} else if commandErr != nil || reply.Error != "" {
			return false
		} else {
			confirmed = reply.State != ""
		}
	}
	if err != nil {
		if control.Err() == nil {
			return false
		}
		confirmed = false
	}
	if ctx.Err() != nil {
		return true
	}
	turn.timing.control = time.Since(start)
	if !confirmed {
		turn.timing.result = "unconfirmed"
		panel.change(func(state *panelState) {
			if ctx.Err() == nil {
				state.reply = "暂时无法确认操作结果"
			}
		})
		return true
	}
	turn.timing.result = "local"
	turn.localDone.Store(true)
	panel.change(func(state *panelState) {
		if ctx.Err() == nil {
			state.reply = "已执行"
		}
	})
	<-playCue(ctx, "confirm", confirmCue)
	return true
}

var confirmCue = cuePCM(cueNote{820, 1030, 85, .23})
