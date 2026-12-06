package search

import (
	"bytes"
	"cmp"
	"html"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"
)

// Ranking constants. client.js uses the same values; change both together.
const (
	k1            = 1.2
	b             = 0.75
	titleWeight   = 5
	headingWeight = 1 // on top of the word's count in the body text
	prefixFactor  = 0.5
	minPrefix     = 2
	excerptWords  = 30
	excerptLead   = 5
)

type doc struct {
	url    string
	title  string
	meta   map[string]string
	text   string
	length int
}

type posting struct {
	doc, weight int
}

// Index is a built search index.
type Index struct {
	docs      []doc
	terms     map[string][]posting
	avgdl     float64
	shardSize int
}

// Build indexes pages. A page that fails to parse, or that has no
// data-pagefind-body while another page has one, is left out.
func Build(pages []Page, opts ...Option) *Index {
	cfg := config{shardSize: defaultShardSize}
	for _, o := range opts {
		o(&cfg)
	}
	type parsed struct {
		page Page
		node *nethtml.Node
		body bool
	}
	var ps []parsed
	onlyBody := false
	seen := map[string]bool{}
	for _, p := range pages {
		if !cfg.wants(p.Path) {
			continue
		}
		if p.URL == "" {
			p.URL = p.Path
		}
		if seen[p.URL] {
			continue
		}
		n, err := nethtml.Parse(bytes.NewReader(p.HTML))
		if err != nil {
			continue
		}
		seen[p.URL] = true
		hb := hasBodyAttr(n)
		onlyBody = onlyBody || hb
		ps = append(ps, parsed{p, n, hb})
	}
	slices.SortFunc(ps, func(x, y parsed) int { return strings.Compare(x.page.URL, y.page.URL) })

	ix := &Index{terms: map[string][]posting{}, shardSize: cfg.shardSize}
	total := 0
	for _, x := range ps {
		if onlyBody && !x.body {
			continue
		}
		e := extract(x.node, onlyBody)
		weights := map[string]int{}
		words := tokenize(e.text)
		for _, t := range words {
			weights[t]++
		}
		for _, t := range tokenize(e.headings) {
			weights[t] += headingWeight
		}
		titleWords := tokenize(e.title)
		for _, t := range titleWords {
			weights[t] += titleWeight
		}
		for _, k := range sortedKeys(e.meta) {
			if k != "image" {
				for _, t := range tokenize(e.meta[k]) {
					weights[t]++
				}
			}
		}
		id := len(ix.docs)
		length := len(words) + len(titleWords)
		ix.docs = append(ix.docs, doc{url: x.page.URL, title: e.title, meta: e.meta, text: e.text, length: length})
		total += length
		for _, t := range sortedKeys(weights) {
			ix.terms[t] = append(ix.terms[t], posting{doc: id, weight: weights[t]})
		}
	}
	if len(ix.docs) > 0 {
		ix.avgdl = float64(total) / float64(len(ix.docs))
	}
	return ix
}

// Len returns the number of indexed pages.
func (ix *Index) Len() int { return len(ix.docs) }

// Result is one search hit.
type Result struct {
	URL   string
	Title string
	Meta  map[string]string
	// Excerpt is HTML: the page text around the best match, escaped, with
	// matching words in <mark>.
	Excerpt string
	Score   float64
}

