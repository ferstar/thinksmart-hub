package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func hardwareBrightness() int {
	raw, err := os.ReadFile("/sys/class/backlight/backlight/brightness")
	if err == nil {
		if value, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			return max(0, min(100, (value-1400)*100/(4095-1400)))
		}
	}
	return 100
}

func (p *voicePanel) watchVolume(ctx context.Context) {
	for ctx.Err() == nil {
		command := exec.CommandContext(ctx, "pactl", "subscribe")
		command.Env = append(os.Environ(), "LC_ALL=C")
		output, err := command.StdoutPipe()
		if err == nil && command.Start() == nil {
			scanner := bufio.NewScanner(output)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.Contains(line, " on sink #") || strings.Contains(line, " on server ") {
					p.refreshVolume(ctx)
				}
			}
			command.Wait()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

type volumeKey struct {
	device string
	code   uint16
	step   int
}

func (p *voicePanel) watchVolumeKeys(ctx context.Context) {
	for _, key := range []volumeKey{
		{setting("DIM_VOLUME_UP_DEVICE", "/dev/input/by-path/platform-gpio-keys-event"), 115, 5},
		{setting("DIM_VOLUME_DOWN_DEVICE", "/dev/input/by-path/platform-200f000.spmi-platform-200f000.spmi:pmic@0:pon@800:resin-event"), 114, -5},
	} {
		go func() {
			file, err := os.Open(filepath.Clean(key.device))
			if err != nil {
				return
			}
			defer file.Close()
			stop := context.AfterFunc(ctx, func() { file.Close() })
			defer stop()
			var event [24]byte
			for {
				if _, err := io.ReadFull(file, event[:]); err != nil {
					return
				}
				if step := volumeKeyStep(event, key); step != 0 {
					p.adjust("volume", step)
				}
			}
		}()
	}
}

func volumeKeyStep(event [24]byte, key volumeKey) int {
	kind := binary.NativeEndian.Uint16(event[16:18])
	code := binary.NativeEndian.Uint16(event[18:20])
	value := binary.NativeEndian.Uint32(event[20:24])
	if kind == 1 && code == key.code && (value == 1 || value == 2) {
		return key.step
	}
	return 0
}

type quickSlider struct{}

func sliderGesture(element ui.Element, preview func(float32), commit func(float32)) {
	active := false
	touchID := uint64(0)
	finish := func() {
		active = false
		panel.dragging = false
		panel.invalidate()
	}
	ui.OnCleanup(func() {
		if active {
			panel.dragging = false
		}
	})
	element.OnTouch(func(ev ui.Touch) {
		if ev.Phase == ui.TouchBegan && !active {
			active = true
			touchID = ev.ID
			panel.dragging = true
		}
		if !active || ev.ID != touchID {
			return
		}
		switch ev.Phase {
		case ui.TouchBegan, ui.TouchMoved:
			preview(ev.X)
		case ui.TouchEnded:
			commit(ev.X)
			finish()
		case ui.TouchCanceled:
			finish()
		}
	}).OnPointer(func(ev ui.PointerEvent) {
		if ev.Pointer == ui.PointerTouch || ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			active = true
			panel.dragging = true
			preview(ev.X)
		case ui.PointerMove:
			if active {
				preview(ev.X)
			}
		case ui.PointerRelease:
			if active {
				commit(ev.X)
				finish()
			}
		case ui.PointerCancel:
			if active {
				finish()
			}
		}
	})
}

func (s *quickSlider) view(id, name string, level int, width float32, set func(int)) {
	slider := ui.ButtonBase().Key(id).Style(style.Width(width), style.Height(46)).Role(ui.RoleSlider).Label(name).
		Range(0, 100, float64(max(0, min(100, level))))
	track := width - 26
	at := func(x float32) int { return int(100*min(1, max(0, (x-13)/track)) + .5) }
	dragging := false
	commit := func(next int) { level = next; dragging = false; slider.Repaint(); set(next) }
	sliderGesture(slider, func(x float32) { level = at(x); dragging = true; slider.Repaint() }, func(x float32) { commit(at(x)) })
	slider.OnShortcut(0, ui.KeyLeft, func() { commit(max(0, level-5)) })
	slider.OnShortcut(0, ui.KeyRight, func() { commit(min(100, level+5)) })
	slider.Draw(func(p *ui.Painter, r ui.Rect) {
		value := float32(min(100, max(0, level))) / 100
		color, radius := mint, float32(9)
		if dragging {
			color, radius = ink, 11
		}
		p.Fill(ui.Rect{X: r.X + 13, Y: r.Y + 20, W: track, H: 6}, divider, 3)
		p.Fill(ui.Rect{X: r.X + 13, Y: r.Y + 20, W: track * value, H: 6}, color, 3)
		p.Fill(ui.Rect{X: r.X + 13 + track*value - radius, Y: r.Y + 23 - radius, W: radius * 2, H: radius * 2}, color, radius)
	})
}

func (p *voicePanel) display() {
	c := ui.Current()
	p.Lock()
	p.viewRevision, p.viewContext = ui.NewSignal(uint64(0)), c
	p.Unlock()
	ui.Dynamic(func() {
		p.viewRevision.Get()
		p.Lock()
		state := p.state
		p.Unlock()
		size := c.Size().Get()
		w, h := size.Width, size.Height
		rotated := state.rotation != 0 && w > h
		if rotated {
			w, h = h, w
		}
		p.layoutWidth = w
		night := state.nightClock && state.phase == "idle" && state.alarm == ""
		home := !night && state.alarm == "" && p.settings.tab == ""
		if wasHome := p.homeVisible.Swap(home); home && !wasHome {
			p.album.send("refresh")
		}
		p.thermalVisible.Store(!night && state.alarm == "" && p.settings.tab == "hardware")
		view := func() {
			if night {
				p.nightClockView(w, h)
				return
			}
			p.view(state, w, h)
			overlays := func() {
				if state.volumeUntil.After(time.Now()) {
					volumeHUD(state, w, h)
				}
				if p.quickOpen && p.settings.tab == "" && state.alarm == "" {
					p.quickControls(state, w, h)
				}
			}
			if rotated {
				overlays()
			} else {
				ui.Overlay(overlays)
			}
		}
		if rotated {
			// The compositor remains in its fixed kiosk mode. MyGo applies this
			// transform to both rendering and touch hit-testing.
			ui.Box().Style(style.Width(size.Width), style.Height(size.Height), style.Background(background)).Children(func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left((size.Width-w)/2), style.Top((size.Height-h)/2),
					style.Width(w), style.Height(h), style.Origin(.5, .5), style.Rotate(state.rotation)).Children(view)
			})
		} else {
			view()
		}
	})
}

