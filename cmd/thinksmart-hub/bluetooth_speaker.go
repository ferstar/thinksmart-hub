package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const speakerHelper = "/usr/local/libexec/dim-bt-helper.py"
const hardwareSpeaker = "alsa_output.platform-c051000.sound-card.HiFi__Speaker__sink"
const hifiCooldown = 20 * time.Second

type speakerStatus struct {
	Name, Phone        string
	Available, Powered bool
	Seconds            int
	HiFi               bool
}

type speakerDevice struct {
	Address, Name        string
	Connected, Streaming bool
	AudioSource          bool `json:"audio_source"`
	Transport            string
	Volume               *int
}

type speakerReport struct {
	Available, Powered bool
	Window             int
	Name               string
	Devices            []speakerDevice
}

type bluetoothSpeaker struct {
	sync.Mutex
	input io.Writer
}

var btSpeaker bluetoothSpeaker

func (s *bluetoothSpeaker) window(open bool) error {
	seconds := 0
	if open {
		seconds = 180
	}
	return s.send(map[string]any{"cmd": "window", "seconds": seconds})
}

func (s *bluetoothSpeaker) send(command map[string]any) error {
	s.Lock()
	defer s.Unlock()
	if s.input == nil {
		return errors.New("Bluetooth pairing helper unavailable")
	}
	return json.NewEncoder(s.input).Encode(command)
}

