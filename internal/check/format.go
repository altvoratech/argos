package check

import (
	"fmt"
	"time"
)

// Bytes formats a size with decimal units, as disks are sold and df -H shows.
func Bytes(n uint64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	value, unit := float64(n)/1000, 0
	for value >= 999.5 && unit < 4 {
		value /= 1000
		unit++
	}
	format := "%.0f %cB"
	if value < 9.95 {
		format = "%.1f %cB"
	}
	return fmt.Sprintf(format, value, "kMGTP"[unit])
}

// Duration formats a time span without noise, such as 2m5s, 3h or 480ms.
func Duration(d time.Duration) string {
	switch {
	case d < time.Second:
		return d.Round(time.Millisecond).String()
	case d < time.Hour:
		d = d.Round(time.Second)
		if d%time.Minute == 0 && d < time.Hour {
			return fmt.Sprintf("%dm", d/time.Minute)
		}
		return d.String()
	}
	d = d.Round(time.Minute)
	if m := d % time.Hour / time.Minute; m > 0 {
		return fmt.Sprintf("%dh%dm", d/time.Hour, m)
	}
	return fmt.Sprintf("%dh", d/time.Hour)
}
