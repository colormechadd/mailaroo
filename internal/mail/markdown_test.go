package mail

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRenderMarkdownToHTML(t *testing.T) {
	assert.Equal(t, "", RenderMarkdownToHTML("   \n\t  "))

	md := strings.Join([]string{
		"# Project Update",
		"",
		"Hi Alice,",
		"Here is the **latest** *status* with ~~old~~ `v2` notes and [docs](https://example.com).",
		"",
		"> Quoted context",
		"",
		"- Item one",
		"  - Sub item",
		"- Item two",
		"",
		"- [ ] Follow up with design",
		"- [x] Send agenda",
		"",
		"| Name | Status |",
		"| --- | ---: |",
		"| API | Done |",
		"",
		"```go",
		"fmt.Println(\"<hi>\")",
		"```",
		"",
		"Unsafe: <script>alert(1)</script> [bad](javascript:alert(1))",
		"",
		"Best,",
		"Chad",
	}, "\n")

	out := RenderMarkdownToHTML(md)

	// Blocks & inline formatting
	assert.Contains(t, out, "<h1")
	assert.Contains(t, out, "Project Update</h1>")
	assert.Contains(t, out, "Hi Alice,<br>Here is the <strong>latest</strong> <em>status</em> with <s>old</s>")
	assert.Contains(t, out, "v2</code>")
	assert.Contains(t, out, `<a href="https://example.com"`)
	assert.Contains(t, out, "<blockquote")
	assert.Contains(t, out, "<ul")
	assert.Contains(t, out, "Sub item")
	assert.Contains(t, out, "&#9744;</span>Follow up with design")
	assert.Contains(t, out, "&#9745;</span>Send agenda")
	assert.Contains(t, out, "<table")
	assert.Contains(t, out, "text-align:right")
	assert.Contains(t, out, "<pre")
	assert.Contains(t, out, "Best,<br>Chad")

	// XSS & unsafe href protection
	assert.NotContains(t, out, "<script>")
	assert.Contains(t, out, "&lt;script&gt;alert(1)&lt;/script&gt;")
	assert.NotContains(t, out, "javascript:")

	// Survives Mailaroo's bluemonday email policy cleanly
	sanitized := newEmailPolicy().Sanitize(out)
	assert.Contains(t, sanitized, "<strong>latest</strong>")
	assert.Contains(t, sanitized, "<s>old</s>")
	assert.Contains(t, sanitized, "<blockquote")
	assert.Contains(t, sanitized, "<table")
	assert.Contains(t, sanitized, `href="https://example.com"`)
}

func TestRenderMarkdownImages(t *testing.T) {
	md := strings.Join([]string{
		"![Chart](https://example.com/chart.png)",
		"![Photo](cid:img-1)",
		"![Bad](javascript:alert(1))",
		"![DataBlocked](data:image/svg+xml,<svg/>)",
	}, "\n\n")

	out := RenderMarkdownToHTML(md)
	assert.Contains(t, out, `<img src="https://example.com/chart.png" alt="Chart"`)
	assert.Contains(t, out, `<img src="cid:img-1" alt="Photo"`)
	assert.NotContains(t, out, "javascript:")
	assert.NotContains(t, out, "data:image/svg")

	// Survives email sanitization policy
	sanitized := newEmailPolicy().Sanitize(out)
	assert.Contains(t, sanitized, `src="https://example.com/chart.png"`)
	assert.Contains(t, sanitized, `src="cid:img-1"`)
}

func TestResolveCIDImages(t *testing.T) {
	htmlIn := `<p><img src="cid:img-1@example.com" alt="ok"><img src="cid:missing@example.com" alt="miss"></p>`
	cidMap := map[string]string{
		"img-1@example.com": "data:image/png;base64,AAAA",
	}
	got := resolveCIDImages(htmlIn, cidMap)
	assert.Contains(t, got, `src="data:image/png;base64,AAAA"`)
	assert.Contains(t, got, `src="cid:missing@example.com"`)
}
