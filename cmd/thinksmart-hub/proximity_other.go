//go:build !linux

package main

import "context"

func runProximityWake(context.Context) {}

func backlightPoweredDown() bool { return false }

func (p *voicePanel) runNightClock(context.Context) {}
