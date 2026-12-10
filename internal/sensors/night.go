package sensors

import "time"

// NightLightTransition reports when ambient light has held past the entry or exit threshold.
func NightLightTransition(now time.Time, value, threshold int, active bool, since *time.Time) bool {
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
