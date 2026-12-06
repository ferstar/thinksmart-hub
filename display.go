package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type panelState struct {
	wifi, bluetooth             string
	microphone                  micStatus
	alarm, weather              string
	progress                    string
	phase, heard, reply, notice string
	volume, brightness          int
	muted                       bool
}

type voicePanel struct {
	sync.Mutex
	state    panelState
	window   *mygo.Window
	controls sync.Mutex
	settings settingsPanel
	album    photoAlbum
	music    musicPanel
}

var panel = voicePanel{
	state: panelState{phase: "starting", volume: -1, brightness: -1},
	album: photoAlbum{actions: make(chan string, 4)},
	music: musicPanel{commands: make(chan musicRequest, 4)},
}

func (p *voicePanel) change(fn func(*panelState)) {
	p.Lock()
	previous := p.state
	fn(&p.state)
	window := p.window
	changed := p.state != previous
	p.Unlock()
	if changed && window != nil {
		window.Invalidate()
	}
}

func (p *voicePanel) transition(phase string) {
	p.change(func(s *panelState) {
		s.phase = phase
		s.progress = ""
		if phase == "listening" || phase == "thinking" {
			s.heard, s.reply = "", ""
		}
	})
}

func (p *voicePanel) transcript(ctx context.Context, text string) {
	p.change(func(s *panelState) {
		if ctx.Err() == nil {
			s.heard = text
		}
	})
}

func (p *voicePanel) speaking(ctx context.Context, clause string) {
	p.change(func(s *panelState) {
		if ctx.Err() == nil {
			s.phase, s.reply = "speaking", clause
		}
	})
}

func (p *voicePanel) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Output()
	volume := -1
	if fields := strings.Fields(string(output)); err == nil && len(fields) >= 2 {
		if v, e := strconv.ParseFloat(fields[1], 64); e == nil {
			volume = int(math.Round(v * 100))
		}
	}
	var hint struct {
		Brightness *int `json:"brightness"`
	}
	data, _ := os.ReadFile(screenPath())
	_ = json.Unmarshal(data, &hint)
	brightness := -1
	if hint.Brightness != nil {
		brightness = *hint.Brightness
	}
	p.change(func(s *panelState) {
		s.volume = volume
		s.muted = strings.Contains(string(output), "MUTED")
		s.brightness = brightness
	})
}

func (p *voicePanel) adjust(action string, step int) {
	go func() {
		p.controls.Lock()
		defer p.controls.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var err error
		switch action {
		case "screen":
			err = updateScreen("off", "")
		case "brightness":
			p.Lock()
			level := p.state.brightness
			p.Unlock()
			if level < 0 {
				level = 100
				if raw, e := os.ReadFile("/sys/class/backlight/backlight/brightness"); e == nil {
					if hw, e := strconv.Atoi(strings.TrimSpace(string(raw))); e == nil {
						level = max(0, min(100, (hw-1400)*100/(4095-1400)))
					}
				}
			}
			err = updateScreen("brightness", strconv.Itoa(max(0, min(100, level+step))))
		case "auto":
			err = updateScreen("brightness", "auto")
		case "volume":
			amount := "10%+"
			if step < 0 {
				amount = "10%-"
			}
			err = exec.CommandContext(ctx, "wpctl", "set-volume", "-l", "1.0", "@DEFAULT_AUDIO_SINK@", amount).Run()
		}
		p.change(func(s *panelState) {
			s.notice = ""
			if err != nil {
				s.notice = "操作未完成"
			}
		})
		if err != nil {
			log.Printf("[display] %s: %v", action, err)
		}
		p.refresh(ctx)
	}()
}

var ink = ui.Hex("#f3f2e9")
var mutedInk = ui.Hex("#b2c4be")
var mint = ui.Hex("#a2ebc3")
var surface = ui.Hex("#19312c")

func label(c *ui.Context, text string, size float32, color ui.Color) ui.Element {
	return ui.Text(c, text).Font("Noto Sans CJK SC").FontSize(size).TextColor(color)
}

