package main

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type castStatus struct {
	enabled, airplay, dlna, known, busy bool
}

func (p *voicePanel) refreshCast(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "Id", "-p", "LoadState", "-p", "ActiveState", "dim-cast.target", "dim-airplay.service", "dim-dlna.service").Output()
	if err != nil {
		return
	}
	var status castStatus
	for _, block := range strings.Split(strings.TrimSpace(string(output)), "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			key, value, ok := strings.Cut(line, "=")
			if ok {
				fields[key] = value
			}
		}
		active := fields["ActiveState"] == "active"
		switch fields["Id"] {
		case "dim-cast.target":
			status.enabled, status.known = active, fields["LoadState"] == "loaded"
		case "dim-airplay.service":
			status.airplay = active
		case "dim-dlna.service":
			status.dlna = active
		}
	}
	p.change(func(s *panelState) { status.busy = s.cast.busy; s.cast = status })
}

func (p *voicePanel) toggleCast(enabled bool) {
	p.change(func(s *panelState) { s.cast.busy = true })
	go func() {
		action := "disable"
		if enabled {
			action = "enable"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "systemctl", "--user", action, "--now", "dim-cast.target").Run(); err != nil {
			log.Printf("[cast] %s: %v", action, err)
			p.change(func(s *panelState) { s.notice = "无法切换投屏" })
		}
		p.refreshCast(context.Background())
		p.change(func(s *panelState) { s.cast.busy = false })
	}()
}

func (p *voicePanel) castBadge(c *ui.Context, s castStatus) {
	title := "投屏"
	switch {
	case s.busy:
		title = "切换中"
	case s.airplay && s.dlna:
		title = "投屏已开启"
	case s.enabled:
		title = "投屏部分可用"
	}
	if s.known && panelButton(c, "cast", title, "投屏：ThinkSmart AirPlay / ThinkSmart DLNA", "cast", 156, 44, s.airplay && s.dlna, true) && !s.busy {
		p.toggleCast(!s.enabled)
	}
}
