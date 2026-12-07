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
	cast                        castStatus
	voiceAudioBusy              bool
	speaker                     speakerStatus
	wifi, bluetooth             string
	microphone                  micStatus
	alarm, weather              string
	progress                    string
	phase, heard, reply, notice string
	volume, brightness          int
	muted                       bool
	volumeUntil                 time.Time
}

type voicePanel struct {
	sync.Mutex
	state                      panelState
	window                     *mygo.Window
	controls                   sync.Mutex
	volumeRead                 sync.Mutex
	quickOpen                  bool
	brightnessDrag, volumeDrag quickSlider
	settings                   settingsPanel
	album                      photoAlbum
	music                      musicPanel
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
	p.refreshVolume(ctx)
	var hint struct {
		Brightness *int `json:"brightness"`
	}
	data, _ := os.ReadFile(screenPath())
	_ = json.Unmarshal(data, &hint)
	brightness := -1
	if hint.Brightness != nil {
		brightness = *hint.Brightness
	}
	p.change(func(s *panelState) { s.brightness = brightness })
}

func (p *voicePanel) refreshVolume(ctx context.Context) {
	p.volumeRead.Lock()
	defer p.volumeRead.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Output()
	volume := -1
	if fields := strings.Fields(string(output)); err == nil && len(fields) >= 2 {
		if v, e := strconv.ParseFloat(fields[1], 64); e == nil {
			volume = int(math.Round(v * 100))
		}
	}
	if volume < 0 {
		return
	}
	muted := strings.Contains(string(output), "MUTED")
	show := false
	p.change(func(s *panelState) {
		show = s.volume >= 0 && (s.volume != volume || s.muted != muted)
		if show {
			s.volumeUntil = time.Now().Add(2 * time.Second)
		}
		s.volume = volume
		s.muted = muted
	})
	if show {
		time.AfterFunc(2*time.Second, p.invalidate)
	}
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
				level = hardwareBrightness()
			}
			err = updateScreen("brightness", strconv.Itoa(max(0, min(100, level+step))))
		case "auto":
			err = updateScreen("brightness", "auto")
		case "brightness-set":
			err = updateScreen("brightness", strconv.Itoa(step))
		case "volume-set":
			err = exec.CommandContext(ctx, "wpctl", "set-volume", "-l", "1.0", "@DEFAULT_AUDIO_SINK@", fmt.Sprintf("%d%%", step)).Run()
		case "volume":
			amount := fmt.Sprintf("%d%%+", step)
			if step < 0 {
				amount = fmt.Sprintf("%d%%-", -step)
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

var ink = ui.Hex("#f4f6fa")
var mutedInk = ui.Hex("#8e96a8")
var mint = ui.Hex("#a8baff")
var surface = ui.Hex("#161a24")
var background = ui.Hex("#0c0e14")
var controlSurface = ui.Hex("#222838")
var divider = ui.Hex("#2b3242")

func label(c *ui.Context, text string, size float32, color ui.Color) ui.Element {
	return ui.Text(c, text).Font("Noto Sans CJK SC").FontSize(size).TextColor(color)
}

func (p *voicePanel) view(c *ui.Context) {
	p.Lock()
	s := p.state
	p.Unlock()
	if s.alarm != "" {
		ui.Column(c).Fill().Padding(60).Gap(24).AlignItems(ui.Center).Justify(ui.Center).
			Background(background).Children(func() {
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
	pad := max(float32(12), min(w*.016, 20))
	clockSize := max(float32(55), min(h*.205, 162))
	contentHeight := max(160, h-2*pad-63)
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
	ui.Column(c).Fill().Padding(pad).Gap(15).Background(background).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(13).Children(func() {
			ui.Spacer(c)
			p.castBadge(c, s.cast)
			if deviceStatusBar(c, s) {
				p.quickOpen = !p.quickOpen
				p.invalidate()
			}
			if iconButton(c, "settings", "设置", "settings", 48, false) {
				p.settings.tab = "wifi"
				p.settings.run(p, "", nil)
				p.invalidate()
			}
		})
		micBanner(c, s.microphone)
		rightWidth := (w - 2*pad) * .52
		if music.active() {
			rightWidth = (w - 2*pad) * .49
		}
		ui.Row(c).FillWidth().Grow(1).Gap(32).Children(func() {
			ui.Column(c).Grow(1).Height(contentHeight).Gap(12).Children(func() {
				ui.Spacer(c)
				ui.Column(c).Gap(0).Children(func() {
					ui.Text(c, now.Format("15:04")).Font("DejaVu Sans").FontSize(clockSize).TextColor(ink)
					detail := fmt.Sprintf("%d月%d日 · 星期%s", now.Month(), now.Day(), weekdays[now.Weekday()])
					if s.weather != "" {
						detail += "   |   " + s.weather
					}
					label(c, detail, 21, mutedInk).FillWidth().MaxLines(1)
				})
				active := s.phase != "idle" && s.phase != "starting"
				ui.Column(c).FillWidth().Gap(9).MarginTop(18).Children(func() {
					switch {
					case s.phase == "starting" || active:
						status := states[s.phase]
						if s.progress != "" {
							status = s.progress
						}
						phaseBadge(c, s.phase, status)
						if s.heard != "" {
							label(c, s.heard, 21, mutedInk).FillWidth().MaxLines(2)
						}
						if s.reply != "" {
							label(c, s.reply, 27, ink).FillWidth().MaxLines(2)
						}
					case s.speaker.HiFi:
						label(c, "蓝牙直通中 · 点「说话」使用语音", 22, mutedInk).FillWidth().MaxLines(1)
					case !s.microphone.muted():
						label(c, "说「你好渣渣辉」唤醒", 22, mutedInk).FillWidth().MaxLines(1)
					}
					if s.notice != "" {
						label(c, s.notice, 18, mutedInk)
					}
				})
				ui.Spacer(c)
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					if !s.microphone.muted() && s.phase != "starting" && panelButton(c, "speak", "说话", "说话", "mic", 152, 62, true, true) {
						sendVoiceAction(manualSpeak)
					}
					if active {
						if s.phase == "speaking" || s.phase == "thinking" {
							if touch(c, "abort", "打断", 98, "pause") {
								sendVoiceAction(manualAbort)
							}
						}
						if touch(c, "end", "结束", 98, "stop") {
							sendVoiceAction(manualEnd)
						}
					}
					if iconButton(c, "home-screen", "熄屏", "screen", 52, false) {
						p.adjust("screen", 0)
					}
				})
			})
			if music.active() {
				p.music.view(c, music, art, musicNotice, rightWidth, contentHeight)
			} else if slide.bitmap != nil {
				p.album.view(c, slide, rightWidth, contentHeight, p.invalidate)
			}
		})
	})
}

