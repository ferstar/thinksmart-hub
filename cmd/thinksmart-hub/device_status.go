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

	s "github.com/egoist/mygo/style"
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
	quick := time.NewTicker(250 * time.Millisecond)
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
		// The network badges have no off-screen consumer. Keep microphone
		// monitoring and the independent Bluetooth audio route active.
		if panel.screenOff.Load() {
			panel.change(func(state *panelState) {
				state.microphone = microphone
				state.wifi, state.bluetooth = "状态未知", "状态未知"
			})
			return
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
	panel.screenOff.Store(backlightPoweredDown())
	update()
	for {
		select {
		case <-ctx.Done():
			return
		case <-quick.C:
			off := backlightPoweredDown()
			if panel.screenOff.Swap(off) && !off {
				panel.album.send("refresh")
				panel.invalidate()
				update()
			}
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

var alertInk = s.Hex("#ffb8b2")
var alertSurface = s.Hex("#4c2423")

func micBanner(status micStatus) {
	if !status.muted() {
		return
	}
	title, hint := "麦克风已物理静音", "拨回设备上的麦克风开关，即可恢复唤醒。"
	if status == micSoftwareMute {
		title, hint = "麦克风已软件静音", "请解除系统输入静音，即可恢复唤醒。"
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Padding(0, 14, 0, 14), s.Gap(12), s.Radius(12), s.Background(alertSurface), s.BorderWidth(1), s.BorderColor(s.Hex("#9b514c")), s.Align(s.Center)).Children(func() {
		ui.Icon(controlIcons["mic-off"]).Style(s.FontSize(23), s.TextColor(alertInk))
		label(title, 23, alertInk).Style(s.FontWeight(s.Bold))
		label(hint, 18, alertInk).Style(s.Grow(1), s.MaxLines(1))
	})
}

func volumeLabel(state panelState) string {
	volume := "—"
	if state.muted {
		volume = "静音"
	} else if state.volume >= 0 {
		volume = fmt.Sprintf("%d%%", state.volume)
	}
	return volume
}

func deviceStatusBar(state panelState, toggle func()) {
	mic := map[micStatus]string{micUnknown: "状态未知", micReady: "可用", micPhysicalMute: "实体静音", micSoftwareMute: "软件静音"}[state.microphone]
	asr, asrLabel := "LAN", "局域网识别优先"
	if currentVoiceSettings().ASR == "local" {
		asr, asrLabel = "本地", "仅本地识别"
	}
	ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
		if state.speaker.Phone != "" {
			text := "蓝牙音箱 · " + state.speaker.Phone
			title := "音箱已连接"
			if state.speaker.HiFi {
				title = "蓝牙 Hi-Fi"
				text += " · 直通模式，点说话切回语音"
			}
			ui.Row().Style(s.Height(28), s.Padding(0, 9, 0, 9), s.Gap(5), s.Radius(14), s.Background(controlSurface), s.Align(s.Center)).Tooltip(text).Children(func() {
				ui.Icon(controlIcons["bt"]).Style(s.FontSize(16), s.TextColor(mint))
				label(title, 14, mint).Label(text)
			})
		}
		for _, item := range []struct {
			icon, text string
			highlight  bool
		}{
			{"wifi", "Wi-Fi " + state.wifi, state.wifi == "已连接"}, {"bt", "蓝牙 " + state.bluetooth, state.bluetooth == "已开启"},
			{"mic", "麦克风 " + mic, state.microphone == micReady},
		} {
			color, icon := mutedInk, item.icon
			if item.highlight {
				color = mint
			}
			if icon == "mic" && state.microphone.muted() {
				color, icon = mutedInk, "mic-off"
			}
			ui.Icon(controlIcons[icon]).Style(s.FontSize(19), s.TextColor(color)).Label(item.text).Tooltip(item.text)
		}
		ui.Row().Style(s.Height(28), s.Padding(0, 10, 0, 10), s.Radius(14), s.Background(controlSurface), s.Align(s.Center)).Tooltip(asrLabel).Children(func() {
			label(asr, 14, mint).Label(asrLabel)
		})
		button := ui.ButtonBase().Key("quick-controls").Style(s.Height(48), s.Width(115), s.Radius(24),
			s.Pressed(s.Background(controlSurface)), s.Hover(s.Background(controlSurface))).Label("亮度与音量").OnClick(toggle)
		button.Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
				ui.Icon(controlIcons["sun"]).Style(s.FontSize(18), s.TextColor(mutedInk))
				ui.Icon(controlIcons["volume"]).Style(s.FontSize(18), s.TextColor(mutedInk))
				label(volumeLabel(state), 17, ink)
			})
		})
	})
}

func phaseBadge(phase, status string) {
	color, icon := mutedInk, "asr"
	switch phase {
	case "listening":
		color, icon = mint, "mic"
	case "thinking":
		color, icon = mint, "scan"
	case "speaking":
		color, icon = mint, "volume"
	case "followup":
		color, icon = mint, "mic"
	}
	ui.Row().Style(s.Height(32), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Icon(controlIcons[icon]).Style(s.FontSize(18), s.TextColor(color))
		label(status, 20, color).Style(s.MaxLines(1))
	})
}
