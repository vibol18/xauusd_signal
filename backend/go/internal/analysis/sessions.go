package analysis

import (
	"time"
)

// KillZone represents a UTC trading session window.
type KillZone struct {
	Name      string  `json:"name"`      // "asian" | "london" | "ny"
	StartHour int     `json:"startHour"` // UTC hour (0-23)
	StartMin  int     `json:"startMin"`
	EndHour   int     `json:"endHour"`   // UTC hour (0-23)
	EndMin    int     `json:"endMin"`
	Active    bool    `json:"active"`    // whether the session is currently active
	Weight    float64 `json:"weight"`    // confluence weight (0-100)
}

// KillZones is the collection of major trading session killzones.
var KillZones = []KillZone{
	{
		Name:      "asian",
		StartHour: 0,
		StartMin:  0,
		EndHour:   7,
		EndMin:    0,
		Weight:    10,
	},
	{
		Name:      "london",
		StartHour: 7,
		StartMin:  0,
		EndHour:   11,
		EndMin:    0,
		Weight:    30,
	},
	{
		Name:      "ny",
		StartHour: 12,
		StartMin:  0,
		EndHour:   17,
		EndMin:    0,
		Weight:    30,
	},
	{
		Name:      "london-close",
		StartHour: 16,
		StartMin:  0,
		EndHour:   23,
		EndMin:    0,
		Weight:    5,
	},
}

// GetCurrentKillZone returns the currently active kill zone based on the given UTC time.
// t must be a UTC time.
func GetCurrentKillZone(t time.Time) *KillZone {
	hour := t.Hour()
	min := t.Minute()

	for _, z := range KillZones {
		// Check if time is within this zone's range
		startMinutes := z.StartHour*60 + z.StartMin
		endMinutes := z.EndHour*60 + z.EndMin
		currentMinutes := hour*60 + min

		// Handle overnight sessions (e.g., London 23:00 to next day 07:00)
		// Our zones are all daytime, so no overnight handling needed for these
		if currentMinutes >= startMinutes && currentMinutes < endMinutes {
			return &z
		}
	}

	return nil // no active zone
}

// IsSessionActive checks if the given UTC time falls within any kill zone.
func IsSessionActive(t time.Time) bool {
	return GetCurrentKillZone(t) != nil
}

// SessionTimes returns the start and end timestamps (Unix seconds) for a given zone name
// on a specific date. date should be in UTC.
func SessionTimes(zoneName string, date time.Time) (startSec, endSec int64) {
	// Find the zone
	var zone *KillZone
	for _, z := range KillZones {
		if z.Name == zoneName {
			zone = &z
			break
		}
	}
	if zone == nil {
		return 0, 0
	}

	// Calculate start of day in UTC
	startOfDay := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC).Unix()

	startMinutes := zone.StartHour*60 + zone.StartMin
	endMinutes := zone.EndHour*60 + zone.EndMin

	startSec = startOfDay + int64(startMinutes)*60
	endSec = startOfDay + int64(endMinutes)*60

	return
}