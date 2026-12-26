package components

import "strconv"

func barWidth(share int64) string {
	return strconv.FormatInt(max(0, min(100, share)), 10) + "%"
}
