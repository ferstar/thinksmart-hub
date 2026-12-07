package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type settingsResult struct {
	status radioStatus
	notice string
}

type settingsPanel struct {
	tab, notice, busy string
	preferenceNotice  string
	page, keyboard    int
	target            wifiNetwork
	password          string
	status            radioStatus
	result            chan settingsResult
}

func (s *settingsPanel) run(p *voicePanel, title string, action func(context.Context) error) {
	if s.result != nil {
		return
	}
	s.busy, s.notice = title, ""
	s.result = make(chan settingsResult, 1)
	result := s.result
	go func() {
		notice := ""
		if action != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err := action(ctx)
			cancel()
			if err != nil {
				notice = title + "失败，请检查设备、网络或密码后重试"
			}
		}
		result <- settingsResult{readRadios(), notice}
		p.invalidate()
	}()
}

func (s *settingsPanel) view(p *voicePanel, panel panelState, w float32) {
	if s.result != nil {
		select {
		case result := <-s.result:
			s.status, s.notice = result.status, result.notice
			s.result, s.busy = nil, ""
		default:
		}
	}
	tabWidth := max(float32(90), min(float32(126), w*.1125))
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(max(float32(22), min(w*.045, 60))), style.Gap(10), style.Background(background)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
			touchAction("settings-back", "返回", 108, "back", func() {
				if s.target.ssid != "" {
					s.target, s.password = wifiNetwork{}, ""
				} else {
					s.tab, s.page = "", 0
				}
				p.invalidate()
			})
			label("设置", 32, ink).Style(style.FontWeight(style.Bold), style.Width(68), style.MaxLines(1))
			ui.Spacer()
			for _, tab := range []struct{ id, title, icon string }{
				{"wifi", "Wi-Fi", "wifi"}, {"bt", "蓝牙", "bt"}, {"voice", "语音", "mic"}, {"model", "模型", "settings"}, {"hardware", "硬件", "settings"},
			} {
				title := tab.title
				if tab.id == s.tab && w >= 1000 {
					title = "● " + title
				}
				selectTab := func() {
					if tab.id != s.tab && (tab.id == "wifi" || tab.id == "bt") {
						s.run(p, "", nil)
					}
					s.tab, s.page, s.target, s.password = tab.id, 0, wifiNetwork{}, ""
					s.preferenceNotice = ""
					if tab.id == "hardware" {
						go p.refreshThermal()
					}
					p.invalidate()
				}
				if w < 1000 {
					panelButton("settings-"+tab.id, title, tab.title, tab.icon, tabWidth, 58, tab.id == s.tab, true).OnClick(selectTab)
				} else {
					touchAction("settings-"+tab.id, title, tabWidth, tab.icon, selectTab)
				}
			}
		})
		micBanner(panel.microphone)
		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Gap(9)).Children(func() {
			switch {
			case s.target.ssid != "":
				s.passwordView(p)
			case s.tab == "wifi":
				s.wifiView(p)
			case s.tab == "voice":
				s.voiceView(p)
			case s.tab == "hardware":
				s.hardwareView(p, panel)
			case s.tab == "model":
				s.modelView(p)
			default:
				s.bluetoothView(p, panel.speaker)
			}
		})
		p.deviceControls(panel)
	})
}

func settingsRow(title, detail string, controls func()) {
	ui.Row().Style(style.Width(style.Fill), style.Height(59), style.Padding(0, 12, 0, 12), style.Radius(14), style.Background(surface), style.Align(style.Center), style.Gap(14)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Gap(0)).Children(func() {
			label(title, 21, ink).Style(style.FontWeight(style.Bold), style.Width(style.Fill), style.MaxLines(1))
			if detail != "" {
				label(detail, 16, mutedInk).Style(style.Width(style.Fill), style.MaxLines(1))
			}
		})
		controls()
	})
}

