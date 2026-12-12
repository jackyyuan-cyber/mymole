package whitelist

import "unicode/utf8"

// matchShellGlob matches name against a shell-style glob pattern where '*' matches any
// sequence of runes including path separators, '?' matches any single rune, and '[...]'
// matches character classes (supporting leading '!' or '^' negation and 'a-z' ranges).
func matchShellGlob(pattern, name string) bool {
	p := []rune(pattern)
	s := []rune(name)
	return matchRunes(p, s)
}

func matchRunes(p, s []rune) bool {
	pi, si := 0, 0
	starP, starS := -1, -1

	for si < len(s) {
		if pi < len(p) && p[pi] == '*' {
			starP = pi
			starS = si
			pi++
			continue
		}
		if pi < len(p) && p[pi] == '?' {
			pi++
			si++
			continue
		}
		if pi < len(p) && p[pi] == '[' {
			if nextP, matched, ok := matchBracket(p, pi, s[si]); ok {
				if matched {
					pi = nextP
					si++
					continue
				}
			} else if p[pi] == s[si] {
				// Unclosed '[' treated literally.
				pi++
				si++
				continue
			}
		} else if pi < len(p) && p[pi] == s[si] {
			pi++
			si++
			continue
		}
		if starP >= 0 {
			pi = starP + 1
			starS++
			si = starS
			continue
		}
		return false
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func matchBracket(p []rune, start int, ch rune) (nextIdx int, matched bool, ok bool) {
	i := start + 1
	if i >= len(p) {
		return 0, false, false
	}
	negate := false
	if p[i] == '!' || p[i] == '^' {
		negate = true
		i++
	}
	found := false
	first := true
	for i < len(p) {
		if p[i] == ']' && !first {
			if negate {
				return i + 1, !found, true
			}
			return i + 1, found, true
		}
		first = false
		lo := p[i]
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			hi := p[i+2]
			if ch >= lo && ch <= hi {
				found = true
			}
			i += 3
			continue
		}
		if ch == lo {
			found = true
		}
		i++
	}
	_ = utf8.RuneError
	return 0, false, false
}
