package pages

import (
	"cmp"
	"slices"
	"strconv"
)

const (
	harborW     = 2400
	harborH     = 300
	harborTopY  = -30
	harborLeftX = 118
	harborColW  = 240
	harborBoxW  = 236
	harborBoxH  = 96
	harborTierH = 100
	harborPitch = 9
)

var harborHeights = []int{1, 2, 2, 3, 2, 3, 3, 2, 3, 2}

var harborLabels = map[[2]int]string{
	{1, 1}: "node",
	{2, 1}: "sqlite",
	{3, 1}: "postgres",
	{3, 2}: "python",
	{4, 1}: "redis",
	{8, 1}: "bun",
	{5, 2}: "your-app",
	{6, 1}: "rails",
	{9, 1}: "golang",
	{8, 2}: "deno",
	{0, 0}: "php",
	{5, 0}: "nextjs",
	{7, 0}: "django",
}

var harborCodes = map[string]string{
	"node": "NODU 104421", "sqlite": "SQLU 207734", "postgres": "PGSU 310652", "python": "PYTU 418803",
	"redis": "RDSU 520167", "bun": "BUNU 623390", "your-app": "APPU 100042", "rails": "RLSU 731248",
	"golang": "GOLU 846501", "deno": "DNOU 952276",
	"nextjs": "NXJU 118250", "php": "PHPU 224519", "django": "DJGU 437712",
}

var harborFront = map[[2]int]int{
	{2, 1}: 4, {5, 2}: 10, {7, 1}: 6,
}

const harborShadowPerDepth = 7

type harborCrate struct {
	X, Y  int
	Ref   string
	Code  string
	Tone  int
	Ink   bool
	Depth int
}

var harborBoxes = buildHarborBoxes()

func buildHarborBoxes() []harborCrate {
	var flush, front []harborCrate
	for col, height := range harborHeights {
		for tier := range height {
			crate := makeHarborCrate(col, tier)
			if crate.Depth == 0 {
				flush = append(flush, crate)
			} else {
				front = append(front, crate)
			}
		}
	}
	slices.SortStableFunc(front, func(a, b harborCrate) int {
		return cmp.Compare(a.Depth, b.Depth)
	})
	return append(flush, front...)
}

func makeHarborCrate(col, tier int) harborCrate {
	at := [2]int{col, tier}
	x := col * harborColW
	if tier%2 == 1 {
		x += harborColW / 2
	}
	ref := harborLabels[at]
	return harborCrate{
		X:     x,
		Y:     harborH - (tier+1)*harborTierH + (harborTierH - harborBoxH),
		Ref:   ref,
		Code:  harborCodes[ref],
		Tone:  (col*3 + tier*2 + col/3) % 4,
		Ink:   ref == "your-app",
		Depth: harborFront[at],
	}
}

func harborTone(tone int) (base, over string) {
	switch tone {
	case 0:
		return "moin-harbor-card", ""
	case 1:
		return "moin-harbor-muted", ""
	case 2:
		return "moin-harbor-muted", "moin-harbor-tint-9"
	}
	return "moin-harbor-card", "moin-harbor-tint-5"
}

func harborRibs(x int) []int {
	var ribs []int
	for r := x + harborPitch; r < x+harborBoxW-harborPitch*7/10; r += harborPitch {
		ribs = append(ribs, r)
	}
	return ribs
}

func harborPoints(xy ...int) string {
	s := ""
	for i := 0; i+1 < len(xy); i += 2 {
		s += harborN(xy[i]) + "," + harborN(xy[i+1]) + " "
	}
	return s
}

func harborShadow(x, y, d int) string {
	fx, fy, w, h, l := x+d, y-d, harborBoxW, harborBoxH, d*harborShadowPerDepth
	return harborPoints(fx, fy, fx+w, fy, fx+w, fy+h, fx+w-l, fy+h+l, fx-l, fy+h+l, fx-l, fy+l)
}

func harborSideLeft(x, y, d int) string {
	return harborPoints(x, y, x+d, y-d, x+d, y-d+harborBoxH, x, y+harborBoxH)
}

func harborSideBottom(x, y, d int) string {
	w, h := harborBoxW, harborBoxH
	return harborPoints(x, y+h, x+d, y+h-d, x+d+w, y+h-d, x+w, y+h)
}

func harborN(n int) string { return strconv.Itoa(n) }
