package content

import (
	"bytes"
	"testing"
)

func FuzzFrontmatterSplit(f *testing.F) {
	for _, s := range []string{
		"---\ntitle: A\n---\nbody\n",
		"+++\ntitle = 'A'\n+++\n",
		"\xef\xbb\xbf---\r\ntitle: A\r\n---\r\nbody",
		"---\n",
		"---",
		"--- \nx: 1\n---   \n",
		"no frontmatter",
		"",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		fm, err := splitFrontmatter(src)
		if err != nil {
			return
		}
		if fm.kind == fmNone {
			if !bytes.Equal(fm.body, bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))) || fm.bodyLine != 1 {
				t.Fatalf("no frontmatter, but the body changed")
			}
			return
		}
		if !bytes.Contains(src, fm.data) || !bytes.HasSuffix(src, fm.body) {
			t.Fatalf("data or body is not a part of the source")
		}
		if fm.bodyLine < 3 {
			t.Fatalf("body starts on line %d, before the closing delimiter could", fm.bodyLine)
		}
		var meta struct {
			Title string `yaml:"title" toml:"title"`
		}
		_ = decodeMeta("f.md", fm, &meta)
	})
}

func FuzzComponentParser(f *testing.F) {
	for _, s := range []string{
		"<Callout kind=\"tip\">\nhi\n</Callout>\n",
		"<A\n  b='c'\n  d=\"e\" />\n",
		"<A>one</A>\n",
		"<A>\n<B>\n</A>\n</B>\n",
		"```\n<A>\n```\n",
		"</A>\n<A x={y}>\n<A x=\"unterminated\n",
		"   <A>\n</A>",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		nodes, errs := splitComponents(src, 1)
		lines := bytes.Count(src, []byte("\n")) + 1
		var walk func([]mdxNode)
		walk = func(ns []mdxNode) {
			for _, n := range ns {
				if n.line < 1 || n.line > lines {
					t.Fatalf("node on line %d of %d", n.line, lines)
				}
				if n.comp != nil {
					walk(n.comp.children)
				} else if len(errs) == 0 && !bytes.Contains(src, bytes.TrimSuffix(n.md, []byte("\n"))) {
					// An error drops the bad tag line, so runs are contiguous
					// only in a body that parses.
					t.Fatalf("markdown run %q is not from the source", n.md)
				}
			}
		}
		walk(nodes)
		for _, e := range errs {
			if e.line < 1 || e.line > lines || e.col < 1 {
				t.Fatalf("error at %d:%d of %d lines: %s", e.line, e.col, lines, e.msg)
			}
		}
	})
}
