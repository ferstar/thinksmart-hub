package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var controlIcons = makeControlIcons()

func makeControlIcons() map[string]*ui.SVG {
	paths := map[string]string{
		"cast":       `<path d="M3 9V5h18v14h-5M3 12a7 7 0 0 1 7 7m-7-3a3 3 0 0 1 3 3m-3 0h.1"/>`,
		"settings":   `<circle cx="12" cy="12" r="3"/><path d="m10 3-.6 2.2-2 .9-2.1-.9-2 3.5 1.7 1.5v2.5l-1.7 1.5 2 3.5 2.1-.9 2 .9.6 2.3h4l.6-2.3 2-.9 2.1.9 2-3.5-1.7-1.5v-2.5l1.7-1.5-2-3.5-2.1.9-2-.9L14 3z"/>`,
		"screen":     `<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8m-4-4v4m5-13-6 5"/>`,
		"sun":        `<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5"/>`,
		"volume":     `<path d="M3 9h4l5-4v14l-5-4H3zm12 0a4 4 0 0 1 0 6m2-9a8 8 0 0 1 0 12"/>`,
		"wifi":       `<path d="M3 8a14 14 0 0 1 18 0M6 12a9 9 0 0 1 12 0m-9 4a4 4 0 0 1 6 0m-3 4h.1"/>`,
		"bt":         `<path d="M12 3v18l5-4L7 7m5-4 5 4L7 17"/>`,
		"back":       `<path d="m13 6-6 6 6 6m-6-6h13"/>`,
		"left":       `<path d="m15 6-6 6 6 6"/>`,
		"right":      `<path d="m9 6 6 6-6 6"/>`,
		"scan":       `<circle cx="10.5" cy="10.5" r="5.5"/><path d="m15 15 5 5"/>`,
		"connect":    `<path d="m10 8 3-3a4 4 0 0 1 6 6l-3 3m-2 2-3 3a4 4 0 0 1-6-6l3-3m1 5 6-6"/>`,
		"disconnect": `<path d="m13 5 1-1a4 4 0 0 1 6 6l-1 1m-8 8-1 1a4 4 0 0 1-6-6l1-1M5 5l14 14"/>`,
		"power":      `<path d="M12 3v9M7 6a8 8 0 1 0 10 0"/>`,
		"delete":     `<path d="M3 12l6-7h11a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H9zm9-3 5 6m0-6-5 6"/>`,
		"mic":        `<rect x="9" y="3" width="6" height="12" rx="3"/><path d="M5 11v1a7 7 0 0 0 14 0v-1m-7 8v3"/>`,
		"mic-off":    `<path d="M9 9V6a3 3 0 0 1 6 0v5M5 11v1a7 7 0 0 0 12 5m-5 2v3M3 3l18 18"/>`,
		"asr":        `<path d="M3 12h2m3-4v8m4-12v16m4-12v8m3-4h2"/>`,
		"expand":     `<path d="M4 9V4h5m6 0h5v5m0 6v5h-5m-6 0H4v-5"/>`,
		"stop":       `<rect x="6" y="6" width="12" height="12" rx="2"/>`,
		"pause":      `<path d="M9 5v14m6-14v14"/>`,
		"play":       `<path d="m8 5 11 7-11 7z"/>`,
		"music":      `<path d="M9 18V6l11-3v12"/><ellipse cx="6" cy="18" rx="3" ry="2"/><ellipse cx="17" cy="15" rx="3" ry="2"/>`,
		"previous":   `<path d="M5 5v14m14-14-11 7 11 7z"/>`,
		"next":       `<path d="M19 5v14M5 5l11 7-11 7z"/>`,
		"repeat":     `<path d="M4 10V8a3 3 0 0 1 3-3h13m-4-3 4 3-4 3m4 6v2a3 3 0 0 1-3 3H4m4-3-4 3 4 3"/>`,
		"repeat-one": `<path d="M4 10V8a3 3 0 0 1 3-3h13m-4-3 4 3-4 3m4 6v2a3 3 0 0 1-3 3H4m4-3-4 3 4 3m2-11 2-1v6"/>`,
		"shuffle":    `<path d="M3 6h3c4 0 6 12 11 12h4m-3-3 3 3-3 3M3 18h3c4 0 6-12 11-12h4m-3-3 3 3-3 3"/>`,
		"minus":      `<path d="M5 12h14"/>`,
		"plus":       `<path d="M5 12h14m-7-7v14"/>`,
	}
	icons := make(map[string]*ui.SVG, len(paths))
	for name, path := range paths {
		icons[name], _ = ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + path + `</svg>`))
	}
	return icons
}

func touch(id, title string, width float32, icon string) ui.Element {
	return panelButton(id, title, title, icon, width, 58, false, false)
}

func touchAction(id, title string, width float32, icon string, click func()) {
	touch(id, title, width, icon).OnClick(click)
}

func iconButton(id, title, icon string, size float32, primary bool) ui.Element {
	return panelButton(id, "", title, icon, size, size, primary, true)
}

func panelButton(id, title, accessible, icon string, width, height float32, primary, round bool) ui.Element {
	radius := float32(13)
	if round {
		radius = height / 2
	}
	foreground := ink
	fill := controlSurface
	pressedFill := s.Hex("#353e58")
	if primary {
		fill, foreground = mint, s.Hex("#101728")
		pressedFill = s.Hex("#829cf2")
	} else if round {
		fill = s.RGBA(0, 0, 0, 0)
	}
	fingerDown := ui.NewSignal(false)
	button := ui.ButtonBase().Key(id).Style(s.Width(width), s.Height(height), s.Radius(radius),
		s.Background(func() s.Color {
			if fingerDown.Get() {
				return pressedFill
			}
			return fill
		}),
		s.Pressed(s.Background(pressedFill), s.Y(2))).
		OnTouch(func(finger ui.Touch) {
			fingerDown.Set((finger.Phase == ui.TouchBegan || finger.Phase == ui.TouchMoved) && finger.X >= 0 &&
				finger.X < width && finger.Y >= 0 && finger.Y < height)
		})
	return button.Role(ui.RoleButton).Label(accessible).Children(func() {
		ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Y(func() float32 {
			if fingerDown.Get() {
				return 2
			}
			return 0
		})).Children(func() {
			if glyph := controlIcons[icon]; glyph != nil {
				size := float32(21)
				if primary && title == "" {
					size = 29
				}
				ui.Icon(glyph).Style(s.FontSize(size), s.TextColor(foreground))
			}
			if title != "" {
				label(title, 20, foreground).Style(s.SingleLine(true))
			}
		})
	})
}
