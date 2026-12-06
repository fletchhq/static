package highlight

import (
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Crest is the lexer for Crest templates (.crest), registered with Chroma's
// lexers under the alias "crest". It follows crest/ast's grammar: HTML,
// {expr} Go expressions, {if}/{else if}/{else}/{/if} and {for ... key
// ...}/{/for} blocks, {type T} and {receiver r} headers, <f:...> built-ins,
// <slot:...> slots, Go components such as <layouts.App>, directive
// attributes (class:, bind:, on:, ...), Alpine attributes (:class, @click,
// x-data), {...spread} and name?={expr} attributes, and raw <script> and
// <style> bodies.
var Crest = lexers.Register(chroma.MustNewLexer(&chroma.Config{
	Name:      "Crest",
	Aliases:   []string{"crest"},
	Filenames: []string{"*.crest"},
	MimeTypes: []string{"text/x-crest"},
	DotAll:    true,
}, crestRules))

func crestRules() chroma.Rules {
	tagOpen := func(name chroma.TokenType) chroma.Emitter {
		return chroma.ByGroups(chroma.NameTag, name)
	}
	return chroma.Rules{
		"root": {
			{Pattern: `<!--.*?-->`, Type: chroma.Comment},
			{Pattern: `(?i)<!doctype[^>]*>`, Type: chroma.CommentPreproc},
			{Pattern: `(\{)(\s*)(/if|/for|else)(\s*)(\})`, Type: chroma.ByGroups(chroma.Punctuation, chroma.Whitespace, chroma.Keyword, chroma.Whitespace, chroma.Punctuation)},
			{Pattern: `(\{)(\s*)(else if|if|for|type|receiver)\b`, Type: chroma.ByGroups(chroma.Punctuation, chroma.Whitespace, chroma.Keyword), Mutator: chroma.Push("expr")},
			{Pattern: `\{`, Type: chroma.Punctuation, Mutator: chroma.Push("expr")},
			{Pattern: `(<)(script)\b`, Type: tagOpen(chroma.NameTag), Mutator: chroma.Push("script", "tag")},
			{Pattern: `(<)(style)\b`, Type: tagOpen(chroma.NameTag), Mutator: chroma.Push("style", "tag")},
			{Pattern: `(</?)(f:[\w.-]+)`, Type: tagOpen(chroma.NameBuiltin), Mutator: chroma.Push("tag")},
			{Pattern: `(</?)(slot(?::[\w.-]+)?)\b`, Type: tagOpen(chroma.Keyword), Mutator: chroma.Push("tag")},
			{Pattern: `(</?)([A-Z]\w*(?:\.\w+)*|[a-z]\w*(?:\.\w+)+)`, Type: tagOpen(chroma.NameClass), Mutator: chroma.Push("tag")},
			{Pattern: `(</?)([a-zA-Z][\w:-]*)`, Type: tagOpen(chroma.NameTag), Mutator: chroma.Push("tag")},
			{Pattern: `&(?:#\d+|#x[0-9a-fA-F]+|\w+);`, Type: chroma.NameEntity},
			{Pattern: `[^<{&]+`, Type: chroma.Text},
			{Pattern: `[<{&]`, Type: chroma.Text},
		},
		"tag": {
			{Pattern: `\s+`, Type: chroma.Whitespace},
			{Pattern: `/?>`, Type: chroma.NameTag, Mutator: chroma.Pop(1)},
			{Pattern: `\{\.\.\.`, Type: chroma.Punctuation, Mutator: chroma.Push("expr")},
			{Pattern: `((?:class|bind|on|use|style|transition|in|out|animate):)([\w.:-]*\??)`, Type: chroma.ByGroups(chroma.Keyword, chroma.NameAttribute)},
			{Pattern: `[@:]?[\w.:-]+\??`, Type: chroma.NameAttribute},
			{Pattern: `=`, Type: chroma.Punctuation},
			{Pattern: `"[^"]*"`, Type: chroma.LiteralStringDouble},
			{Pattern: `'[^']*'`, Type: chroma.LiteralStringSingle},
			{Pattern: `\{`, Type: chroma.Punctuation, Mutator: chroma.Push("expr")},
			{Pattern: `[^\s/>"'={]+`, Type: chroma.LiteralString},
			{Pattern: `/`, Type: chroma.NameTag},
		},
		"expr": {
			{Pattern: `\}`, Type: chroma.Punctuation, Mutator: chroma.Pop(1)},
			{Pattern: `\{`, Type: chroma.Punctuation, Mutator: chroma.Push("expr")},
			{Pattern: `\s+`, Type: chroma.Whitespace},
			{Pattern: `"(?:\\.|[^"\\])*"`, Type: chroma.LiteralStringDouble},
			{Pattern: "`[^`]*`", Type: chroma.LiteralStringBacktick},
			{Pattern: `'(?:\\.|[^'\\])+'`, Type: chroma.LiteralStringChar},
			{Pattern: `\b(?:nil|true|false|iota)\b`, Type: chroma.KeywordConstant},
			{Pattern: `\b(?:range|func|map|chan|struct|interface|go|return|if|else|for|key|type|receiver)\b`, Type: chroma.Keyword},
			{Pattern: `\b(?:len|cap|append|make|new|min|max|string|int|int64|float64|bool|byte|rune|error|any)\b`, Type: chroma.NameBuiltin},
			{Pattern: `\d+(?:\.\d+)?`, Type: chroma.LiteralNumber},
			{Pattern: `[A-Za-z_]\w*(?=\()`, Type: chroma.NameFunction},
			{Pattern: `\$?[A-Za-z_]\w*`, Type: chroma.Name},
			{Pattern: `[-+*/%&|^!<>=:]+`, Type: chroma.Operator},
			{Pattern: `[.,;()\[\]]`, Type: chroma.Punctuation},
			{Pattern: `.`, Type: chroma.Text},
		},
		"script": {
			{Pattern: `(</)(script)(\s*)(>)`, Type: chroma.ByGroups(chroma.NameTag, chroma.NameTag, chroma.Whitespace, chroma.NameTag), Mutator: chroma.Pop(1)},
			{Pattern: `.+?(?=</script\s*>)`, Type: chroma.Using("JavaScript")},
			{Pattern: `.+`, Type: chroma.Using("JavaScript")},
		},
		"style": {
			{Pattern: `(</)(style)(\s*)(>)`, Type: chroma.ByGroups(chroma.NameTag, chroma.NameTag, chroma.Whitespace, chroma.NameTag), Mutator: chroma.Pop(1)},
			{Pattern: `.+?(?=</style\s*>)`, Type: chroma.Using("CSS")},
			{Pattern: `.+`, Type: chroma.Using("CSS")},
		},
	}
}
