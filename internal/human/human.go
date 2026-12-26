package human

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func Ago(t, now time.Time) string {
	age := now.Sub(t)
	switch {
	case age < time.Minute:
		return "just now"
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", int(age.Minutes()))
	case age < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(age.Hours()))
	case age < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(age.Hours()/24))
	}
	return Day(t)
}

func Date(t time.Time) string {
	return t.UTC().Format("Jan 2, 2006, 15:04 UTC")
}

func Day(t time.Time) string {
	return t.UTC().Format("Jan 2, 2006")
}

func Size(bytes float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	unit := 0
	for bytes >= 1024 && unit < len(units)-1 {
		bytes /= 1024
		unit++
	}
	if unit == 0 || bytes >= 10 {
		return fmt.Sprintf("%.0f %s", bytes, units[unit])
	}
	return fmt.Sprintf("%.1f %s", bytes, units[unit])
}

func DiskSize(bytes int64) string {
	if bytes <= 0 {
		return "–"
	}
	return Size(float64(bytes))
}

func UsageLevel(pct float64) int {
	switch {
	case pct >= 90:
		return 2
	case pct >= 75:
		return 1
	default:
		return 0
	}
}

func Duration(d time.Duration) string {
	d = max(0, d)
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return pair(int(d.Minutes()), "m", int(d.Seconds())%60, "s")
	case d < 48*time.Hour:
		return pair(int(d.Hours()), "h", int(d.Minutes())%60, "m")
	}
	return pair(int(d.Hours())/24, "d", int(d.Hours())%24, "h")
}

func pair(big int, bigUnit string, small int, smallUnit string) string {
	if small == 0 {
		return fmt.Sprintf("%d%s", big, bigUnit)
	}
	return fmt.Sprintf("%d%s %d%s", big, bigUnit, small, smallUnit)
}

func Every(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	var out strings.Builder
	if days := seconds / 86400; days > 0 {
		fmt.Fprintf(&out, "%dd", days)
		seconds %= 86400
	}
	if hours := seconds / 3600; hours > 0 {
		fmt.Fprintf(&out, "%dh", hours)
		seconds %= 3600
	}
	if minutes := seconds / 60; minutes > 0 {
		fmt.Fprintf(&out, "%dm", minutes)
		seconds %= 60
	}
	if seconds > 0 {
		fmt.Fprintf(&out, "%ds", seconds)
	}
	return out.String()
}

func HeartbeatSchedule(everySec, graceSec int) string {
	every := Every(everySec)
	if every == "" {
		return ""
	}
	if grace := Every(graceSec); grace != "" {
		return every + " (+" + grace + ")"
	}
	return every
}

func Percent(v float64) string {
	return fmt.Sprintf("%.1f%%", v)
}

func Uptime(v float64) string {
	return fmt.Sprintf("%.2f%%", v)
}

func Load(load1 float64, cpus int) string {
	if cpus > 0 {
		return fmt.Sprintf("%.2f / %d", load1, cpus)
	}
	return fmt.Sprintf("%.2f", load1)
}

func Usage(used, total int64, pct float64) string {
	if total <= 0 {
		return "-"
	}
	return Size(float64(used)) + " / " + Size(float64(total)) + " (" + Percent(pct) + ")"
}

func AppMem(used, limit int64, pct float64) string {
	if limit > 0 {
		return Usage(used, limit, pct)
	}
	if used > 0 {
		return Size(float64(used))
	}
	return "-"
}

func Count(n int64) string {
	digits := strconv.FormatInt(n, 10)
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func Counted[N int | int64](n N, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func Sentence(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return Period(string(unicode.ToUpper(r)) + text[size:])
}

func Period(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return text + "."
}
