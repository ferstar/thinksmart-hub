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

type quickSlider struct{ lastTouch time.Time }

func (s *quickSlider) view(c *ui.Context, id, name string, level int, width float32, set func(int)) {
	slider := ui.ButtonBase(c.Key(id)).Width(width).Height(46).Role(ui.RoleSlider).Label(name).
		Range(0, 100, float64(max(0, min(100, level))))
	track := width - 26
	at := func(x float32) int { return int(100*min(1, max(0, (x-13)/track)) + .5) }
	x, _, _ := slider.PointerPosition()
	_, _, dragging := slider.Dragged()
	_, _, released := slider.DragEnded()
	clicked := slider.Clicked()
	commit := func(next int) { level = next; set(next) }
	for _, finger := range slider.Touches() {
		s.lastTouch = time.Now()
		switch finger.Phase {
		case ui.TouchBegan, ui.TouchMoved, ui.TouchStationary:
			level, dragging = at(finger.X), true
		case ui.TouchEnded:
			commit(at(finger.X))
		}
		break
	}
	if time.Since(s.lastTouch) > 200*time.Millisecond {
		switch {
		case clicked || released:
			commit(at(x))
		case dragging:
			level = at(x)
		}
	}
	if slider.Shortcut(0, ui.KeyLeft) {
		commit(max(0, level-5))
	}
	if slider.Shortcut(0, ui.KeyRight) {
		commit(min(100, level+5))
	}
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

func (p *voicePanel) display(c *ui.Context) {
	p.view(c)
	p.Lock()
	state := p.state
	p.Unlock()
	width, height := c.Size()
	ui.Overlay(c, func() {
		if state.volumeUntil.After(time.Now()) {
			volumeHUD(c, state, width, height)
		}
		if p.quickOpen && p.settings.tab == "" && state.alarm == "" {
			p.quickControls(c, state, width, height)
		}
	})
}

func (p *voicePanel) quickControls(c *ui.Context, state panelState, width, height float32) {
	if ui.Box(c.Key("quick-backdrop")).Absolute().Left(0).Top(0).Size(width, height).
		Background(ui.RGBA(5, 7, 12, .32)).Clicked() {
		p.quickOpen = false
		p.invalidate()
	}
	pad := max(float32(22), min(width*.045, 60))
	const cardWidth = 390
	card := ui.Column(c.Key("quick-card")).Absolute().Right(pad).Top(pad+54).Width(cardWidth).
		Padding(22).Gap(8).Radius(24).Background(surface).Border(1, divider).
		Shadow(0, 14, 32, 0, ui.RGBA(0, 0, 0, .50))
	card.Clicked()
	card.Children(func() {
		label(c, "显示与声音", 24, ink).Bold()
		brightness := state.brightness
		text := "自动"
		if brightness < 0 {
			brightness = hardwareBrightness()
		} else {
			text = fmt.Sprintf("%d%%", brightness)
		}
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, controlIcons["sun"]).FontSize(19).TextColor(mint)
			label(c, "亮度", 18, ink)
			ui.Spacer(c)
			label(c, text, 16, mutedInk)
			title := "设为自动"
			if state.brightness < 0 {
				title = "自动已开"
			}
			if panelButton(c, "quick-auto", title, "切换自动亮度", "", 104, 40, state.brightness < 0, true) {
				if state.brightness < 0 {
					p.adjust("brightness-set", brightness)
				} else {
					p.adjust("auto", 0)
				}
			}
		})
		p.brightnessDrag.view(c, "brightness-slider", "亮度", brightness, cardWidth-44, func(value int) { p.adjust("brightness-set", value) })
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, controlIcons["volume"]).FontSize(19).TextColor(mint)
			label(c, "音量", 18, ink)
			ui.Spacer(c)
			label(c, volumeLabel(state), 16, mutedInk)
		})
		p.volumeDrag.view(c, "volume-slider", "音量", state.volume, cardWidth-44, func(value int) { p.adjust("volume-set", value) })
	})
}

func volumeHUD(c *ui.Context, state panelState, width, height float32) {
	const hudWidth = 340
	ui.Row(c.Key("volume-hud")).Absolute().Right(max(20, (width-hudWidth)/2)).Top(height-109).
		Width(hudWidth).Height(64).PaddingX(18).Gap(13).Radius(26).Background(surface).
		Border(1, divider).AlignItems(ui.Center).PassThrough().Children(func() {
		ui.Icon(c, controlIcons["volume"]).FontSize(25).TextColor(mint)
		level := max(0, min(100, state.volume))
		if state.muted {
			level = 0
		}
		ui.Row(c).Width(206).Height(6).Radius(3).Background(divider).Children(func() {
			ui.Box(c).Width(206 * float32(level) / 100).Height(6).Radius(3).Background(mint)
		})
		label(c, volumeLabel(state), 18, ink)
	})
}
