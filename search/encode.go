package search

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"unicode/utf8"
)

// formatVersion is the index layout version; client.js checks it.
const formatVersion = 1

const (
	jsonType = "application/json"
	jsType   = "text/javascript; charset=utf-8"
)

// jsonDoc is one page in index.json. X holds the page text in a single-file
// index; in a sharded index the text is in chunk C instead.
type jsonDoc struct {
	U string            `json:"u"`
	T string            `json:"t"`
	M map[string]string `json:"m,omitempty"`
	L int               `json:"l"`
	X *string           `json:"x,omitempty"`
	C int               `json:"c,omitempty"`
}

type jsonIndex struct {
	V     int              `json:"v"`
	A     float64          `json:"a"`
	D     []jsonDoc        `json:"d"`
	T     map[string][]int `json:"t,omitempty"`
	S     []string         `json:"s,omitempty"`
	Texts int              `json:"x,omitempty"`
}

// Files returns the client and the index: _search/index.json alone, or, when
// that would exceed ShardSize, an index.json of page entries plus term files
// t-<hex code point of the first letter>.json and page-text chunks
// x-<n>.json.
func (ix *Index) Files() ([]File, error) {
	files := []File{{Path: "_search/client.js", ContentType: jsType, Data: Client()}}
	single := ix.jsonIndex()
	data, err := encode(single)
	if err != nil {
		return nil, err
	}
	if ix.shardSize <= 0 || len(data) <= ix.shardSize {
		return append(files, File{Path: "_search/index.json", ContentType: jsonType, Data: data}), nil
	}

	shards := map[string]map[string][]int{}
	for term, ps := range single.T {
		r, _ := utf8.DecodeRuneInString(term)
		key := strconv.FormatInt(int64(r), 16)
		if shards[key] == nil {
			shards[key] = map[string][]int{}
		}
		shards[key][term] = ps
	}
	var chunks []map[string]string
	size := 0
	for i := range single.D {
		d := &single.D[i]
		if len(chunks) == 0 || (size > 0 && size+len(*d.X) > ix.shardSize) {
			chunks = append(chunks, map[string]string{})
			size = 0
		}
		chunks[len(chunks)-1][strconv.Itoa(i)] = *d.X
		size += len(*d.X)
		d.X, d.C = nil, len(chunks)-1
	}
	sharded := jsonIndex{V: formatVersion, A: single.A, D: single.D, S: sortedKeys(shards), Texts: len(chunks)}
	if data, err = encode(sharded); err != nil {
		return nil, err
	}
	files = append(files, File{Path: "_search/index.json", ContentType: jsonType, Data: data})
	for _, key := range sharded.S {
		if data, err = encode(shards[key]); err != nil {
			return nil, err
		}
		files = append(files, File{Path: "_search/t-" + key + ".json", ContentType: jsonType, Data: data})
	}
	for i, c := range chunks {
		if data, err = encode(c); err != nil {
			return nil, err
		}
		files = append(files, File{Path: fmt.Sprintf("_search/x-%d.json", i), ContentType: jsonType, Data: data})
	}
	return files, nil
}

func (ix *Index) jsonIndex() jsonIndex {
	out := jsonIndex{V: formatVersion, A: ix.avgdl, D: make([]jsonDoc, len(ix.docs)), T: map[string][]int{}}
	for i, d := range ix.docs {
		text := d.text
		m := d.meta
		if len(m) == 0 {
			m = nil
		}
		out.D[i] = jsonDoc{U: d.url, T: d.title, M: m, L: d.length, X: &text}
	}
	for term, ps := range ix.terms {
		flat := make([]int, 0, 2*len(ps))
		for _, p := range ps {
			flat = append(flat, p.doc, p.weight)
		}
		out.T[term] = flat
	}
	return out
}

// encode writes compact JSON without HTML escaping; the files are fetched,
// never inlined into a page.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
