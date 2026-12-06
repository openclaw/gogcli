package cmd

import (
	"errors"
	"html"
	"io"
	"strings"

	xhtml "golang.org/x/net/html"
)

// A nested body tag modifies the outer document in HTML parsers. Keep the
// original's body presentation on a div, and omit document-wide stylesheets.
func quoteHTMLContent(source string) string {
	if !quoteHasDocumentMarkup(source) {
		return source
	}
	doc, err := xhtml.Parse(strings.NewReader(source))
	if err != nil {
		return html.EscapeString(source)
	}
	var body *xhtml.Node
	var clean func(*xhtml.Node)
	clean = func(node *xhtml.Node) {
		if node.Type == xhtml.ElementNode && node.Data == "body" {
			body = node
		}
		for child := node.FirstChild; child != nil; {
			next := child.NextSibling
			if child.Type == xhtml.ElementNode && (child.Data == "style" || child.Data == "link") {
				node.RemoveChild(child)
			} else {
				clean(child)
			}
			child = next
		}
	}
	clean(doc)
	if body == nil {
		return html.EscapeString(source)
	}
	wrapper := &xhtml.Node{Type: xhtml.ElementNode, Data: "div"}
	var styles []string
	for _, attr := range body.Attr {
		switch attr.Key {
		case "dir", "lang", "class":
			wrapper.Attr = append(wrapper.Attr, attr)
		case "bgcolor", "text":
			// These legacy attributes are colors, not arbitrary CSS declarations.
			if attr.Val != "" && !strings.ContainsAny(attr.Val, ";{}<>\"'\\") {
				property := "color:"
				if attr.Key == "bgcolor" {
					property = "background-color:"
				}
				styles = append(styles, property+attr.Val)
			}
		case "background":
			value := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\a ", "\r", "\\d ", "\f", "\\c ").Replace(attr.Val)
			styles = append(styles, "background-image:url(\""+value+"\")")
		}
	}
	// Inline CSS takes precedence over legacy presentation attributes.
	for _, attr := range body.Attr {
		if attr.Key == "style" {
			styles = append(styles, attr.Val)
		}
	}
	if len(styles) > 0 {
		wrapper.Attr = append(wrapper.Attr, xhtml.Attribute{Key: "style", Val: strings.Join(styles, ";")})
	}
	for body.FirstChild != nil {
		child := body.FirstChild
		body.RemoveChild(child)
		wrapper.AppendChild(child)
	}
	var result strings.Builder
	if err := xhtml.Render(&result, wrapper); err != nil {
		return html.EscapeString(source)
	}
	return result.String()
}

func quoteHasDocumentMarkup(source string) bool {
	z := xhtml.NewTokenizer(strings.NewReader(source))
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return !errors.Is(z.Err(), io.EOF)
		case xhtml.DoctypeToken:
			return true
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "html", "head", "body", "style", "link":
				return true
			}
		}
	}
}
