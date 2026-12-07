package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const speakerHelper = "/usr/local/libexec/dim-bt-helper.py"

type speakerStatus struct {
	Name, Phone        string
	Available, Powered bool
	Seconds            int
}

type speakerDevice struct {
	Address, Name        string
	Connected, Streaming bool
	AudioSource          bool `json:"audio_source"`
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
	s.Lock()
	defer s.Unlock()
	if s.input == nil {
		return errors.New("Bluetooth pairing helper unavailable")
	}
	seconds := 0
	if open {
		seconds = 180
	}
	return json.NewEncoder(s.input).Encode(map[string]any{"cmd": "window", "seconds": seconds})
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
	var route string
	var stopRoute context.CancelFunc
	var routeDone <-chan error
	defer func() {
		if stopRoute != nil {
			stopRoute()
		}
	}()
	ticker := time.NewTicker(700 * time.Millisecond)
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
			p.change(func(state *panelState) { state.speaker = status })
		case err := <-routeDone:
			if err != nil && ctx.Err() == nil {
				log.Printf("[bt-speaker] route ended: %v", err)
			}
			if stopRoute != nil {
				stopRoute()
			}
			stopRoute, routeDone, route = nil, nil, ""
		case <-ticker.C:
			address := ""
			for _, device := range current.Devices {
				if device.Connected && device.Streaming {
					address = device.Address
					break
				}
			}
			if address == "" {
				if stopRoute != nil {
					stopRoute()
					stopRoute, routeDone, route = nil, nil, ""
				}
				continue
			}
			source := phoneSource(ctx, address)
			if source == route {
				continue
			}
			if stopRoute != nil {
				stopRoute()
				stopRoute, routeDone, route = nil, nil, ""
			}
			if source != "" {
				routeCtx, cancel := context.WithCancel(ctx)
				stopRoute = cancel
				done := make(chan error, 1)
				routeDone, route = done, source
				go func() { done <- routePhoneAudio(routeCtx, source) }()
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

func routePhoneAudio(ctx context.Context, source string) error {
	log.Printf("[bt-speaker] routing %s to %s", source, sink())
	command := exec.CommandContext(ctx, "pw-loopback", "--name", "dim-bt-speaker", "--latency", "40", "--capture", source, "--playback", sink(),
		"--capture-props", "{ node.dont-reconnect = true node.dont-move = true }",
		"--playback-props", "{ node.dont-reconnect = true node.dont-move = true }")
	command.Stderr = os.Stderr
	return command.Run()
}
