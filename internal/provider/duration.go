package provider

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const durationForms = `use whole numbers with the units s, m, h, d and w, such as "30d", "12h" or "7d 12h"`

var durationUnits = []struct {
	name    string
	seconds int64
}{
	{"w", 7 * 24 * 3600},
	{"d", 24 * 3600},
	{"h", 3600},
	{"m", 60},
	{"s", 1},
}

// parseRetention reads the CLI's retention form, minus the months and years,
// whose length differs between tools.
func parseRetention(s string) (time.Duration, error) {
	rest := strings.TrimSpace(s)
	if rest == "" {
		return 0, fmt.Errorf("%q is not a duration: %s", s, durationForms)
	}
	var total int64
	for rest != "" {
		digits := 0
		for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
			digits++
		}
		if digits == 0 {
			return 0, fmt.Errorf("%q is not a duration: %s", s, durationForms)
		}
		n, err := strconv.ParseInt(rest[:digits], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is too long: the longest is about 292 years", s)
		}
		rest = rest[digits:]
		unitLen := 0
		for unitLen < len(rest) && rest[unitLen] != ' ' && (rest[unitLen] < '0' || rest[unitLen] > '9') {
			unitLen++
		}
		unit := rest[:unitLen]
		rest = strings.TrimLeft(rest[unitLen:], " ")
		seconds := int64(0)
		for _, u := range durationUnits {
			if u.name == unit {
				seconds = u.seconds
			}
		}
		if seconds == 0 {
			return 0, fmt.Errorf("%q is not a duration: %s", s, durationForms)
		}
		if n > (math.MaxInt64/int64(time.Second)-total)/seconds {
			return 0, fmt.Errorf("%q is too long: the longest is about 292 years", s)
		}
		total += n * seconds
	}
	if total < 1 {
		return 0, fmt.Errorf("%q is under a second: %s", s, durationForms)
	}
	return time.Duration(total) * time.Second, nil
}

// formatRetention writes a stored retention in days, hours, minutes and seconds.
func formatRetention(d time.Duration) string {
	if d%time.Second != 0 {
		return d.String()
	}
	remaining := int64(d / time.Second)
	var parts []string
	for _, u := range durationUnits[1:] {
		if n := remaining / u.seconds; n > 0 {
			parts = append(parts, strconv.FormatInt(n, 10)+u.name)
			remaining -= n * u.seconds
		}
	}
	if len(parts) == 0 {
		return "0s"
	}
	return strings.Join(parts, " ")
}
