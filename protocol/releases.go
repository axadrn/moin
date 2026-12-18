package protocol

import (
	"cmp"
	"slices"
)

const KeepReleases = 5

type Release struct {
	Number int
	Build  bool
}

func KeptReleases(releases []Release, current int) map[int]bool {
	sorted := slices.Clone(releases)
	slices.SortFunc(sorted, func(a, b Release) int { return cmp.Compare(b.Number, a.Number) })
	kept := map[int]bool{}
	if current > 0 {
		kept[current] = true
	}
	builds := 0
	for _, release := range sorted {
		if builds == KeepReleases {
			break
		}
		kept[release.Number] = true
		if release.Build {
			builds++
		}
	}
	return kept
}
