package content

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// Option configures a collection.
type Option func(*config)

// Highlighter turns fenced code into highlighted HTML. The content/highlight
// module implements it with Chroma; a collection without one renders code
// escaped and unhighlighted.
type Highlighter interface {
	// Highlight returns the HTML of code's tokens, without the surrounding
	// pre and code elements, or ok false when lang is not supported.
	Highlight(lang, code string) (html string, ok bool)
	// Key identifies the highlighter's output (version, palette, options)
	// for the highlight cache.
	Key() string
}

// Element names a Markdown element for class mapping. The names are the
// ones github.com/fletchhq/sight/richtext uses, so one class map styles both.
type Element string

// The elements WithClasses can style. PreCode is the code element of a code
// block and Code is inline code. TaskList, TaskItem, and TaskCheckbox are the
// ul, li, and input of a GFM task list; their classes are added to the UL,
// LI, and checkbox classes.
const (
	H1           Element = "h1"
	H2           Element = "h2"
	H3           Element = "h3"
	H4           Element = "h4"
	H5           Element = "h5"
	H6           Element = "h6"
	P            Element = "p"
	UL           Element = "ul"
	OL           Element = "ol"
	LI           Element = "li"
	Blockquote   Element = "blockquote"
	HR           Element = "hr"
	Pre          Element = "pre"
	PreCode      Element = "pre>code"
	Code         Element = "code"
	A            Element = "a"
	Img          Element = "img"
	Table        Element = "table"
	THead        Element = "thead"
	TBody        Element = "tbody"
	TR           Element = "tr"
	TH           Element = "th"
	TD           Element = "td"
	Strong       Element = "strong"
	Em           Element = "em"
	Del          Element = "del"
	U            Element = "u"
	TaskList     Element = "ul.task"
	TaskItem     Element = "li.task"
	TaskCheckbox Element = "input.task"
)

type config struct {
	checks        []func(any) error
	gitDates      bool
	dates         map[string]time.Time
	includeDrafts bool
	highlighter   Highlighter
	classes       map[Element]string
	resolveLink   func(fromID, relPath string) (string, error)
	components    map[string]ComponentDef
	untrusted     bool
	cacheDir      string
}

func newConfig(opts []Option) *config {
	c := &config{includeDrafts: os.Getenv("FLETCH_DEV") == "1", components: map[string]ComponentDef{}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// hash identifies everything that changes compiled output, for the cache.
func (c *config) hash() string {
	h := sha256.New()
	if c.highlighter != nil {
		fmt.Fprintf(h, "hl=%s\n", c.highlighter.Key())
	}
	keys := make([]string, 0, len(c.classes))
	for k := range c.classes {
		keys = append(keys, string(k))
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "class %s=%s\n", k, c.classes[Element(k)])
	}
	fmt.Fprintf(h, "untrusted=%t\n", c.untrusted)
	return hex.EncodeToString(h.Sum(nil))
}

// Check runs fn after every load and reload. An error fails the load like
// a bad file does, so New fails at boot and a bad reload keeps the last good
// snapshot.
func Check[T any](fn func(*Collection[T]) error) Option {
	return func(c *config) {
		c.checks = append(c.checks, func(v any) error {
			col, ok := v.(*Collection[T])
			if !ok {
				return fmt.Errorf("content: Check for %T used on %T", (*Collection[T])(nil), v)
			}
			return fn(col)
		})
	}
}

// GitDates sets Entry.Updated from the last commit of each file when the
// frontmatter has no updated date. It runs one git log over the collection
// directory; without git or a repository, dates stay zero.
func GitDates() Option { return func(c *config) { c.gitDates = true } }

// IncludeDrafts sets whether entries with draft: true load. The default is
// true when FLETCH_DEV=1 and false otherwise.
func IncludeDrafts(on bool) Option { return func(c *config) { c.includeDrafts = on } }

// WithHighlighter highlights fenced code with h.
func WithHighlighter(h Highlighter) Option { return func(c *config) { c.highlighter = h } }

// WithClasses adds classes to rendered elements. Output is classless
// without it. Class values are space-separated tokens.
func WithClasses(m map[Element]string) Option {
	return func(c *config) {
		c.classes = map[Element]string{}
		for k, v := range m {
			c.classes[k] = strings.Join(strings.Fields(v), " ")
		}
	}
}

// WithLinkResolver turns relative links to other entries' Markdown files,
// such as ../data/nock.md#schema, into URLs. fn gets the ID of the linking
// entry and the link as written; LinkTarget gives the target ID. A link to a
// file that is not in the collection is a load error whether or not a
// resolver is set; without one, the href is left as written.
func WithLinkResolver(fn func(fromID, relPath string) (string, error)) Option {
	return func(c *config) { c.resolveLink = fn }
}

// Components registers the components Markdown bodies may use.
func Components(defs ...ComponentDef) Option {
	return func(c *config) {
		for _, d := range defs {
			c.components[d.name] = d
		}
	}
}

// Untrusted renders raw HTML in Markdown as an omitted-HTML comment, for
// collections that take outside input. Registered components still work.
func Untrusted() Option { return func(c *config) { c.untrusted = true } }

// WithCacheDir caches highlighted code in dir, keyed by each file's hash and
// the renderer configuration. Apps use .fletch/cache/static.
func WithCacheDir(dir string) Option { return func(c *config) { c.cacheDir = dir } }
