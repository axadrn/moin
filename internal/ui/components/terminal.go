package components

import (
	"strconv"

	"github.com/a-h/templ"
)

func terminalDelay(line int) templ.SafeCSS {
	return templ.SafeCSS("--line:" + strconv.Itoa(line))
}

func barWidth(share int64) string {
	return strconv.FormatInt(max(0, min(100, share)), 10) + "%"
}
