package sensors

import "time"

// Acceleration holds raw bma253 readings for X, Y, and Z.
type Acceleration [3]int

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func orientation(a Acceleration) (int, bool) {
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

// MotionFilter debounces orientation and detects double knocks.
type MotionFilter struct {
	pose, candidate                int
	candidateSince                 time.Time
	previous                       Acceleration
	haveSample, quiet              bool
	stableSince, impulse, cooldown time.Time
}

// Sample returns the current rotation in degrees and whether a double knock completed.
func (f *MotionFilter) Sample(now time.Time, a Acceleration) (int, bool) {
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
