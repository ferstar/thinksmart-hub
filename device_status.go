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

func volumeLabel(state panelState) string {
	volume := "—"
	if state.muted {
		volume = "静音"
	} else if state.volume >= 0 {
		volume = fmt.Sprintf("%d%%", state.volume)
	}
	return volume
}

func deviceStatusBar(c *ui.Context, state panelState) bool {
	mic := map[micStatus]string{micUnknown: "状态未知", micReady: "可用", micPhysicalMute: "实体静音", micSoftwareMute: "软件静音"}[state.microphone]
	asr, asrLabel := "LAN", "局域网识别优先"
	if currentVoiceSettings().ASR == "local" {
		asr, asrLabel = "本地", "仅本地识别"
	}
	open := false
	ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
		if state.speaker.Phone != "" {
			text := "蓝牙音箱 · " + state.speaker.Phone
			title := "音箱已连接"
			if state.speaker.HiFi {
				title = "蓝牙 Hi-Fi"
				text += " · 直通模式，点说话切回语音"
			}
			ui.Row(c).Height(28).PaddingX(9).Gap(5).Radius(14).Background(controlSurface).AlignItems(ui.Center).Tooltip(text).Children(func() {
				ui.Icon(c, controlIcons["bt"]).FontSize(16).TextColor(mint)
				label(c, title, 14, mint).Label(text)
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
			ui.Icon(c, controlIcons[icon]).FontSize(19).TextColor(color).Label(item.text).Tooltip(item.text)
		}
		ui.Row(c).Height(28).PaddingX(10).Radius(14).Background(controlSurface).AlignItems(ui.Center).Tooltip(asrLabel).Children(func() {
			label(c, asr, 14, mint).Label(asrLabel)
		})
		button := ui.ButtonBase(c.Key("quick-controls")).Height(48).Width(115).Radius(24).Label("亮度与音量")
		if button.Pressed() || button.Hovered() {
			button.Background(controlSurface)
		}
		button.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Icon(c, controlIcons["sun"]).FontSize(18).TextColor(mutedInk)
				ui.Icon(c, controlIcons["volume"]).FontSize(18).TextColor(mutedInk)
				label(c, volumeLabel(state), 17, ink)
			})
		})
		open = button.Clicked()
	})
	return open
}

func phaseBadge(c *ui.Context, phase, status string) {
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
	ui.Row(c).Height(32).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, controlIcons[icon]).FontSize(18).TextColor(color)
		label(c, status, 20, color).MaxLines(1)
	})
}