func (p *voicePanel) nightClockView(w, h float32) {
	now := time.Now()
	clock := ui.ButtonBase().Key("night-clock").Label("退出暗夜时钟").Style(
		style.Width(w), style.Height(h), style.Background(style.Hex("#000000")),
		style.Align(style.Center), style.Justify(style.Center), style.Direction(style.Vertical), style.Gap(13))
	clock.OnClick(func() {
		p.nightHoldUntil.Store(time.Now().Add(time.Minute).UnixNano())
		p.change(func(s *panelState) { s.nightClock = false })
	})
	clock.Children(func() {
		color := style.Hex("#756455")
		ui.Text(now.Format("15:04")).Style(style.Font("DejaVu Sans"), style.FontSize(min(float32(120), w*.16)), style.TextColor(color))
		label(fmt.Sprintf("%d月%d日", now.Month(), now.Day()), 21, color)
	})
}

func (p *voicePanel) quickControls(state panelState, width, height float32) {
	ui.Box().Key("quick-backdrop").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(width), style.Height(height), style.Background(style.RGBA(5, 7, 12, .32))).
		OnClick(func() {
			p.quickOpen = false
			p.invalidate()
		})
	pad := max(float32(22), min(width*.045, 60))
	const cardWidth = 390
	card := ui.Column().Key("quick-card").Style(style.Position(style.Absolute), style.Right(pad), style.Top(pad+54), style.Width(cardWidth), style.Padding(22), style.Gap(8), style.Radius(24), style.Background(surface), style.BorderWidth(1), style.BorderColor(divider), style.Shadow(style.BoxShadow{X: 0, Y: 14, Blur: 32, Spread: 0, Color: style.RGBA(0, 0, 0, .50)}))
	card.OnClick(func() {})
	card.Children(func() {
		label("显示与声音", 24, ink).Style(style.FontWeight(style.Bold))
		brightness := state.brightness
		text := "自动"
		if brightness < 0 {
			brightness = hardwareBrightness()
		} else {
			text = fmt.Sprintf("%d%%", brightness)
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
			ui.Icon(controlIcons["sun"]).Style(style.FontSize(19), style.TextColor(mint))
			label("亮度", 18, ink)
			ui.Spacer()
			label(text, 16, mutedInk)
			title := "设为自动"
			if state.brightness < 0 {
				title = "自动已开"
			}
			panelButton("quick-auto", title, "切换自动亮度", "", 104, 40, state.brightness < 0, true).OnClick(func() {
				if state.brightness < 0 {
					p.adjust("brightness-set", brightness)
				} else {
					p.adjust("auto", 0)
				}
			})
		})
		p.brightnessDrag.view("brightness-slider", "亮度", brightness, cardWidth-44, func(value int) { p.adjust("brightness-set", value) })
		ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
			ui.Icon(controlIcons["volume"]).Style(style.FontSize(19), style.TextColor(mint))
			label("音量", 18, ink)
			ui.Spacer()
			label(volumeLabel(state), 16, mutedInk)
		})
		p.volumeDrag.view("volume-slider", "音量", state.volume, cardWidth-44, func(value int) { p.adjust("volume-set", value) })
	})
}

func volumeHUD(state panelState, width, height float32) {
	const hudWidth = 340
	ui.Row().Key("volume-hud").Style(style.Position(style.Absolute), style.Right(max(20, (width-hudWidth)/2)), style.Top(height-109), style.Width(hudWidth), style.Height(64), style.Padding(0, 18, 0, 18), style.Gap(13), style.Radius(26), style.Background(surface), style.BorderWidth(1), style.BorderColor(divider), style.Align(style.Center)).PassThrough(true).Children(func() {
		ui.Icon(controlIcons["volume"]).Style(style.FontSize(25), style.TextColor(mint))
		level := max(0, min(100, state.volume))
		if state.muted {
			level = 0
		}
		ui.Row().Style(style.Width(206), style.Height(6), style.Radius(3), style.Background(divider)).Children(func() {
			ui.Box().Style(style.Width(206*float32(level)/100), style.Height(6), style.Radius(3), style.Background(mint))
		})
		label(volumeLabel(state), 18, ink)
	})
}
