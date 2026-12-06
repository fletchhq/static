package highlight

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
)

// shellWrappers run the command that follows them, so the next word is still
// in command position.
var shellWrappers = map[string]bool{
	"sudo": true, "env": true, "exec": true, "command": true, "nohup": true,
	"time": true, "xargs": true, "nice": true, "doas": true,
}

// shellCommandStarts are keywords and separators after which a command begins.
var shellCommandStarts = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "do": true, "while": true,
	"until": true, "!": true, "{": true, "$(": true,
	"|": true, "||": true, "&&": true, ";": true, "&": true, "|&": true, ";;": true, "(": true,
}

func isShellLexer(l chroma.Lexer) bool {
	switch l.Config().Name {
	case "Bash", "Bash Session":
		return true
	}
	return false
}

// shellTokens re-types Bash and Bash Session tokens to match fletch.page's
// Shiki theme. Chroma leaves commands and arguments as plain Text; Shiki
// colours the word in command position as a function and later words as
// attributes, so they become NameFunction and NameAttribute.
func shellTokens(in []chroma.Token) []chroma.Token {
	out := make([]chroma.Token, 0, len(in)+len(in)/2)
	cmd := true     // the next word is a command
	assign := false // inside the value of a NAME=value prefix
	interp := 0     // depth of ${...}
	backtick := false
	emit := func(t chroma.TokenType, v string) { out = append(out, chroma.Token{Type: t, Value: v}) }

	for i, tok := range in {
		switch {
		case interp > 0:
			if tok.Type == chroma.LiteralStringInterpol && tok.Value == "}" {
				interp--
			}
			emit(tok.Type, tok.Value)
			continue
		case tok.Type == chroma.LiteralStringInterpol && tok.Value == "${":
			interp++
			emit(tok.Type, tok.Value)
			continue
		}

		switch tok.Type {
		case chroma.Text:
			shellWords(tok.Value, &cmd, &assign, emit)
		case chroma.NameBuiltin:
			if cmd {
				emit(tok.Type, tok.Value)
				cmd = shellWrappers[tok.Value]
			} else {
				emit(chroma.NameAttribute, tok.Value)
			}
		case chroma.NameVariable:
			emit(tok.Type, tok.Value)
			if cmd && i+1 < len(in) && in[i+1].Type == chroma.Operator && in[i+1].Value == "=" {
				assign = true
			} else if !assign {
				cmd = false
			}
		case chroma.GenericPrompt:
			emit(tok.Type, tok.Value)
			cmd, assign = true, false
		case chroma.LiteralStringBacktick:
			emit(tok.Type, tok.Value)
			if tok.Value == "`" {
				backtick = !backtick
				cmd = backtick
			}
		case chroma.Keyword, chroma.Operator, chroma.Punctuation:
			emit(tok.Type, tok.Value)
			if tok.Value == "=" && assign {
				continue
			}
			cmd = shellCommandStarts[strings.TrimSpace(tok.Value)]
			assign = false
		default:
			emit(tok.Type, tok.Value)
			if tok.Type.InCategory(chroma.Comment) || tok.Type == chroma.LiteralStringEscape {
				continue
			}
			if !assign {
				cmd = false
			}
		}
	}
	return out
}

// shellWords splits a Text token into whitespace and words and types each
// word by its position.
func shellWords(s string, cmd, assign *bool, emit func(chroma.TokenType, string)) {
	for s != "" {
		if n := len(s) - len(strings.TrimLeft(s, " \t\r\n")); n > 0 {
			ws := s[:n]
			emit(chroma.Text, ws)
			s = s[n:]
			if strings.Contains(ws, "\n") {
				*cmd = true
			}
			*assign = false
			continue
		}
		n := strings.IndexAny(s, " \t\r\n")
		if n < 0 {
			n = len(s)
		}
		w := s[:n]
		s = s[n:]
		switch {
		case *assign:
			emit(chroma.Text, w)
		case *cmd:
			emit(chroma.NameFunction, w)
			*cmd = shellWrappers[w]
		default:
			emit(chroma.NameAttribute, w)
		}
	}
}
