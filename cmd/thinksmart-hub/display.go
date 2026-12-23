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
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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
	rotation                    int
	nightClock                  bool
	thermal                     string
}

type voicePanel struct {
	sync.Mutex
	state                      panelState
	viewRevision               *ui.Signal[uint64]
	viewContext                *ui.Context
	redrawQueued               bool
	screenOff                  atomic.Bool
	homeVisible                atomic.Bool
	thermalVisible             atomic.Bool
	dragging                   bool
	nightHoldUntil             atomic.Int64
	layoutWidth                float32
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
	changed := p.state != previous
	p.Unlock()
	if changed {
		p.invalidate()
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

var ink = style.Hex("#f4f6fa")
var mutedInk = style.Hex("#8e96a8")
var mint = style.Hex("#a8baff")
var surface = style.Hex("#161a24")
var background = style.Hex("#0c0e14")
var controlSurface = style.Hex("#222838")
var divider = style.Hex("#2b3242")

func label(text string, size float32, color style.Color) ui.Element {
	return ui.Text(text).Style(style.Font("Noto Sans CJK SC"), style.FontSize(size), style.TextColor(color))
}

func (p *voicePanel) view(s panelState, w, h float32) {
	if s.alarm != "" {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(60), style.Gap(24), style.Align(style.Center), style.Justify(style.Center), style.Background(background)).Children(func() {
			micBanner(s.microphone)
			label("提醒时间到了", 32, mint)
			label(s.alarm, 48, ink).Style(style.Width(style.Fill), style.MaxLines(5))
			touchAction("dismiss-reminder", "关闭", 160, "stop", func() {
				select {
				case dismissReminder <- struct{}{}:
				default:
				}
			})
		})
		return
	}
	if p.settings.tab != "" {
		p.settings.view(p, s, w)
		return
	}
	now := time.Now()
	weekdays := [...]string{"日", "一", "二", "三", "四", "五", "六"}
	states := map[string]string{"starting": "正在准备", "idle": "待机", "listening": "正在聆听", "thinking": "正在思考", "speaking": "正在回答", "followup": "等待续聊"}
	portrait := h > w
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
		ui.Image(fullscreen).
			Fit(ui.Contain).Key("album-fullscreen").Style(style.Width(w), style.Height(h), style.Background(style.Hex("#000000"))).
			OnClick(func() { p.album.showPhoto(nil, p.invalidate) })
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(pad), style.Gap(15), style.Background(background)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(13)).Children(func() {
			ui.Spacer()
			p.castBadge(s.cast)
			deviceStatusBar(s, func() {
				p.quickOpen = !p.quickOpen
				p.invalidate()
			})
			iconButton("settings", "设置", "settings", 48, false).OnClick(func() {
				p.settings.tab = "wifi"
				p.settings.run(p, "", nil)
				p.invalidate()
			})
		})
		micBanner(s.microphone)
		rightWidth := float32(math.Round(float64((w - 2*pad) * .52)))
		if music.active() {
			rightWidth = (w - 2*pad) * .49
		}
		heroHeight, mediaHeight := contentHeight, contentHeight
		direction := style.Horizontal
		if portrait {
			direction = style.Vertical
			heroHeight = min(float32(440), contentHeight*.42)
			mediaHeight = contentHeight - heroHeight - 32
			rightWidth = w - 2*pad
		}
		ui.Row().Style(style.Direction(direction), style.Width(style.Fill), style.Grow(1), style.Gap(32)).Children(func() {
			heroWidth := style.Width(style.Auto)
			if portrait {
				heroWidth = style.Width(style.Fill)
			}
			ui.Column().Style(heroWidth, style.Grow(1), style.Height(heroHeight), style.Gap(12)).Children(func() {
				ui.Spacer()
				ui.Column().Style(style.Gap(0)).Children(func() {
					ui.Text(now.Format("15:04")).Style(style.Font("DejaVu Sans"), style.FontSize(clockSize), style.TextColor(ink))
					detail := fmt.Sprintf("%d月%d日 · 星期%s", now.Month(), now.Day(), weekdays[now.Weekday()])
					if s.weather != "" {
						detail += "   |   " + s.weather
					}
					label(detail, 21, mutedInk).Style(style.Width(style.Fill), style.MaxLines(1))
				})
				active := s.phase != "idle" && s.phase != "starting"
				ui.Column().Style(style.Width(style.Fill), style.Gap(9), style.Margin(18, 0, 0, 0)).Children(func() {
					switch {
					case s.phase == "starting" || active:
						status := states[s.phase]
						if s.progress != "" {
							status = s.progress
						}
						phaseBadge(s.phase, status)
						if s.heard != "" {
							label(s.heard, 21, mutedInk).Style(style.Width(style.Fill), style.MaxLines(2))
						}
						if s.reply != "" {
							label(s.reply, 27, ink).Style(style.Width(style.Fill), style.MaxLines(2))
						}
					case s.speaker.HiFi:
						label("蓝牙直通中 · 点「说话」使用语音", 22, mutedInk).Style(style.Width(style.Fill), style.MaxLines(1))
					case !s.microphone.muted():
						label("说「小智小智」唤醒", 22, mutedInk).Style(style.Width(style.Fill), style.MaxLines(1))
					}
					if s.notice != "" {
						label(s.notice, 18, mutedInk)
					}
				})
				ui.Spacer()
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
					if !s.microphone.muted() && s.phase != "starting" {
						panelButton("speak", "说话", "说话", "mic", 152, 62, true, true).
							OnClick(func() { sendVoiceAction(manualSpeak) })
					}
					if active {
						if s.phase == "speaking" || s.phase == "thinking" {
							touchAction("abort", "打断", 98, "pause", func() {
								sendVoiceAction(manualAbort)
							})
						}
						touchAction("end", "结束", 98, "stop", func() {
							sendVoiceAction(manualEnd)
						})
					}
					iconButton("home-screen", "熄屏", "screen", 52, false).OnClick(func() {
						p.adjust("screen", 0)
					})
				})
			})
			if music.active() {
				p.music.view(music, art, musicNotice, rightWidth, mediaHeight)
			} else if slide.bitmap != nil {
				p.album.view(slide, rightWidth, mediaHeight, p.invalidate)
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
	viewContext := p.viewContext
	if viewContext == nil || p.redrawQueued || p.screenOff.Load() {
		p.Unlock()
		return
	}
	p.redrawQueued = true
	p.Unlock()
	viewContext.Post(func() {
		p.Lock()
		p.redrawQueued = false
		p.Unlock()
		if !p.dragging && !p.screenOff.Load() {
			p.viewRevision.Set(p.viewRevision.Peek() + 1)
		}
	})
}

func (p *voicePanel) deviceControls(s panelState) {
	p.compactControls(s, true)
}

func (p *voicePanel) compactControls(s panelState, screen bool) {
	level := "自动"
	if s.brightness >= 0 {
		level = fmt.Sprintf("%d%%", s.brightness)
	}
	volume := volumeLabel(s)
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
		p.controlPill("brightness", "亮度", "sun", level)
		if s.brightness >= 0 {
			panelButton("auto", "自动", "恢复自动亮度", "", 65, 44, false, true).
				OnClick(func() { p.adjust("auto", 0) })
		}
		p.controlPill("volume", "音量", "volume", volume)
		if screen {
			ui.Spacer()
			iconButton("settings-screen", "熄屏", "screen", 44, false).OnClick(func() {
				p.adjust("screen", 0)
			})
		}
	})
}

