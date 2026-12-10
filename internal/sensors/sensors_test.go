package sensors

import (
	"testing"
	"time"
)

func TestMotionFilter(t *testing.T) {
	var f MotionFilter
	now := time.Unix(1, 0)
	step := func(a Acceleration, delta time.Duration) (int, bool) {
		now = now.Add(delta)
		return f.Sample(now, a)
	}
	landscape, portrait := Acceleration{480, 0, 20}, Acceleration{0, 480, 20}
	step(landscape, 0)
	if angle, knock := step(portrait, 40*time.Millisecond); angle != 0 || knock {
		t.Fatal("rotated on an unconfirmed sample")
	}
	if angle, knock := step(portrait, time.Second); angle != -90 || knock {
		t.Fatal("stable portrait did not rotate")
	}
	if angle, knock := step(Acceleration{310, 320, 20}, 40*time.Millisecond); angle != -90 || knock {
		t.Fatal("diagonal movement should keep the current orientation")
	}
	reversePortrait := Acceleration{0, -480, 20}
	if angle, knock := step(reversePortrait, 40*time.Millisecond); angle != -90 || knock {
		t.Fatal("reversed portrait should still be debounced")
	}
	if angle, knock := step(reversePortrait, time.Second); angle != 90 || knock {
		t.Fatal("negative Y gravity should rotate to +90 degrees")
	}
	step(landscape, 40*time.Millisecond)
	if angle, knock := step(landscape, time.Second); angle != 0 || knock {
		t.Fatal("landscape should remain at zero degrees")
	}
	step(landscape, 300*time.Millisecond)
	peak := Acceleration{480, 0, 200}
	if _, knock := step(peak, 40*time.Millisecond); knock {
		t.Fatal("single impact should not trigger")
	}
	step(landscape, 40*time.Millisecond)
	step(landscape, 40*time.Millisecond)
	if _, knock := step(peak, 160*time.Millisecond); !knock {
		t.Fatal("second deliberate impact did not trigger")
	}
	step(landscape, 40*time.Millisecond)
	step(landscape, 40*time.Millisecond)
	if _, knock := step(peak, 240*time.Millisecond); knock {
		t.Fatal("cooldown should suppress repeated impacts")
	}
}

func TestNightLightTransition(t *testing.T) {
	t0 := time.Unix(100, 0)
	var since time.Time
	if NightLightTransition(t0, 10, 20, false, &since) || NightLightTransition(t0.Add(4*time.Second), 10, 20, false, &since) {
		t.Fatal("entered before the dark debounce")
	}
	if !NightLightTransition(t0.Add(5*time.Second), 10, 20, false, &since) {
		t.Fatal("stable darkness did not enter night mode")
	}
	since = time.Time{}
	if NightLightTransition(t0.Add(6*time.Second), 23, 20, true, &since) || !since.IsZero() {
		t.Fatal("a reading inside the hysteresis band should not start exiting")
	}
	if NightLightTransition(t0.Add(7*time.Second), 40, 20, true, &since) ||
		!NightLightTransition(t0.Add(9*time.Second), 40, 20, true, &since) {
		t.Fatal("exit must wait for two seconds of light recovery")
	}
}