func (p *voicePanel) view(c *ui.Context) {
	p.Lock()
	s := p.state
	p.Unlock()
	if s.alarm != "" {
		ui.Column(c).Fill().Padding(60).Gap(24).AlignItems(ui.Center).Justify(ui.Center).
			Background(ui.Hex("#10241f")).Children(func() {
			micBanner(c, s.microphone)
			label(c, "提醒时间到了", 32, mint)
			label(c, s.alarm, 48, ink).FillWidth().MaxLines(5)
			if touch(c, "dismiss-reminder", "关闭", 160, "stop") {
				select {
				case dismissReminder <- struct{}{}:
				default:
				}
			}
		})
		return
	}
	if p.settings.tab != "" {
		p.settings.view(c, p, s)
		return
	}
	now := time.Now()
	weekdays := [...]string{"日", "一", "二", "三", "四", "五", "六"}
	states := map[string]string{"starting": "正在准备", "idle": "待机", "listening": "正在聆听", "thinking": "正在思考", "speaking": "正在回答", "followup": "等待续聊"}
	w, h := c.Size()
	pad := max(float32(22), min(w*.045, 60))
	clockSize := max(float32(50), min(h*.14, 112))
	contentHeight := max(160, h-2*pad-199)
	if s.microphone.muted() {
		contentHeight -= 71
	}
	p.music.Lock()
	music, art, musicNotice := p.music.status, p.music.art, p.music.notice
	p.music.Unlock()
	p.album.Lock()
	slide := p.album.slide
	fullscreen := p.album.fullscreen
	p.album.Unlock()
	if (music.active() || s.microphone.muted()) && fullscreen != nil {
		p.album.showPhoto(nil, p.invalidate)
	} else if fullscreen != nil {
		ui.Image(c.Key("album-fullscreen"), fullscreen).Width(w).Height(h).
			Fit(ui.Contain).Background(ui.Hex("#000000")).
			OnClick(func() { p.album.showPhoto(nil, p.invalidate) })
		return
	}
	ui.Column(c).Fill().Padding(pad).Gap(15).Background(ui.Hex("#10241f")).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(13).Children(func() {
			label(c, "语音助手", 24, ink).Bold()
			ui.Spacer(c)
			status := states[s.phase]
			if s.progress != "" {
				status = s.progress
			}
			phaseBadge(c, s.phase, status)
			if touch(c, "settings", "设置", 110, "settings") {
				p.settings.tab = "wifi"
				p.settings.run(p, "", nil)
				p.invalidate()
			}
		})
		deviceStatusBar(c, s)
		micBanner(c, s.microphone)
		ui.Row(c).FillWidth().Grow(1).Gap(24).Children(func() {
			ui.Column(c).Grow(1).Height(contentHeight).Gap(12).Children(func() {
				ui.Column(c).Gap(0).Children(func() {
					ui.Text(c, now.Format("15:04")).Font("DejaVu Sans").FontSize(clockSize).TextColor(ink)
					label(c, fmt.Sprintf("%d月%d日  星期%s", now.Month(), now.Day(), weekdays[now.Weekday()]), 24, mutedInk)
					if s.weather != "" {
						label(c, s.weather, 20, mutedInk).MaxLines(1)
					}
				})
				ui.Column(c).FillWidth().Grow(1).Gap(10).Padding(18).Radius(18).Background(ui.Hex("#152c26")).Justify(ui.Center).Children(func() {
					if s.heard != "" {
						label(c, "你说", 16, mint)
						label(c, s.heard, 23, mutedInk).FillWidth().MaxLines(2)
					}
					if s.reply != "" {
						label(c, s.reply, 28, ink).FillWidth().MaxLines(3)
					} else if s.microphone.muted() {
						label(c, "解除静音后即可说话", 25, alertInk)
					} else if s.phase == "idle" {
						label(c, "说「你好渣渣辉」或点「说话」", 28, ink).FillWidth().MaxLines(2)
					}
					if s.notice != "" {
						label(c, s.notice, 20, ui.Hex("#ffc18b"))
					}
				})
				ui.Row(c).FillWidth().Gap(12).Children(func() {
					for _, control := range []struct {
						action      voiceAction
						title, icon string
					}{{manualSpeak, "说话", "mic"}, {manualAbort, "打断", "pause"}, {manualEnd, "结束", "stop"}} {
						if control.action == manualSpeak && s.microphone.muted() {
							continue
						}
						if touch(c, string(control.action), control.title, 106, control.icon) && s.phase != "starting" {
							select {
							case voiceActions <- control.action:
							default:
							}
						}
					}
				})
			})
			if music.active() {
				p.music.view(c, music, art, musicNotice, (w-2*pad)*.49, contentHeight)
			} else if slide.bitmap != nil {
				photoWidth, photoHeight := ui.ImageSize(slide.bitmap)
				available := w - 2*pad
				frameWidth := min(available*.56, (contentHeight-66)*photoWidth/photoHeight)
				p.album.view(c, slide, frameWidth, contentHeight, p.invalidate)
			}
		})
		p.deviceControls(c, s)
	})
}

func (p *voicePanel) invalidate() {
	p.Lock()
	window := p.window
	p.Unlock()
	if window != nil {
		window.Invalidate()
	}
}

func (p *voicePanel) deviceControls(c *ui.Context, s panelState) {
	ui.Box(c).FillWidth().Height(1).Background(ui.Hex("#38524a"))
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
		level := "自动"
		if s.brightness >= 0 {
			level = fmt.Sprintf("%d%%", s.brightness)
		}
		ui.Icon(c, controlIcons["sun"]).FontSize(22).TextColor(mint)
		label(c, "亮度 "+level, 20, ink)
		if touch(c, "dimmer", "−", 54) {
			p.adjust("brightness", -10)
		}
		if touch(c, "brighter", "+", 54) {
			p.adjust("brightness", 10)
		}
		if touch(c, "auto", "自动", 76) {
			p.adjust("auto", 0)
		}
		ui.Spacer(c)
		vol := "—"
		if s.volume >= 0 {
			vol = fmt.Sprintf("%d%%", s.volume)
		}
		if s.muted {
			vol = "静音"
		}
		ui.Icon(c, controlIcons["volume"]).FontSize(22).TextColor(mint)
		label(c, "音量 "+vol, 20, ink)
		if touch(c, "quieter", "−", 54) {
			p.adjust("volume", -10)
		}
		if touch(c, "louder", "+", 54) {
			p.adjust("volume", 10)
		}
		ui.Spacer(c)
		if touch(c, "screen", "熄屏", 112, "screen") {
			p.adjust("screen", 0)
		}
	})
}

func runDisplay(ctx context.Context, stop context.CancelFunc) {
	done := make(chan struct{})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: "语音助手", Width: 1280, Height: 800, FullScreen: true, Content: ui.View(panel.view)})
		panel.Lock()
		panel.window = win
		panel.Unlock()
		go func() { defer close(done); runVoice(ctx); mygo.App.Quit() }()
		go panel.album.run(ctx, win.Invalidate)
		go panel.music.run(ctx, win.Invalidate)
		go refreshWeather(ctx)
		go pollDeviceStatus(ctx)
		go func() {
			var lastMinute int64 = -1
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				panel.refresh(ctx)
				if minute := time.Now().Unix() / 60; minute != lastMinute {
					lastMinute = minute
					win.Invalidate()
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	})
	err := mygo.App.Run()
	stop()
	if err != nil {
		log.Fatal(err)
	}
	<-done
}
