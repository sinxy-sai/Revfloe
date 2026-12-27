package vcs

import (
	"errors"
	"strings"
)

// Compare relative names on both sides. Refuse an ambiguous automatic
// alignment rather than silently placing files in the wrong directory.
func shiftSubtree(ours, base, theirs snapshot, prefix string) (snapshot, snapshot, error) {
	remove := false
	if prefix == "" {
		best, ambiguous := 0, false
		for p := range theirs {
			if _, ok := ours[p]; ok {
				best++
			}
		}
		for _, up := range []bool{false, true} {
			larger, smaller := ours, theirs
			if up {
				larger, smaller = theirs, ours
			}
			scores := map[string]int{}
			for p := range larger {
				for i, b := range p {
					if b == '/' {
						if _, ok := smaller[p[i+1:]]; ok {
							scores[p[:i]]++
						}
					}
				}
			}
			for _, key := range keys(scores) {
				if scores[key] > best {
					prefix, remove, best, ambiguous = key, up, scores[key], false
				} else if scores[key] == best && prefix != "" {
					ambiguous = true
				}
			}
		}
		if ambiguous {
			return nil, nil, errors.New("ambiguous subtree, specify -Xsubtree=<path>")
		}
		if prefix == "" {
			return base, theirs, nil
		}
	} else {
		for name := range theirs {
			if strings.HasPrefix(name, prefix+"/") {
				remove = true
				break
			}
		}
	}
	shift := func(s snapshot) snapshot {
		out := snapshot{}
		for p, v := range s {
			if remove {
				if rest, ok := strings.CutPrefix(p, prefix+"/"); ok {
					out[rest] = v
				}
			} else {
				out[prefix+"/"+p] = v
			}
		}
		return out
	}
	return shift(base), shift(theirs), nil
}