func (p *voicePanel) controlPill(action, name, icon, value string) {
	ui.Row().Style(style.Height(44), style.Padding(0, 6, 0, 6), style.Gap(2), style.Radius(22), style.Background(surface), style.Align(style.Center)).Children(func() {
		iconButton(action+"-down", "降低"+name, "minus", 44, false).OnClick(func() {
			p.adjust(action, -10)
		})
		ui.Icon(controlIcons[icon]).Style(style.FontSize(17), style.TextColor(mutedInk))
		label(value, 16, ink).Style(style.Width(44))
		iconButton(action+"-up", "提高"+name, "plus", 44, false).OnClick(func() {
			p.adjust(action, 10)
		})
	})
}

func runDisplay(ctx context.Context, stop context.CancelFunc) {
	done := make(chan struct{})
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "语音助手", Width: 1280, Height: 800, FullScreen: true, Content: ui.View(panel.display)})
		go func() { defer close(done); runVoice(ctx); mygo.App.Quit() }()
		go panel.album.run(ctx, &panel)
		go panel.music.run(ctx, func() {
			if panel.homeVisible.Load() {
				panel.invalidate()
			}
		})
		go refreshWeather(ctx)
		go panel.runMotion(ctx)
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
				if panel.thermalVisible.Load() && !panel.screenOff.Load() {
					panel.refreshThermal()
				}
				if minute := time.Now().Unix() / 60; minute != lastMinute {
					lastMinute = minute
					panel.invalidate()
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
