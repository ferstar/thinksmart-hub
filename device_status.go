package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"
)

type micStatus uint8

const (
	micUnknown micStatus = iota
	micReady
	micPhysicalMute
	micSoftwareMute
)

func (m micStatus) muted() bool { return m == micPhysicalMute || m == micSoftwareMute }

func readMicSwitch() (bool, bool) {
	file, err := os.Open(setting("DIM_MIC_SWITCH_DEVICE", "/dev/input/by-path/platform-gpio-keys-event"))
	if err != nil {
		return false, false
	}
	defer file.Close()
	const evGetSwitches = 0x8008451b
	const swMicrophoneInsert = 4
	var state [8]byte
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), evGetSwitches, uintptr(unsafe.Pointer(&state[0])))
	return state[0]&(1<<swMicrophoneInsert) == 0, errno == 0
}

func pollDeviceStatus(ctx context.Context) {
	quick := time.NewTicker(350 * time.Millisecond)
	defer quick.Stop()
	slow := time.NewTicker(5 * time.Second)
	defer slow.Stop()
	update := func() {
		query, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		raw, rawErr := exec.CommandContext(query, "pactl", "get-source-mute", "thinksmart_mic").Output()
		aec, aecErr := exec.CommandContext(query, "pactl", "get-source-mute", source()).Output()
		switched, known := readMicSwitch()
		microphone := micUnknown
		switch {
		case known && switched:
			microphone = micPhysicalMute
		case strings.HasSuffix(strings.TrimSpace(string(raw)), ": yes") || strings.HasSuffix(strings.TrimSpace(string(aec)), ": yes"):
			microphone = micSoftwareMute
		case known && rawErr == nil && aecErr == nil:
			microphone = micReady
		}
		wifi := "状态未知"
		if output, err := nm(query, "-t", "-f", "TYPE,STATE", "device", "status"); err == nil {
			wifi = "未连接"
			for _, line := range strings.Split(output, "\n") {
				if line == "wifi:connected" {
					wifi = "已连接"
				}
			}
		}
		bluetooth := "状态未知"
		if output, err := bt(query, "show"); err == nil {
			switch {
			case strings.Contains(output, "Powered: yes"):
				bluetooth = "已开启"
			case strings.Contains(output, "Powered: no"):
				bluetooth = "已关闭"
			}
		}
		panel.change(func(state *panelState) {
			state.wifi, state.bluetooth, state.microphone = wifi, bluetooth, microphone
		})
	}
	update()
	for {
		select {
		case <-ctx.Done():
			return
		case <-quick.C:
			muted, known := readMicSwitch()
			if known {
				panel.change(func(state *panelState) {
					if muted {
						state.microphone = micPhysicalMute
					} else if state.microphone == micPhysicalMute {
						state.microphone = micUnknown
					}
				})
			}
		case <-slow.C:
			update()
		}
	}
}

var alertInk = ui.Hex("#ffb8b2")
var alertSurface = ui.Hex("#4c2423")

func micBanner(c *ui.Context, status micStatus) {
	if !status.muted() {
		return
	}
	title, hint := "麦克风已物理静音", "拨回设备上的麦克风开关，即可恢复唤醒。"
	if status == micSoftwareMute {
		title, hint = "麦克风已软件静音", "请解除系统输入静音，即可恢复唤醒。"
	}
	ui.Row(c).FillWidth().Height(56).PaddingX(14).Gap(12).Radius(12).
		Background(alertSurface).Border(1, ui.Hex("#9b514c")).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, controlIcons["mic-off"]).FontSize(23).TextColor(alertInk)
		label(c, title, 23, alertInk).Bold()
		label(c, hint, 18, alertInk).Grow(1).MaxLines(1)
	})
}

func deviceStatusBar(c *ui.Context, state panelState) {
	wifi, bluetooth := state.wifi, state.bluetooth
	if wifi == "" {
		wifi = "状态未知"
	}
	if bluetooth == "" {
		bluetooth = "状态未知"
	}
	mic := map[micStatus]string{micUnknown: "状态未知", micReady: "可用", micPhysicalMute: "实体静音", micSoftwareMute: "软件静音"}[state.microphone]
	volume := "—"
	if state.muted {
		volume = "静音"
	} else if state.volume >= 0 {
		volume = fmt.Sprintf("%d%%", state.volume)
	}
	asr := "局域网优先"
	if currentVoiceSettings().ASR == "local" {
		asr = "仅本地"
	}
	ui.Row(c).FillWidth().Gap(18).AlignItems(ui.Center).Children(func() {
		for _, item := range []struct {
			icon, text string
			highlight  bool
		}{
			{"wifi", "Wi-Fi " + wifi, wifi == "已连接"}, {"bt", "蓝牙 " + bluetooth, false},
			{"mic", "麦克风 " + mic, state.microphone == micReady}, {"volume", "音量 " + volume, false},
			{"asr", "识别 " + asr, false},
		} {
			color, icon := mutedInk, item.icon
			if item.highlight {
				color = mint
			}
			if icon == "mic" && state.microphone.muted() {
				color, icon = alertInk, "mic-off"
			}
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, controlIcons[icon]).FontSize(17).TextColor(color)
				label(c, item.text, 16, color).SingleLine()
			})
		}
	})
}

func phaseBadge(c *ui.Context, phase, status string) {
	color, icon := mutedInk, "asr"
	switch phase {
	case "listening":
		color, icon = mint, "mic"
	case "thinking":
		color, icon = ui.Hex("#ffce91"), "scan"
	case "speaking":
		color, icon = ui.Hex("#b2d6ff"), "volume"
	case "followup":
		color, icon = mint, "mic"
	}
	ui.Row(c).Height(42).PaddingX(12).Gap(8).Radius(12).Background(surface).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, controlIcons[icon]).FontSize(18).TextColor(color)
		label(c, status, 20, color).MaxLines(1)
	})
}
