package main

import (
	"context"
	"fmt"
	"strings"
	"time"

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

func (s *settingsPanel) view(c *ui.Context, p *voicePanel, panel panelState) {
	if s.result != nil {
		select {
		case result := <-s.result:
			s.status, s.notice = result.status, result.notice
			s.result, s.busy = nil, ""
		default:
		}
	}
	w, _ := c.Size()
	ui.Column(c).Fill().Padding(max(float32(22), min(w*.045, 60))).Gap(10).Background(background).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			if touch(c, "settings-back", "返回", 108, "back") {
				if s.target.ssid != "" {
					s.target, s.password = wifiNetwork{}, ""
				} else {
					s.tab, s.page = "", 0
				}
				p.invalidate()
			}
			label(c, "设置", 32, ink).Bold()
			ui.Spacer(c)
			for _, tab := range []struct{ id, title, icon string }{
				{"wifi", "Wi-Fi", "wifi"}, {"bt", "蓝牙", "bt"}, {"voice", "语音", "mic"}, {"model", "模型", "settings"},
			} {
				title := tab.title
				if tab.id == s.tab {
					title = "● " + title
				}
				if touch(c, "settings-"+tab.id, title, 142, tab.icon) {
					if tab.id != s.tab && (tab.id == "wifi" || tab.id == "bt") {
						s.run(p, "", nil)
					}
					s.tab, s.page, s.target, s.password = tab.id, 0, wifiNetwork{}, ""
					s.preferenceNotice = ""
					p.invalidate()
				}
			}
		})
		micBanner(c, panel.microphone)
		ui.Column(c).FillWidth().Grow(1).Gap(9).Children(func() {
			switch {
			case s.target.ssid != "":
				s.passwordView(c, p)
			case s.tab == "wifi":
				s.wifiView(c, p)
			case s.tab == "voice":
				s.voiceView(c, p)
			case s.tab == "model":
				s.modelView(c, p)
			default:
				s.bluetoothView(c, p, panel.speaker)
			}
		})
		p.deviceControls(c, panel)
	})
}

func settingsRow(c *ui.Context, title, detail string, controls func()) {
	ui.Row(c).FillWidth().Height(59).PaddingX(12).Radius(14).Background(surface).AlignItems(ui.Center).Gap(14).Children(func() {
		ui.Column(c).Grow(1).Gap(0).Children(func() {
			label(c, title, 21, ink).Bold().FillWidth().MaxLines(1)
			if detail != "" {
				label(c, detail, 16, mutedInk).FillWidth().MaxLines(1)
			}
		})
		controls()
	})
}

func (s *settingsPanel) pages(c *ui.Context, p *voicePanel, count int) (int, int) {
	const pageSize = 5
	last := max(0, (count-1)/pageSize)
	s.page = min(s.page, last)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
		if s.result != nil {
			message := "正在读取…"
			if s.busy != "" {
				message = "正在" + s.busy + "…"
			}
			label(c, message, 17, mint)
		} else if s.notice != "" {
			label(c, s.notice, 17, ui.Hex("#ffc18b"))
		}
		ui.Spacer(c)
		if last > 0 {
			if touch(c, "settings-prev", "上一页", 124, "left") && s.page > 0 {
				s.page--
				p.invalidate()
			}
			label(c, fmt.Sprintf("%d / %d", s.page+1, last+1), 18, mutedInk)
			if touch(c, "settings-next", "下一页", 124, "right") && s.page < last {
				s.page++
				p.invalidate()
			}
		}
	})
	return s.page * pageSize, min(count, (s.page+1)*pageSize)
}

