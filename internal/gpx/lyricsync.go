package gpx

import (
	"strings"
	"unicode"
)

// AlignSectionLyrics re-flows the line breaks of a song's section lyrics to match
// the human line breaks in an external plain-lyrics document (e.g. from LRCLIB),
// without disturbing chord positions. It works purely by swapping inter-word
// separators (space <-> newline) in place: words and whitespace-run lengths are
// preserved, so every LyricChord.Pos offset stays valid.
//
// It returns how many of the song's lyric words it could align to the reference;
// callers can skip applying the result when the ratio is too low to be trusted.
func AlignSectionLyrics(sections []Section, plain string) (matched, total int) {
	// 1) Our word stream across sections, each word remembering the section and
	//    the whitespace run that follows it (so we can rewrite that separator).
	type ourTok struct {
		norm   string
		secIdx int
		sep    int // index into that section's separator list, -1 if last word
	}
	// Per section: a mutable rune buffer and the separator runs within it.
	type sep struct{ start, end int }
	secRunes := make([][]rune, len(sections))
	secSeps := make([][]sep, len(sections))
	var toks []ourTok

	for si := range sections {
		if sections[si].Lyrics == nil {
			continue
		}
		r := []rune(sections[si].Lyrics.Text)
		secRunes[si] = r
		i, prevWasWord := 0, false
		for i < len(r) {
			if unicode.IsSpace(r[i]) {
				start := i
				for i < len(r) && unicode.IsSpace(r[i]) {
					i++
				}
				if prevWasWord && len(toks) > 0 && toks[len(toks)-1].secIdx == si {
					toks[len(toks)-1].sep = len(secSeps[si])
				}
				secSeps[si] = append(secSeps[si], sep{start, i})
				prevWasWord = false
				continue
			}
			start := i
			for i < len(r) && !unicode.IsSpace(r[i]) {
				i++
			}
			toks = append(toks, ourTok{norm: normWord(string(r[start:i])), secIdx: si, sep: -1})
			prevWasWord = true
		}
	}

	// 2) Reference word stream, flagging the last word of each line.
	type refTok struct {
		norm    string
		lineEnd bool
	}
	var refs []refTok
	for _, line := range strings.Split(plain, "\n") {
		words := strings.Fields(line)
		for wi, w := range words {
			n := normWord(w)
			if n == "" {
				continue
			}
			refs = append(refs, refTok{norm: n, lineEnd: wi == len(words)-1})
		}
	}

	// 3) Longest common subsequence on normalised words.
	pairs := lcsPairs(len(toks), len(refs), func(a, b int) bool {
		return toks[a].norm != "" && toks[a].norm == refs[b].norm
	})

	// Words to align = our non-empty words; matched = those an LCS pair covers.
	for _, t := range toks {
		if t.norm != "" {
			total++
		}
	}
	matched = len(pairs)
	if total == 0 || matched == 0 {
		return matched, total
	}

	// 4) Default every separator to a single space, then set newlines where a
	//    matched word ends a reference line.
	breakAfter := make([]bool, len(toks))
	for _, p := range pairs {
		if refs[p.ref].lineEnd {
			breakAfter[p.our] = true
		}
	}
	for si := range secSeps {
		for k := range secSeps[si] {
			setSeparator(secRunes[si], secSeps[si][k].start, secSeps[si][k].end, false)
		}
	}
	for ti, t := range toks {
		if breakAfter[ti] && t.sep >= 0 {
			s := secSeps[t.secIdx][t.sep]
			setSeparator(secRunes[t.secIdx], s.start, s.end, true)
		}
	}

	// 4b) Hard-wrap ceiling: where the reference gave no break (patchy match on
	//     repetitive lyrics), a line can still run very long and overflow. Force a
	//     break at the first word boundary past maxLineLen. Still only swaps a space
	//     for a newline in place, so chord Pos offsets stay valid.
	const maxLineLen = 48
	for si := range secSeps {
		lineStart := 0
		for k := range secSeps[si] {
			s := secSeps[si][k]
			if s.end > s.start && secRunes[si][s.start] == '\n' {
				lineStart = s.start + 1
				continue
			}
			if s.start-lineStart >= maxLineLen {
				setSeparator(secRunes[si], s.start, s.end, true)
				lineStart = s.start + 1
			}
		}
	}

	// 5) Write the rewritten text back (Pos offsets unchanged: same lengths).
	for si := range sections {
		if sections[si].Lyrics != nil && secRunes[si] != nil {
			sections[si].Lyrics.Text = strings.TrimRight(string(secRunes[si]), " \n")
		}
	}
	return matched, total
}

// setSeparator rewrites a whitespace run [start,end) to a newline + spaces (when
// breaking) or all spaces, keeping its length so character offsets don't move.
func setSeparator(r []rune, start, end int, brk bool) {
	for i := start; i < end; i++ {
		r[i] = ' '
	}
	if brk && end > start {
		r[start] = '\n'
	}
}

// normWord lowercases a token and strips everything but letters, digits and
// apostrophes (so "Won-derin'," matches "wonderin'").
func normWord(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(c) || unicode.IsDigit(c):
			b.WriteRune(c)
		case c == '\'' || c == '’':
			b.WriteByte('\'')
		}
	}
	return b.String()
}

// lcsPair is one aligned (our, ref) index.
type lcsPair struct{ our, ref int }

// lcsPairs returns the index pairs of a longest common subsequence between two
// sequences of lengths n and m, with eq reporting element equality.
func lcsPairs(n, m int, eq func(a, b int) bool) []lcsPair {
	if n == 0 || m == 0 {
		return nil
	}
	// dp[i][j] = LCS length of a[i:] and b[j:].
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if eq(i, j) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []lcsPair
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case eq(i, j):
			out = append(out, lcsPair{i, j})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}
