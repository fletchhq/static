// Package highlight is a content.Highlighter built on Chroma. It lexes with
// Chroma's lexers, including a Crest lexer this package registers, and
// writes tokens as spans with one class per palette role (hl-keyword,
// hl-string, ...). CSS writes the stylesheet for a Palette. It is a separate
// module so a binary that never highlights carries no Chroma.
package highlight

import (
	"runtime/debug"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/fletchhq/static/content"
)

var _ content.Highlighter = (*Highlighter)(nil)

// Highlighter highlights code with Chroma. The zero value is ready to use.
type Highlighter struct{}

// New returns a Highlighter.
func New() *Highlighter { return &Highlighter{} }

// Highlight returns code's tokens as HTML, or ok false when Chroma has no
// lexer for lang.
func (*Highlighter) Highlight(lang, code string) (string, bool) {
	l := lexers.Get(lang)
	if l == nil {
		return "", false
	}
	it, err := chroma.Coalesce(l).Tokenise(nil, code)
	if err != nil {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(code) * 2)
	toks := it.Tokens()
	if isShellLexer(l) {
		toks = shellTokens(toks)
	}
	var cur role
	for _, t := range toks {
		r := roleOf(t.Type)
		if strings.TrimSpace(t.Value) == "" {
			r = cur
		}
		if r != cur {
			if cur != "" {
				b.WriteString("</span>")
			}
			if r != "" {
				b.WriteString(`<span class="hl-` + string(r) + `">`)
			}
			cur = r
		}
		b.WriteString(escaper.Replace(t.Value))
	}
	if cur != "" {
		b.WriteString("</span>")
	}
	return b.String(), true
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// Key identifies the output for content's highlight cache: this package's
// output format and the Chroma version, whose lexers decide the tokens.
func (*Highlighter) Key() string { return "fletch-highlight/2 chroma/" + chromaVersion }

var chromaVersion = func() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/alecthomas/chroma/v2" {
				if d.Replace != nil {
					return d.Replace.Version
				}
				return d.Version
			}
		}
	}
	return "unknown"
}()

// role is one of the palette's colour roles. The empty role is the
// foreground and gets no span.
type role string

const (
	roleComment role = "comment"
	roleKeyword role = "keyword"
	roleTag     role = "tag"
	roleAttr    role = "attr"
	roleString  role = "string"
	roleFunc    role = "func"
	roleType    role = "type"
	rolePunct   role = "punct"
)

var roles = []role{roleComment, roleKeyword, roleTag, roleAttr, roleString, roleFunc, roleType, rolePunct}

// exactRoles follows fletch.page's Shiki theme (src/lib/shiki-themes.mjs):
// each TextMate scope list there maps to the Chroma token types that carry
// the same meaning.
var exactRoles = map[chroma.TokenType]role{
	chroma.KeywordType:        roleType,
	chroma.KeywordConstant:    roleKeyword,
	chroma.NameTag:            roleTag,
	chroma.NameAttribute:      roleAttr,
	chroma.NameEntity:         roleAttr,
	chroma.NameFunction:       roleFunc,
	chroma.NameFunctionMagic:  roleFunc,
	chroma.NameBuiltin:        roleFunc,
	chroma.NameDecorator:      roleFunc,
	chroma.NameClass:          roleType,
	chroma.NameException:      roleType,
	chroma.NameBuiltinPseudo:  roleKeyword,
	chroma.NameConstant:       roleKeyword,
	chroma.NameProperty:       roleAttr,
	chroma.NameVariableMagic:  roleKeyword,
	chroma.LiteralNumber:      roleAttr,
	chroma.Operator:           roleKeyword,
	chroma.OperatorWord:       roleKeyword,
	chroma.Punctuation:        rolePunct,
	chroma.CommentPreproc:     roleKeyword,
	chroma.CommentPreprocFile: roleString,
	chroma.GenericHeading:     roleKeyword,
	chroma.GenericSubheading:  roleKeyword,
	chroma.GenericInserted:    roleString,
	chroma.GenericDeleted:     roleTag,
	chroma.GenericPrompt:      rolePunct,
}

func roleOf(t chroma.TokenType) role {
	for _, k := range []chroma.TokenType{t, t.SubCategory(), t.Category()} {
		if r, ok := exactRoles[k]; ok {
			return r
		}
	}
	switch {
	case t.InCategory(chroma.Comment):
		return roleComment
	case t.InCategory(chroma.Keyword):
		return roleKeyword
	case t.InSubCategory(chroma.LiteralString):
		return roleString
	case t.InSubCategory(chroma.LiteralNumber):
		return roleAttr
	}
	return ""
}
