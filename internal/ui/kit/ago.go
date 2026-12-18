package kit

import (
	"fmt"
	"time"
)

// Ago says how long ago something was.
func Ago(d time.Duration) string {
	some := func(n int, unit string) string { return Count(n, unit) + " ago" }
	switch h := int(d.Hours()); {
	case d < time.Minute:
		return "just now"
	case h < 1:
		return some(int(d.Minutes()), "minute")
	case h < 24:
		return some(h, "hour")
	case h < 24*60:
		return some(h/24, "day")
	default:
		return some(h/24/30, "month")
	}
}

// Count says how many there are of something.
func Count(n int, of string) string {
	if n == 1 {
		return "1 " + of
	}
	return fmt.Sprintf("%d %ss", n, of)
}