func sendVoiceAction(action voiceAction) {
	select {
	case voiceActions <- action:
	default:
	}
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
	p.compactControls(c, s, true)
}

func (p *voicePanel) compactControls(c *ui.Context, s panelState, screen bool) {
	level := "自动"
	if s.brightness >= 0 {
		level = fmt.Sprintf("%d%%", s.brightness)
	}
	volume := volumeLabel(s)
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
		p.controlPill(c, "brightness", "亮度", "sun", level)
		if s.brightness >= 0 && panelButton(c, "auto", "自动", "恢复自动亮度", "", 65, 44, false, true) {
			p.adjust("auto", 0)
		}
		p.controlPill(c, "volume", "音量", "volume", volume)
		if screen {
			ui.Spacer(c)
			if iconButton(c, "settings-screen", "熄屏", "screen", 44, false) {
				p.adjust("screen", 0)
			}
		}
	})
}

func (p *voicePanel) controlPill(c *ui.Context, action, name, icon, value string) {
	ui.Row(c).Height(44).PaddingX(6).Gap(2).Radius(22).Background(surface).AlignItems(ui.Center).Children(func() {
		if iconButton(c, action+"-down", "降低"+name, "minus", 44, false) {
			p.adjust(action, -10)
		}
		ui.Icon(c, controlIcons[icon]).FontSize(17).TextColor(mutedInk)
		label(c, value, 16, ink).Width(44)
		if iconButton(c, action+"-up", "提高"+name, "plus", 44, false) {
			p.adjust(action, 10)
		}
	})
}

func runDisplay(ctx context.Context, stop context.CancelFunc) {
	done := make(chan struct{})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: "语音助手", Width: 1280, Height: 800, FullScreen: true, Content: ui.View(panel.display)})
		panel.Lock()
		panel.window = win
		panel.Unlock()
		go func() { defer close(done); runVoice(ctx); mygo.App.Quit() }()
		go panel.album.run(ctx, win.Invalidate)
		go panel.music.run(ctx, win.Invalidate)
		go refreshWeather(ctx)
		go pollDeviceStatus(ctx)
		go btSpeaker.run(ctx, &panel)
		go panel.watchVolume(ctx)
		panel.watchVolumeKeys(ctx)
		go func() {
			var lastMinute int64 = -1
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				panel.refresh(ctx)
				panel.refreshCast(ctx)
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
