package cmd

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestQuotedHTMLDocumentCannotStyleNewMessage(t *testing.T) {
	const original = `<!DOCTYPE html><html><head><style>body{background:black;color:white}</style></head><body bgcolor="#000000" style="color:white"><p>Original</p></body></html>`
	for name, formatted := range map[string]string{
		"reply":   "<p>My reply</p>" + formatQuotedMessageHTMLWithContent("sender@example.com", "", original, nil),
		"forward": formatForwardedMessageHTML("<p>My reply</p>", composeSignature{}, nil, original),
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := html.Parse(strings.NewReader(formatted))
			if err != nil {
				t.Fatal(err)
			}
			var body *html.Node
			var walk func(*html.Node)
			walk = func(n *html.Node) {
				if n.Type == html.ElementNode && n.Data == "body" {
					body = n
				}
				if n.Type == html.ElementNode && (n.Data == "style" || n.Data == "link") {
					t.Errorf("global stylesheet escaped into outgoing message: %s", formatted)
				}
				for child := n.FirstChild; child != nil; child = child.NextSibling {
					walk(child)
				}
			}
			walk(doc)
			if body == nil || len(body.Attr) != 0 {
				t.Fatalf("quoted document changed the new message body: %+v", body)
			}
			if !strings.Contains(formatted, "Original") || !strings.Contains(formatted, "My reply") || !strings.Contains(formatted, "background-color:#000000") || !strings.Contains(formatted, "color:white") {
				t.Fatalf("lost text or quote-local appearance: %s", formatted)
			}
		})
	}
}

func TestQuotedHTMLFragmentDropsGlobalStyles(t *testing.T) {
	got := formatQuotedMessageHTMLWithContent("", "", `<style>*{color:red}</style><p>Original</p>`, nil)
	if strings.Contains(got, "<style") || !strings.Contains(got, "Original") {
		t.Fatalf("global stylesheet retained: %s", got)
	}
}
