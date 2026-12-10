package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	proximityDevice       = "/dev/i2c-0"
	proximityAddress      = 0x51
	proximityConfig       = 0x03
	proximityLED          = 0x04
	proximityData         = 0x08
	proximityID           = 0x0e
	proximityShutdown     = 1 << 0
	proximityPollInterval = 500 * time.Millisecond
	proximityCooldown     = 10 * time.Second

	i2cSlave      = 0x0703
	i2cSMBus      = 0x0720
	smbusWrite    = 0
	smbusRead     = 1
	smbusWordData = 3
)

// This matches Linux's i2c_smbus_ioctl_data. For a word operation the kernel
// copies only the uint16 member of i2c_smbus_data.
type smbusRequest struct {
	direction uint8
	command   uint8
	size      uint32
	data      *uint16
}

type proximitySensor struct {
	bus    *os.File
	config uint16
}

func (s *proximitySensor) word(direction, register uint8, value uint16) (uint16, error) {
	req := smbusRequest{direction, register, smbusWordData, &value}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, s.bus.Fd(), i2cSMBus, uintptr(unsafe.Pointer(&req)))
	if errno != 0 {
		return 0, fmt.Errorf("VCNL4200 register %#02x: %w", register, errno)
	}
	return value, nil
}

func openProximitySensor() (*proximitySensor, error) {
	bus, err := os.OpenFile(proximityDevice, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	s := &proximitySensor{bus: bus}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, bus.Fd(), i2cSlave, proximityAddress); errno != 0 {
		bus.Close()
		return nil, errno
	}
	id, err := s.word(smbusRead, proximityID, 0)
	if err == nil && id&0xff != 0x58 {
		err = fmt.Errorf("unexpected VCNL4200 device ID %#04x", id)
	}
	if err == nil {
		s.config, err = s.word(smbusRead, proximityConfig, 0)
	}
	if err != nil {
		bus.Close()
		return nil, err
	}
	return s, nil
}

func (s *proximitySensor) enable() error {
	// Match the board's existing 200 mA LED and 9T/1:1280 integration setup.
	if _, err := s.word(smbusWrite, proximityLED, 0x0700); err != nil {
		return err
	}
	s.config = s.config&0xff00 | 0xca
	_, err := s.word(smbusWrite, proximityConfig, s.config)
	return err
}

func (s *proximitySensor) close() {
	if _, err := s.word(smbusWrite, proximityConfig, s.config|proximityShutdown); err != nil {
		log.Printf("[proximity] shut down: %v", err)
	}
	s.bus.Close()
}

func backlightPoweredDown() bool {
	value, err := os.ReadFile("/sys/class/backlight/backlight/bl_power")
	return err == nil && strings.TrimSpace(string(value)) == "4"
}

func runProximityWake(ctx context.Context) {
	var sensor *proximitySensor
	var lastWake, retryAt time.Time
	defer func() {
		if sensor != nil {
			sensor.close()
		}
	}()
	// Non-ThinkSmart hosts have no matching sensor. Avoid polling there.
	if _, err := os.Stat(proximityDevice); os.IsNotExist(err) {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		settings := currentVoiceSettings()
		interval := proximityPollInterval
		if !settings.ProximityWake {
			interval = time.Second
		}
		timer.Reset(interval)
		if !settings.ProximityWake || !panel.screenOff.Load() {
			if sensor != nil {
				sensor.close()
				sensor = nil
			}
			continue
		}
		now := time.Now()
		if now.Before(retryAt) {
			continue
		}
		if sensor == nil {
			var err error
			sensor, err = openProximitySensor()
			if err == nil {
				err = sensor.enable()
				if err != nil {
					sensor.close()
					sensor = nil
				}
			}
			if err != nil {
				log.Printf("[proximity] enable: %v", err)
				retryAt = now.Add(proximityCooldown)
			}
			continue // Give the sensor one poll interval to collect the first sample.
		}
		if now.Sub(lastWake) < proximityCooldown {
			continue
		}
		value, err := sensor.word(smbusRead, proximityData, 0)
		if err != nil {
			log.Printf("[proximity] read: %v", err)
			sensor.close()
			sensor = nil
			retryAt = now.Add(proximityCooldown)
			continue
		}
		settings = currentVoiceSettings()
		if value <= settings.ProximityThreshold || !settings.ProximityWake || !backlightPoweredDown() {
			continue
		}
		lastWake = now
		if err := updateScreen("on", ""); err != nil {
			log.Printf("[proximity] wake: %v", err)
		} else {
			log.Printf("[proximity] wake requested (%d > %d)", value, settings.ProximityThreshold)
		}
	}
}
