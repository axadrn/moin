package protocol

import (
	"maps"
	"testing"
)

func TestKeptDeploys(t *testing.T) {
	cases := []struct {
		name    string
		deploys []Deploy
		current int
		want    map[int]bool
	}{
		{
			name:    "empty",
			deploys: nil,
			current: 0,
			want:    map[int]bool{},
		},
		{
			name:    "fewer than five builds",
			deploys: []Deploy{{Number: 1, Build: true}, {Number: 2, Build: true}},
			current: 2,
			want:    map[int]bool{1: true, 2: true},
		},
		{
			name: "more than five builds unsorted",
			deploys: []Deploy{
				{Number: 3, Build: true},
				{Number: 7, Build: true},
				{Number: 1, Build: true},
				{Number: 5, Build: true},
				{Number: 2, Build: true},
				{Number: 6, Build: true},
				{Number: 4, Build: true},
			},
			current: 7,
			want:    map[int]bool{3: true, 4: true, 5: true, 6: true, 7: true},
		},
		{
			name: "live deploy older than five newest builds is always kept",
			deploys: []Deploy{
				{Number: 1, Build: true},
				{Number: 2, Build: true},
				{Number: 3, Build: true},
				{Number: 4, Build: true},
				{Number: 5, Build: true},
				{Number: 6, Build: true},
				{Number: 7, Build: true},
			},
			current: 1,
			want:    map[int]bool{1: true, 3: true, 4: true, 5: true, 6: true, 7: true},
		},
		{
			name: "non-build deploys kept until five builds counted",
			deploys: []Deploy{
				{Number: 1, Build: false},
				{Number: 2, Build: true},
				{Number: 3, Build: true},
				{Number: 4, Build: false},
				{Number: 5, Build: true},
				{Number: 6, Build: true},
				{Number: 7, Build: false},
				{Number: 8, Build: true},
				{Number: 9, Build: true},
				{Number: 10, Build: false},
			},
			current: 1,
			want:    map[int]bool{1: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: true, 9: true, 10: true},
		},
		{
			name: "zero current does not add zero",
			deploys: []Deploy{
				{Number: 1, Build: true},
				{Number: 2, Build: true},
			},
			current: 0,
			want:    map[int]bool{1: true, 2: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := KeptDeploys(tc.deploys, tc.current)
			if !maps.Equal(got, tc.want) {
				t.Errorf("KeptDeploys() = %v, want %v", got, tc.want)
			}
		})
	}
}