func (s *settingsPanel) wifiView(c *ui.Context, p *voicePanel) {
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
	settingsRow(c, summary, "IP  "+ip, func() {
		if touch(c, "wifi-scan", "扫描", 110, "scan") && s.result == nil {
			s.page = 0
			s.run(p, "扫描 Wi-Fi", func(ctx context.Context) error {
				if device == "" {
					return nil
				}
				_, err := nm(ctx, "-w", "10", "device", "wifi", "list", "ifname", device, "--rescan", "yes")
				return err
			})
		}
	})
	first, end := s.pages(c, p, len(s.status.wifi))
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
		settingsRow(c, network.ssid, strings.Join(details, "  ·  "), func() {
			if network.active {
				label(c, "已连接", 19, mint)
			} else if touch(c, "wifi-"+network.ssid, "连接", 110, "connect") && s.result == nil {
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

func (s *settingsPanel) passwordView(c *ui.Context, p *voicePanel) {
	label(c, "连接 "+s.target.ssid, 25, ink).FillWidth().MaxLines(1)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		text := "请输入 Wi-Fi 密码"
		if s.password != "" {
			text = strings.Repeat("•", len(s.password))
		}
		label(c, text, 23, mint).Grow(1).MaxLines(1)
		if touch(c, "password-delete", "退格", 110, "delete") && len(s.password) > 0 {
			s.password = s.password[:len(s.password)-1]
			p.invalidate()
		}
		if touch(c, "password-submit", "连接", 110, "connect") && len(s.password) >= 8 {
			s.joinWiFi(p, s.target, s.password)
		}
	})
	layouts := [][]string{
		{"1234567890", "qwertyuiop", "asdfghjkl", "zxcvbnm"},
		{"1234567890", strings.ToUpper("qwertyuiop"), strings.ToUpper("asdfghjkl"), strings.ToUpper("zxcvbnm")},
		{"!@#$%^&*()", "-_+=[]{}|\\", ";:'\",.<>/?", "~`"},
	}
	for _, row := range layouts[s.keyboard] {
		ui.Row(c).Gap(8).Children(func() {
			for _, char := range row {
				if touch(c, "key-"+string(char), string(char), 65) && len(s.password) < 64 {
					s.password += string(char)
					p.invalidate()
				}
			}
		})
	}
	ui.Row(c).Gap(8).Children(func() {
		for index, title := range []string{"小写", "大写", "符号", "空格"} {
			if touch(c, "keyboard-"+title, title, 100) {
				if index < len(layouts) {
					s.keyboard = index
				} else if len(s.password) < 64 {
					s.password += " "
				}
				p.invalidate()
			}
		}
		label(c, "至少 8 个字符", 17, mutedInk)
	})
}

func (s *settingsPanel) bluetoothView(c *ui.Context, p *voicePanel, speaker speakerStatus) {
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
	settingsRow(c, "蓝牙音箱模式", detail, func() {
		if speaker.Available && touch(c, "bt-speaker", action, 145, "bt") && s.result == nil {
			s.run(p, action, func(context.Context) error { return btSpeaker.window(speaker.Seconds == 0) })
		}
	})
	title, button, power := "蓝牙已关闭", "开启", "on"
	if s.status.btPower {
		title, button, power = "蓝牙已开启", "关闭", "off"
	}
	if s.status.btErr != "" {
		title = s.status.btErr
	}
	settingsRow(c, title, "", func() {
		if touch(c, "bt-power", button, 110, "power") && s.result == nil {
			s.run(p, button+"蓝牙", func(ctx context.Context) error {
				return bluetoothAction(ctx, "power", power)
			})
		}
		if s.status.btPower && touch(c, "bt-scan", "扫描", 110, "scan") && s.result == nil {
			s.page = 0
			s.run(p, "扫描蓝牙", scanBluetooth)
		}
	})
	first, end := s.pages(c, p, len(s.status.bt))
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
		settingsRow(c, name, detail+"  ·  "+device.address, func() {
			icon := "connect"
			if device.connected {
				icon = "disconnect"
			}
			if s.status.btPower && touch(c, "bt-"+device.address, button, 110, icon) && s.result == nil {
				s.run(p, button+"蓝牙设备", func(ctx context.Context) error {
					return bluetoothAction(ctx, action, device.address)
				})
			}
		})
	}
}
