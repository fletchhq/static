package content

import (
	"sort"
	"strconv"
	"strings"
)

// slugger gives github-slugger's slugs: lowercase, strip the code points its
// regex strips, spaces to hyphens, and -1, -2 suffixes for repeats within
// one document.
type slugger struct{ seen map[string]int }

func newSlugger() *slugger { return &slugger{seen: map[string]int{}} }

func (s *slugger) slug(text string) string {
	base := slugify(text)
	out := base
	for {
		if _, dup := s.seen[out]; !dup {
			break
		}
		s.seen[base]++
		out = base + "-" + strconv.Itoa(s.seen[base])
	}
	s.seen[out] = 0
	return out
}

func slugify(text string) string {
	var b strings.Builder
	for _, r := range jsLower(text) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case stripped(r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// jsLower is String.prototype.toLowerCase for the case where it differs
// from strings.ToLower in a way a heading can hit: İ becomes i plus a
// combining dot.
func jsLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "İ", "i̇"))
}

func stripped(r rune) bool {
	i := sort.Search(len(sluggerStrip), func(i int) bool { return sluggerStrip[i][1] >= r })
	return i < len(sluggerStrip) && sluggerStrip[i][0] <= r
}
