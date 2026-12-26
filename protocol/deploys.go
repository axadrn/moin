package protocol

import (
	"cmp"
	"slices"
)

const keepDeploys = 5

type Deploy struct {
	Number int
	Build  bool
}

func KeptDeploys(deploys []Deploy, current int) map[int]bool {
	sorted := slices.Clone(deploys)
	slices.SortFunc(sorted, func(a, b Deploy) int { return cmp.Compare(b.Number, a.Number) })
	kept := map[int]bool{}
	if current > 0 {
		kept[current] = true
	}
	builds := 0
	for _, deploy := range sorted {
		if builds == keepDeploys {
			break
		}
		kept[deploy.Number] = true
		if deploy.Build {
			builds++
		}
	}
	return kept
}