func (s *settingsPanel) pages(p *voicePanel, count int) (int, int) {
	const pageSize = 5
	last := max(0, (count-1)/pageSize)
	s.page = min(s.page, last)
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
		if s.result != nil {
			message := "正在读取…"
			if s.busy != "" {
				message = "正在" + s.busy + "…"
			}
			label(message, 17, mint)
		} else if s.notice != "" {
			label(s.notice, 17, style.Hex("#ffc18b"))
		}
		ui.Spacer()
		if last > 0 {
			touchAction("settings-prev", "上一页", 124, "left", func() {
				if !(s.page > 0) {
					return
				}
				s.page--
				p.invalidate()
			})
			label(fmt.Sprintf("%d / %d", s.page+1, last+1), 18, mutedInk)
			touchAction("settings-next", "下一页", 124, "right", func() {
				if !(s.page < last) {
					return
				}
				s.page++
				p.invalidate()
			})
		}
	})
	return s.page * pageSize, min(count, (s.page+1)*pageSize)
}

func (s *settingsPanel) wifiView(p *voicePanel) {
	summary := "未连接"
	if s.status.wifiErr != "" {
		summary = s.status.wifiErr
	}
	for _, network := range s.status.wifi {
		if network.active {
			summary = fmt.Sprintf("%s  ·  信号 %d%%", network.ssid, network.signal)
			break
		}
	}
	ip := s.status.ip
	if ip == "" {
		ip = "—"
	}
	device := s.status.wifiDevice
	settingsRow(summary, "IP  "+ip, func() {
		touchAction("wifi-scan", "扫描", 110, "scan", func() {
			if !(s.result == nil) {
				return
			}
			s.page = 0
			s.run(p, "扫描 Wi-Fi", func(ctx context.Context) error {
				if device == "" {
					return nil
				}
				_, err := nm(ctx, "-w", "10", "device", "wifi", "list", "ifname", device, "--rescan", "yes")
				return err
			})
		})
	})
	first, end := s.pages(p, len(s.status.wifi))
	for _, network := range s.status.wifi[first:end] {
		var details []string
		if network.profile != "" {
			details = append(details, "已保存")
		}
		if network.signal >= 0 {
			details = append(details, fmt.Sprintf("信号 %d%%", network.signal))
		}
		if network.security != "" && network.security != "--" {
			details = append(details, network.security)
		}
		settingsRow(network.ssid, strings.Join(details, "  ·  "), func() {
			if network.active {
				label("已连接", 19, mint)
			} else {
				touchAction("wifi-"+network.ssid, "连接", 110, "connect", func() {
					if !(s.result == nil) {
						return
					}
					switch {
					case network.profile != "" || network.security == "" || network.security == "--":
						s.joinWiFi(p, network, "")
					case strings.Contains(network.security, "802.1X") || strings.Contains(network.security, "WEP"):
						s.notice = "此网络需要先在系统中配置连接"
						p.invalidate()
					default:
						s.target, s.password, s.keyboard = network, "", 0
						p.invalidate()
					}
				})
			}
		})
	}
}

func (s *settingsPanel) joinWiFi(p *voicePanel, network wifiNetwork, password string) {
	device := s.status.wifiDevice
	s.target, s.password = wifiNetwork{}, ""
	s.run(p, "连接 Wi-Fi", func(ctx context.Context) error {
		return connectWiFi(ctx, device, network, password)
	})
	p.invalidate()
}

