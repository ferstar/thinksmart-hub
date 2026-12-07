package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type acceleration [3]int

func readSysInt(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func accelerometerPath() string {
	if path := os.Getenv("DIM_ACCEL_PATH"); path != "" {
		return path
	}
	devices, _ := filepath.Glob("/sys/bus/iio/devices/iio:device*")
	for _, device := range devices {
		name, _ := os.ReadFile(filepath.Join(device, "name"))
		if strings.TrimSpace(string(name)) == "bma253" {
			return device
		}
	}
	return ""
}

func readAcceleration(path string) (acceleration, error) {
	var sample acceleration
	for index, axis := range []string{"x", "y", "z"} {
		value, err := readSysInt(filepath.Join(path, "in_accel_"+axis+"_raw"))
		if err != nil {
			return sample, err
		}
		sample[index] = value
	}
	return sample, nil
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func orientation(a acceleration) (int, bool) {
	x, y, z := absInt(a[0]), absInt(a[1]), absInt(a[2])
	if x >= 340 && x > max(y, z)+130 {
		return 0, true
	}
	if y >= 340 && y > max(x, z)+130 {
		// The sensor's Y direction is opposite the MyGo portrait rotation.
		if a[1] < 0 {
			return 90, true
		}
		return -90, true
	}
	return 0, false
}

type motionFilter struct {
	pose, candidate                int
	candidateSince                 time.Time
	previous                       acceleration
	haveSample, quiet              bool
	stableSince, impulse, cooldown time.Time
}

func (f *motionFilter) sample(now time.Time, a acceleration) (int, bool) {
	candidate, upright := orientation(a)
	if !upright || candidate != f.candidate || f.candidateSince.IsZero() {
		f.candidate, f.candidateSince = candidate, now
	}
	if upright && now.Sub(f.candidateSince) >= 750*time.Millisecond {
		f.pose = candidate
	}

	delta := 0
	for i, value := range a {
		diff := value - f.previous[i]
		delta += diff * diff
	}
	f.previous = a
	if !f.haveSample || !upright || candidate != f.pose || now.Sub(f.candidateSince) < 750*time.Millisecond {
		f.haveSample, f.quiet = true, false
		f.stableSince, f.impulse = time.Time{}, time.Time{}
		return f.pose, false
	}
	if delta < 50*50 {
		if f.stableSince.IsZero() {
			f.stableSince = now
		}
		f.quiet = true
		return f.pose, false
	}
	if delta < 125*125 {
		return f.pose, false
	}
	wasQuiet := f.quiet
	f.quiet = false
	if !wasQuiet || f.stableSince.IsZero() || now.Sub(f.stableSince) < 250*time.Millisecond || now.Before(f.cooldown) {
		return f.pose, false
	}
	gap := now.Sub(f.impulse)
	if !f.impulse.IsZero() && gap < 160*time.Millisecond {
		return f.pose, false
	}
	if !f.impulse.IsZero() && gap <= 550*time.Millisecond {
		f.impulse = time.Time{}
		f.cooldown = now.Add(2 * time.Second)
		return f.pose, true
	}
	f.impulse = now
	return f.pose, false
}

func (p *voicePanel) runMotion(ctx context.Context) {
	path := accelerometerPath()
	if path == "" {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	var filter motionFilter
	published := 0
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-timer.C:
			settings := currentVoiceSettings()
			knockEnabled := settings.KnockEnabled && p.knockAvailable(settings.KnockAction)
			switch {
			case knockEnabled:
				timer.Reset(40 * time.Millisecond)
			case settings.AutoRotate:
				timer.Reset(150 * time.Millisecond)
			default:
				timer.Reset(time.Second)
			}
			if !settings.AutoRotate && !knockEnabled {
				filter = motionFilter{}
				if published != 0 {
					published = 0
					p.change(func(s *panelState) { s.rotation = 0 })
				}
				continue
			}
			a, err := readAcceleration(path)
			if err != nil {
				filter = motionFilter{}
				continue
			}
			pose, knock := filter.sample(now, a)
			if !settings.AutoRotate {
				pose = 0
			}
			if pose != published {
				published = pose
				p.change(func(s *panelState) { s.rotation = pose })
				log.Printf("[orientation] %d degrees", pose)
			}
			if knock && knockEnabled {
				p.handleKnock(settings.KnockAction)
			}
		}
	}
}

func (p *voicePanel) knockAvailable(action string) bool {
	if action == "screen" {
		return p.screenOff.Load()
	}
	p.music.Lock()
	state := p.music.status.State
	p.music.Unlock()
	return state == "playing" || state == "paused"
}

func (p *voicePanel) refreshThermal() {
	thermal := thermalReadout()
	p.change(func(s *panelState) { s.thermal = thermal })
}

func (p *voicePanel) handleKnock(action string) {
	switch action {
	case "screen":
		if err := updateScreen("on", ""); err != nil {
			log.Printf("[knock] screen: %v", err)
			return
		}
	case "next", "toggle":
		p.music.Lock()
		state := p.music.status.State
		p.music.Unlock()
		if state != "playing" && state != "paused" {
			return
		}
		if action == "toggle" {
			action = "pause"
			if state == "paused" {
				action = "resume"
			}
		}
		p.music.send(musicRequest{Command: action})
	}
	log.Printf("[knock] %s", action)
}

func thermalReadout() string {
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	var temperatures [3]int
	var found [3]bool
	for _, zone := range zones {
		raw, _ := os.ReadFile(filepath.Join(zone, "type"))
		name := strings.TrimSpace(string(raw))
		var group int
		switch {
		case strings.HasPrefix(name, "cpu"):
			group = 0
		case strings.HasPrefix(name, "gpu"):
			group = 1
		case strings.HasPrefix(name, "pm"):
			group = 2
		default:
			continue
		}
		value, err := readSysInt(filepath.Join(zone, "temp"))
		if err == nil && (!found[group] || value > temperatures[group]) {
			temperatures[group], found[group] = value, true
		}
	}
	parts := []string{"CPU", "GPU", "PMIC"}
	for i, name := range parts {
		if found[i] {
			parts[i] = fmt.Sprintf("%s %.0f°C", name, float64(temperatures[i])/1000)
		} else {
			parts[i] = name + " —"
		}
	}
	return strings.Join(parts, "  ·  ")
}

func nightLightTransition(now time.Time, value, threshold int, active bool, since *time.Time) bool {
	wanted, delay := value <= threshold, 5*time.Second
	if active {
		wanted, delay = value >= threshold+max(2, threshold/4), 2*time.Second
	}
	if !wanted {
		*since = time.Time{}
		return false
	}
	if since.IsZero() {
		*since = now
		return false
	}
	return now.Sub(*since) >= delay
}