// Search ranks the pages that match every word of query, best first, as the
// browser client does. limit <= 0 returns every match.
func (ix *Index) Search(query string, limit int) []Result {
	q := uniqueTokens(query)
	if len(q) == 0 || len(ix.docs) == 0 {
		return nil
	}
	n := float64(len(ix.docs))
	idf := func(ps []posting) float64 {
		df := float64(len(ps))
		return math.Log(1 + (n-df+0.5)/(df+0.5))
	}
	scores := map[int]float64{}
	hits := map[int]int{}
	for _, t := range q {
		// A rare compound (quiverpg) must not outrank the word itself
		// (quiver), so no matched term counts as rarer than the exact term,
		// or than the commonest prefix match when there is none.
		capIDF := math.Inf(1)
		if ps, ok := ix.terms[t]; ok {
			capIDF = idf(ps)
		} else {
			for term, ps := range ix.terms {
				if matchFactor(term, t) > 0 {
					capIDF = min(capIDF, idf(ps))
				}
			}
		}
		best := map[int]float64{}
		for term, ps := range ix.terms {
			f := matchFactor(term, t)
			if f == 0 {
				continue
			}
			w0 := f * min(idf(ps), capIDF)
			for _, p := range ps {
				w := float64(p.weight)
				norm := k1 * (1 - b + b*float64(ix.docs[p.doc].length)/ix.avgdl)
				if s := w0 * w * (k1 + 1) / (w + norm); s > best[p.doc] {
					best[p.doc] = s
				}
			}
		}
		for d, s := range best {
			dc := ix.docs[d]
			boost := bestFactor(tokenize(dc.title), t) + bestFactor(tokenize(slug(dc.url)), t)
			scores[d] += s + boost*capIDF*(k1+1)
			hits[d]++
		}
	}
	var out []Result
	for d, s := range scores {
		if hits[d] < len(q) {
			continue
		}
		dc := ix.docs[d]
		out = append(out, Result{URL: dc.url, Title: dc.title, Meta: dc.meta, Score: s})
	}
	slices.SortFunc(out, func(x, y Result) int {
		return cmp.Or(cmp.Compare(y.Score, x.Score), strings.Compare(x.URL, y.URL))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	byURL := map[string]string{}
	for _, dc := range ix.docs {
		byURL[dc.url] = dc.text
	}
	for i := range out {
		out[i].Excerpt = excerpt(byURL[out[i].URL], q)
	}
	return out
}

func matchFactor(term, q string) float64 {
	switch {
	case term == q:
		return 1
	case utf8.RuneCountInString(q) >= minPrefix && strings.HasPrefix(term, q):
		return prefixFactor
	}
	return 0
}

func bestFactor(words []string, q string) float64 {
	f := 0.0
	for _, w := range words {
		f = max(f, matchFactor(w, q))
	}
	return f
}

// slug returns the last segment of a URL path.
func slug(u string) string {
	u = strings.TrimRight(u, "/")
	return u[strings.LastIndexByte(u, '/')+1:]
}

// excerpt picks the window of excerptWords words with the most distinct
// query words, then the most matches, starting a few words before a match.
func excerpt(text string, q []string) string {
	spans := wordSpans(text)
	if len(spans) == 0 {
		return ""
	}
	hit := make([]int, len(spans))
	for i, sp := range spans {
		w := strings.ToLower(text[sp[0]:sp[1]])
		for j, t := range q {
			if matchFactor(w, t) > 0 {
				hit[i] = j + 1
				break
			}
		}
	}
	start, bestScore := 0, -1
	for i, h := range hit {
		if h == 0 {
			continue
		}
		s := max(0, i-excerptLead)
		distinct := map[int]bool{}
		count := 0
		for _, hh := range hit[s:min(s+excerptWords, len(hit))] {
			if hh != 0 {
				distinct[hh] = true
				count++
			}
		}
		if score := len(distinct)*1000 + count; score > bestScore {
			start, bestScore = s, score
		}
	}
	end := min(start+excerptWords, len(spans))

	var sb strings.Builder
	if start > 0 {
		sb.WriteString("… ")
	}
	for i := start; i < end; i++ {
		if i > start {
			sb.WriteString(html.EscapeString(text[spans[i-1][1]:spans[i][0]]))
		}
		word := html.EscapeString(text[spans[i][0]:spans[i][1]])
		if hit[i] != 0 {
			word = "<mark>" + word + "</mark>"
		}
		sb.WriteString(word)
	}
	if end < len(spans) {
		sb.WriteString(" …")
	}
	return sb.String()
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// wordSpans returns the byte ranges of the words of s: runs of letters and
// digits, as the client's /[\p{L}\p{N}]+/gu finds them.
func wordSpans(s string) [][2]int {
	var out [][2]int
	start := -1
	for i, r := range s {
		switch {
		case isWordRune(r) && start < 0:
			start = i
		case !isWordRune(r) && start >= 0:
			out = append(out, [2]int{start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(s)})
	}
	return out
}

func tokenize(s string) []string {
	spans := wordSpans(s)
	out := make([]string, len(spans))
	for i, sp := range spans {
		out[i] = strings.ToLower(s[sp[0]:sp[1]])
	}
	return out
}

func uniqueTokens(s string) []string {
	var out []string
	for _, t := range tokenize(s) {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