func (s *bluetoothSpeaker) run(ctx context.Context, p *voicePanel) {
	for ctx.Err() == nil {
		if err := s.serve(ctx, p); err != nil && ctx.Err() == nil {
			log.Printf("[bt-speaker] %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *bluetoothSpeaker) serve(ctx context.Context, p *voicePanel) error {
	command := exec.Command("/usr/bin/python3", speakerHelper)
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-done:
		case <-ctx.Done():
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				command.Process.Kill()
			}
		}
	}()
	s.Lock()
	s.input = input
	s.Unlock()
	defer func() {
		s.Lock()
		s.input = nil
		s.Unlock()
		p.change(func(state *panelState) { state.speaker = speakerStatus{} })
	}()
	reports := make(chan speakerReport, 1)
	go func() {
		defer close(reports)
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			var event struct {
				State *speakerReport
				Error string
			}
			if json.Unmarshal(scanner.Bytes(), &event) != nil {
				continue
			}
			if event.Error != "" {
				log.Printf("[bt-speaker] %s", event.Error)
			}
			if event.State != nil {
				select {
				case reports <- *event.State:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	var current speakerReport
	var route, target string
	var activity speakerActivity
	var volumes bluetoothVolume
	var stopRoute context.CancelFunc
	var routeDone <-chan error
	defer func() {
		if stopRoute != nil {
			stopRoute()
		}
	}()
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = s.window(false)
			input.Close()
			return command.Wait()
		case report, ok := <-reports:
			if !ok {
				return command.Wait()
			}
			current = report
			status := speakerStatus{Name: report.Name, Available: report.Available, Powered: report.Powered, Seconds: report.Window}
			for _, device := range report.Devices {
				if device.Connected && (device.AudioSource || device.Streaming) && (status.Phone == "" || device.Streaming) {
					status.Phone = device.Name
				}
			}
			p.change(func(state *panelState) { status.HiFi = state.speaker.HiFi; state.speaker = status })
		case err := <-routeDone:
			if err != nil && ctx.Err() == nil {
				log.Printf("[bt-speaker] route ended: %v", err)
			}
			if stopRoute != nil {
				stopRoute()
			}
			stopRoute, routeDone, route, target = nil, nil, "", ""
		case <-ticker.C:
			device := activity.update(current.Devices, time.Now())
			p.Lock()
			state := p.state
			p.Unlock()
			s.syncVolume(ctx, p, device, &volumes, state.volume)
			hifi := activity.address != "" && state.phase == "idle" && !state.voiceAudioBusy && state.alarm == ""
			desired := sink()
			if hifi {
				desired = hardwareSpeaker
			}
			source := ""
			if device.Streaming {
				source = route
				if source == "" || !strings.HasPrefix(source, "bluez_input."+strings.ReplaceAll(device.Address, ":", "_")+".") {
					source = phoneSource(ctx, device.Address)
				}
			}
			p.change(func(state *panelState) { state.speaker.HiFi = hifi && (source != "" || !device.Streaming) })
			if source == route && (source == "" || desired == target) {
				continue
			}
			if stopRoute != nil {
				stopRoute()
				<-routeDone
				stopRoute, routeDone, route, target = nil, nil, "", ""
			}
			if source != "" {
				routeCtx, cancel := context.WithCancel(ctx)
				stopRoute = cancel
				done := make(chan error, 1)
				routeDone, route, target = done, source, desired
				go func() { done <- routePhoneAudio(routeCtx, source, desired) }()
			}
		}
	}
}

func phoneSource(ctx context.Context, address string) string {
	if !bluetoothAddress.MatchString(address) {
		return ""
	}
	query, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	list, err := exec.CommandContext(query, "pactl", "list", "short", "sources").Output()
	if err != nil {
		return ""
	}
	prefix := "bluez_input." + strings.ReplaceAll(address, ":", "_")
	for _, line := range strings.Split(string(list), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && (fields[1] == prefix || strings.HasPrefix(fields[1], prefix+".")) {
			return fields[1]
		}
	}
	return ""
}

func routePhoneAudio(ctx context.Context, source, target string) error {
	log.Printf("[bt-speaker] routing %s to %s", source, target)
	command := exec.CommandContext(ctx, "pw-loopback", "--name", "dim-bt-speaker", "--latency", "40", "--capture", source, "--playback", target,
		"--capture-props", "{ node.dont-reconnect = true node.dont-move = true }",
		"--playback-props", "{ node.dont-reconnect = true node.dont-move = true }")
	command.Stderr = os.Stderr
	return command.Run()
}

type speakerActivity struct {
	address string
	last    time.Time
}

func (a *speakerActivity) update(devices []speakerDevice, now time.Time) speakerDevice {
	var connected, previous speakerDevice
	for _, device := range devices {
		if !device.Connected {
			continue
		}
		if device.Streaming {
			a.address, a.last = device.Address, now
			return device
		}
		if device.Address == a.address {
			previous = device
		}
		if connected.Transport == "" && device.Volume != nil {
			connected = device
		}
	}
	if previous.Address != "" && now.Sub(a.last) < hifiCooldown {
		return previous
	}
	a.address = ""
	return connected
}

type bluetoothVolume struct {
	transport     string
	remote, local int
	ackUntil      time.Time
}

func (s *bluetoothSpeaker) syncVolume(ctx context.Context, p *voicePanel, device speakerDevice, volume *bluetoothVolume, local int) {
	if device.Transport == "" || device.Volume == nil || *device.Volume < 0 || *device.Volume > 127 || local < 0 {
		*volume = bluetoothVolume{}
		return
	}
	remote := *device.Volume
	if volume.transport == device.Transport && volume.local == local && time.Now().Before(volume.ackUntil) {
		volume.remote = remote
		return
	}
	if volume.transport == device.Transport && remote != volume.remote {
		percent := (remote*100 + 63) / 127
		query, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		err := exec.CommandContext(query, "wpctl", "set-volume", "-l", "1.0", "@DEFAULT_AUDIO_SINK@", fmt.Sprintf("%d%%", percent)).Run()
		cancel()
		if err == nil {
			p.refreshVolume(ctx)
			*volume = bluetoothVolume{transport: device.Transport, remote: remote, local: percent}
		}
		return
	}
	if volume.transport != device.Transport || volume.local != local {
		next := (min(local, 100)*127 + 50) / 100
		if next != remote {
			if err := s.send(map[string]any{"cmd": "volume", "transport": device.Transport, "volume": next}); err != nil {
				return
			}
		}
		*volume = bluetoothVolume{transport: device.Transport, remote: remote, local: local, ackUntil: time.Now().Add(900 * time.Millisecond)}
	}
}