func (s *settingsPanel) passwordView(p *voicePanel) {
	label("连接 "+s.target.ssid, 25, ink).Style(style.Width(style.Fill), style.MaxLines(1))
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
		text := "请输入 Wi-Fi 密码"
		if s.password != "" {
			text = strings.Repeat("•", len(s.password))
		}
		label(text, 23, mint).Style(style.Grow(1), style.MaxLines(1))
		touchAction("password-delete", "退格", 110, "delete", func() {
			if !(len(s.password) > 0) {
				return
			}
			s.password = s.password[:len(s.password)-1]
			p.invalidate()
		})
		touchAction("password-submit", "连接", 110, "connect", func() {
			if !(len(s.password) >= 8) {
				return
			}
			s.joinWiFi(p, s.target, s.password)
		})
	})
	layouts := [][]string{
		{"1234567890", "qwertyuiop", "asdfghjkl", "zxcvbnm"},
		{"1234567890", strings.ToUpper("qwertyuiop"), strings.ToUpper("asdfghjkl"), strings.ToUpper("zxcvbnm")},
		{"!@#$%^&*()", "-_+=[]{}|\\", ";:'\",.<>/?", "~`"},
	}
	for _, row := range layouts[s.keyboard] {
		ui.Row().Style(style.Gap(8)).Children(func() {
			for _, char := range row {
				touchAction("key-"+string(char), string(char), 65, "", func() {
					if !(len(s.password) < 64) {
						return
					}
					s.password += string(char)
					p.invalidate()
				})
			}
		})
	}
	ui.Row().Style(style.Gap(8)).Children(func() {
		for index, title := range []string{"小写", "大写", "符号", "空格"} {
			touchAction("keyboard-"+title, title, 100, "", func() {
				if index < len(layouts) {
					s.keyboard = index
				} else if len(s.password) < 64 {
					s.password += " "
				}
				p.invalidate()
			})
		}
		label("至少 8 个字符", 17, mutedInk)
	})
}

func (s *settingsPanel) bluetoothView(p *voicePanel, speaker speakerStatus) {
	name := speaker.Name
	if name == "" {
		name = "ThinkSmart View"
	}
	detail, action := name+" · 不可发现", "允许配对"
	if speaker.Seconds > 0 {
		detail, action = fmt.Sprintf("%s · 可发现 %d 秒", name, speaker.Seconds), "停止配对"
	}
	if speaker.Phone != "" {
		detail += " · 已连接 " + speaker.Phone
	}
	settingsRow("蓝牙音箱模式", detail, func() {
		touchAction("bt-speaker", action, 145, "bt", func() {
			if !(speaker.Available && s.result == nil) {
				return
			}
			s.run(p, action, func(context.Context) error { return btSpeaker.window(speaker.Seconds == 0) })
		})
	})
	title, button, power := "蓝牙已关闭", "开启", "on"
	if s.status.btPower {
		title, button, power = "蓝牙已开启", "关闭", "off"
	}
	if s.status.btErr != "" {
		title = s.status.btErr
	}
	settingsRow(title, "", func() {
		touchAction("bt-power", button, 110, "power", func() {
			if !(s.result == nil) {
				return
			}
			s.run(p, button+"蓝牙", func(ctx context.Context) error {
				return bluetoothAction(ctx, "power", power)
			})
		})
		touchAction("bt-scan", "扫描", 110, "scan", func() {
			if !(s.status.btPower && s.result == nil) {
				return
			}
			s.page = 0
			s.run(p, "扫描蓝牙", scanBluetooth)
		})
	})
	first, end := s.pages(p, len(s.status.bt))
	for _, device := range s.status.bt[first:end] {
		detail, action, button := "附近设备", "connect", "连接"
		if device.paired {
			detail = "已配对"
		} else if !device.connected {
			action, button = "pair", "配对"
		}
		if device.connected {
			detail, action, button = "已连接", "disconnect", "断开"
		}
		name := device.name
		if name == "" {
			name = device.address
		}
		settingsRow(name, detail+"  ·  "+device.address, func() {
			icon := "connect"
			if device.connected {
				icon = "disconnect"
			}
			touchAction("bt-"+device.address, button, 110, icon, func() {
				if !(s.status.btPower && s.result == nil) {
					return
				}
				s.run(p, button+"蓝牙设备", func(ctx context.Context) error {
					return bluetoothAction(ctx, action, device.address)
				})
			})
		})
	}
}
