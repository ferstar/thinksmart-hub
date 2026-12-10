package main

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/ferstar/thinksmart-hub/internal/sensors"
)

const (
	alsConfig = 0x00
	alsData   = 0x09
)

func (p *voicePanel) setNightClock(active bool) bool {
	if err := updateScreen("night", strconv.FormatBool(active)); err != nil && active {
		// The mode only becomes visible when the backlight request can be sent.
		log.Printf("[night clock] backlight: %v", err)
		return false
	} else if err != nil {
		log.Printf("[night clock] backlight: %v", err)
	}
	p.change(func(s *panelState) { s.nightClock = active })
	return true
}

func (p *voicePanel) runNightClock(ctx context.Context) {
	var sensor *proximitySensor
	var original, value uint16
	var active bool
	var changeSince, retryAt time.Time
	closeALS := func() {
		if sensor != nil {
			if _, err := sensor.word(smbusWrite, alsConfig, original); err != nil {
				log.Printf("[night clock] restore ALS configuration: %v", err)
			}
			sensor.bus.Close()
			sensor = nil
		}
	}
	defer closeALS()
	defer func() {
		if active {
			p.setNightClock(false)
		}
	}()

	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-timer.C:
			settings := currentVoiceSettings()
			off := p.screenOff.Load()
			interval := 500 * time.Millisecond
			if !settings.NightClock || off {
				interval = time.Second
			}
			timer.Reset(interval)
			p.Lock()
			state := p.state
			p.Unlock()
			idle := state.phase == "idle" && state.alarm == ""
			if !settings.NightClock || !idle || off || now.UnixNano() < p.nightHoldUntil.Load() {
				changeSince = time.Time{}
				if active {
					p.setNightClock(false)
					active = false
					log.Print("[night clock] exited")
				}
				if !settings.NightClock || off {
					closeALS()
				}
				continue
			}
			if now.Before(retryAt) {
				continue
			}
			var err error
			if sensor == nil {
				sensor, err = openProximitySensor()
				if err == nil {
					original, err = sensor.word(smbusRead, alsConfig, 0)
					if err != nil {
						sensor.bus.Close()
						sensor = nil
					} else if original&1 != 0 {
						_, err = sensor.word(smbusWrite, alsConfig, original&^1)
					}
				}
				if err == nil {
					continue // Wait for the first ambient-light integration.
				}
			} else {
				value, err = sensor.word(smbusRead, alsData, 0)
			}
			if err != nil {
				log.Printf("[night clock] ALS: %v", err)
				closeALS()
				changeSince = time.Time{}
				if active {
					p.setNightClock(false)
					active = false
				}
				retryAt = now.Add(10 * time.Second)
				continue
			}

			threshold := int(settings.NightThreshold)
			if sensors.NightLightTransition(now, int(value), threshold, active, &changeSince) && p.setNightClock(!active) {
				active = !active
				changeSince = time.Time{}
				if active {
					log.Printf("[night clock] entered (ALS %d, threshold %d)", value, threshold)
				} else {
					log.Printf("[night clock] light recovered (ALS %d)", value)
				}
			}
		}
	}
}
