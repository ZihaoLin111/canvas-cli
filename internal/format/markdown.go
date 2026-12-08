package format

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func assignmentMarkdown(source string, page *url.URL) (string, error) {
	doc, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return "", err
	}
	equations := make(map[*html.Node]string)
	cleanChildren(doc, page, equations)

	conv := converter.NewConverter(converter.WithPlugins(base.NewBasePlugin(), commonmark.NewCommonmarkPlugin(), table.NewTablePlugin()))
	conv.Register.RendererFor("canvas-equation", converter.TagTypeInline, func(_ converter.Context, w converter.Writer, n *html.Node) converter.RenderStatus {
		if expression := equations[n]; expression != "" {
			if equations[n.PrevSibling] != "" {
				w.WriteRune(' ')
			}
			w.WriteString(expression)
		}
		return converter.RenderSuccess
	}, converter.PriorityEarly)
	result, err := conv.ConvertNode(doc)
	return strings.TrimSpace(string(result)), err
}

func cleanChildren(parent *html.Node, page *url.URL, equations map[*html.Node]string) {
	for child := parent.FirstChild; child != nil; {
		next := child.NextSibling
		switch {
		case child.Type == html.CommentNode || decorative(child):
			parent.RemoveChild(child)
		case child.Type == html.TextNode:
			child.Data = stripTerminalControls(child.Data)
		default:
			if math := equation(child); math != "" {
				node := &html.Node{Type: html.ElementNode, Data: "canvas-equation"}
				// Keep inline math on one line and prevent literal HTML in a Markdown renderer.
				math = mathDelimiters.Replace(strings.Join(strings.Fields(stripTerminalControls(math)), " "))
				equations[node] = "$" + math + "$"
				if strings.EqualFold(attr(child, "display"), "block") {
					equations[node] = "\n\n$$\n" + math + "\n$$\n\n"
				}
				parent.InsertBefore(node, child)
				parent.RemoveChild(child)
			} else if child.DataAtom == atom.Img {
				if alt := strings.TrimSpace(attr(child, "alt")); alt != "" && attr(child, "role") != "presentation" {
					parent.InsertBefore(&html.Node{Type: html.TextNode, Data: stripTerminalControls(alt)}, child)
				}
				parent.RemoveChild(child)
			} else {
				if child.DataAtom == atom.A {
					dest := markdownLink(attr(child, "href"), page)
					if dest == "" {
						child.Data, child.DataAtom, child.Attr = "span", atom.Span, nil
					} else {
						child.Attr = []html.Attribute{{Key: "href", Val: dest}}
					}
				}
				cleanChildren(child, page, equations)
			}
		}
		child = next
	}
}

func decorative(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Head, atom.Iframe, atom.Noscript, atom.Template, atom.Svg:
		return true
	}
	if n.Type != html.ElementNode {
		return false
	}
	if hasAttr(n, "hidden") || strings.EqualFold(attr(n, "aria-hidden"), "true") {
		return true
	}
	for _, declaration := range strings.Split(strings.ToLower(attr(n, "style")), ";") {
		key, value, _ := strings.Cut(declaration, ":")
		value, _, _ = strings.Cut(value, "!")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "display" && value == "none" || key == "visibility" && value == "hidden" {
			return true
		}
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, attribute := range n.Attr {
		if attribute.Key == key {
			return attribute.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, attribute := range n.Attr {
		if attribute.Key == key {
			return true
		}
	}
	return false
}

func equation(n *html.Node) string {
	if n.Type != html.ElementNode {
		return ""
	}
	if expression := strings.TrimSpace(attr(n, "data-equation-content")); expression != "" {
		return expression
	}
	if n.Data == "math" {
		if text := strings.TrimSpace(attr(n, "alttext")); text != "" {
			return text
		}
		return mathMLText(n)
	}
	return ""
}

func mathMLText(n *html.Node) string {
	if n.Type == html.TextNode {
		return strings.TrimSpace(n.Data)
	}
	var parts []string
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		text := mathMLText(child)
		if child.Data == "annotation" && strings.EqualFold(attr(child, "encoding"), "application/x-tex") {
			return text
		}
		if text != "" && child.Data != "annotation" && child.Data != "annotation-xml" {
			parts = append(parts, text)
		}
	}
	switch n.Data {
	case "mfrac", "msup", "msub":
		if len(parts) == 2 {
			if n.Data == "mfrac" {
				return "\\frac{" + parts[0] + "}{" + parts[1] + "}"
			}
			op := "^"
			if n.Data == "msub" {
				op = "_"
			}
			return "{" + parts[0] + "}" + op + "{" + parts[1] + "}"
		}
	case "msqrt":
		return "\\sqrt{" + strings.Join(parts, "") + "}"
	}
	return strings.Join(parts, "")
}

func markdownLink(raw string, page *url.URL) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	if page != nil {
		u = page.ResolveReference(u)
	}
	if u.User != nil || (u.Scheme != "mailto" && ((u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "")) {
		return ""
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	for key := range query {
		key = strings.ToLower(key)
		switch key {
		case "access_token", "api_token", "token", "verifier", "signature", "sig", "key-pair-id", "policy":
			return ""
		}
		if strings.HasPrefix(key, "x-amz-") || strings.HasPrefix(key, "x-goog-") {
			return ""
		}
	}
	return u.String()
}

func stripTerminalControls(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

var mathDelimiters = strings.NewReplacer("<", "\\lt ", ">", "\\gt ", "$", "\\$")
var headingEscapes = strings.NewReplacer("\\", "\\\\", "<", "\\<", ">", "\\>", "[", "\\[", "]", "\\]", "#", "\\#", "`", "\\`", "*", "\\*", "_", "\\_")

func escapeHeading(value string) string { return headingEscapes.Replace(singleLine(value)) }
