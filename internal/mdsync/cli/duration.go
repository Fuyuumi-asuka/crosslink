package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ParseDuration accepts Go durations plus a "d" (days) unit, e.g. 30d, 30m, 1h, 10s, 1h30m.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	// Fast path for standard durations (no "d").
	if !strings.Contains(strings.ToLower(s), "d") {
		d, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q (try 30m, 1h, 30d)", s)
		}
		return d, nil
	}
	var total time.Duration
	i := 0
	for i < len(s) {
		start := i
		for i < len(s) && unicode.IsDigit(rune(s[i])) {
			i++
		}
		if i == start || i >= len(s) {
			return 0, fmt.Errorf("invalid duration %q (try 30m, 1h, 30d)", s)
		}
		n, err := strconv.Atoi(s[start:i])
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q (try 30m, 1h, 30d)", s)
		}
		unitStart := i
		for i < len(s) && unicode.IsLetter(rune(s[i])) {
			i++
		}
		unit := strings.ToLower(s[unitStart:i])
		switch unit {
		case "d", "day", "days":
			total += time.Duration(n) * 24 * time.Hour
		case "h", "hour", "hours":
			total += time.Duration(n) * time.Hour
		case "m", "min", "mins", "minute", "minutes":
			total += time.Duration(n) * time.Minute
		case "s", "sec", "secs", "second", "seconds":
			total += time.Duration(n) * time.Second
		default:
			return 0, fmt.Errorf("invalid duration unit %q in %q (try 30m, 1h, 30d)", unit, s)
		}
	}
	if total <= 0 {
		return 0, fmt.Errorf("duration must be positive, got %q", s)
	}
	return total, nil
}
