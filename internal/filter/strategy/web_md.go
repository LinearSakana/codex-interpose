package strategy

import (
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

func init() { registerCached("web_md", each(webMarkdown)) }

var htmlTag = regexp.MustCompile(`(?i)</?[a-z][a-z0-9-]*(?:\s|/?>)`)
var webMode = regexp.MustCompile(`(?m)^\s*(?://|#)\s*interpose:web\s*$`)

// The tree builder implicitly closes raw text at EOF. Check the tokens first
// so a truncated element cannot hide the next command's output.
func closedRawText(s string) bool {
	z := html.NewTokenizer(strings.NewReader(s))
	var open string
	for {
		switch z.Next() {
		case html.ErrorToken:
			return z.Err() == io.EOF && open == ""
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script", "style":
				// HTML ignores the self-closing slash on non-void elements.
				open = string(name)
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == open {
				open = ""
			}
		}
	}
}

func webMarkdown(m Meta, s string) (string, string) {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<") || len(m.Tools) > 1 && !webMode.MatchString(m.Source) {
		return s, ""
	}
	if len(htmlTag.FindAllStringIndex(head(t, 1024), 4)) < 4 || !closedRawText(t) {
		return s, ""
	}
	doc, err := html.Parse(strings.NewReader(t))
	if err != nil {
		return s, ""
	}
	var b strings.Builder
	var space bool
	breaks := 0
	newline := func(n int) { breaks = max(breaks, n) }
	write := func(v string) {
		if v == "" {
			return
		}
		if b.Len() > 0 {
			if breaks > 0 {
				b.WriteString(strings.Repeat("\n", breaks))
			} else if space {
				b.WriteByte(' ')
			}
		}
		space, breaks = false, 0
		b.WriteString(v)
	}
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, pre bool) {
		if n.Type == html.TextNode {
			if pre {
				b.WriteString(n.Data)
				return
			}
			clean := strings.TrimLeft(n.Data, " \n\t\r\f")
			space = space || clean != n.Data
			if clean != "" {
				write(strings.Join(strings.Fields(clean), " "))
				space = strings.TrimRight(clean, " \n\t\r\f") != clean
			}
			return
		}
		if n.Type != html.ElementNode && n.Type != html.DocumentNode {
			return
		}
		tag := ""
		if n.Type == html.ElementNode {
			tag = n.Data
		}
		attr := func(key string) string {
			for _, a := range n.Attr {
				if a.Key == key {
					return a.Val
				}
			}
			return ""
		}
		var suffix string
		after := 0
		switch tag {
		case "script", "style", "template", "head", "svg":
			return
		case "br":
			newline(1)
		case "p", "blockquote", "section", "article":
			newline(2)
			after = 2
		case "div", "tr", "ul", "ol":
			newline(1)
			after = 1
		case "td", "th":
			space = true
			after = 0
		case "h1", "h2", "h3", "h4", "h5", "h6":
			newline(2)
			write(strings.Repeat("#", int(tag[1]-'0')) + " ")
			after = 2
		case "li":
			newline(1)
			write("- ")
			after = 1
		case "a":
			if url := attr("href"); url != "" {
				write("[")
				suffix = "](" + url + ")"
			}
		case "img":
			write("![" + attr("alt") + "](" + attr("src") + ")")
		case "pre":
			newline(2)
			write("~~~\n")
			pre = true
			suffix = "\n~~~"
			after = 2
		case "code":
			if !pre {
				write("\x60")
				suffix = "\x60"
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, pre)
		}
		if suffix != "" {
			space = false
			write(suffix)
		}
		newline(after)
	}
	walk(doc, false)
	out := strings.TrimSpace(b.String())
	if out == "" || len(out) >= len(s) {
		return s, ""
	}
	return out, "HTML to Markdown"
}
