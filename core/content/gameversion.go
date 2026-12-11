package content

import (
	"cmp"
	"slices"
	"strings"
)

// newestFirst returns a sorted copy of game versions, newest first.
func newestFirst(versions []string) []string {
	if len(versions) == 0 {
		return nil
	}
	out := slices.Clone(versions)
	slices.SortStableFunc(out, func(a, b string) int { return compareGameVersions(b, a) })
	return out
}

// compareGameVersions orders game versions naturally: numbers by value
// ("1.21.10" after "1.21.9"), and a pre-release ("26.2-rc-1", "1.21-pre1")
// before its release. Old-style snapshots ("24w14a") are not placed among
// releases; they are rare in the lists sources give.
func compareGameVersions(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isDigit(a[i]) && isDigit(b[j]) {
			si, sj := i, j
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na, nb := strings.TrimLeft(a[si:i], "0"), strings.TrimLeft(b[sj:j], "0")
			if c := cmp.Or(cmp.Compare(len(na), len(nb)), strings.Compare(na, nb)); c != 0 {
				return c
			}
			continue
		}
		if a[i] != b[j] {
			return cmp.Compare(a[i], b[j])
		}
		i, j = i+1, j+1
	}
	switch {
	case i == len(a) && j == len(b):
		return 0
	case i == len(a): // b goes on: "1.21" < "1.21.1", but "26.2" > "26.2-rc-1"
		if b[j] == '.' {
			return -1
		}
		return 1
	default:
		if a[i] == '.' {
			return 1
		}
		return -1
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
