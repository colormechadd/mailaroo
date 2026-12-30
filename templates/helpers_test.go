package templates

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildEmailIframeDoc_InternalHashLinks(t *testing.T) {
	t.Run("rewrites fragment links to about:srcdoc with target=_self", func(t *testing.T) {
		body := `<html><head></head><body>` +
			`<p><a href="#section-1">Jump</a> ` +
			`<a href="#section-2" target="_blank" rel="noopener noreferrer">Jump 2</a> ` +
			`<a href="https://example.com#frag" target="_blank" rel="noopener noreferrer">External</a> ` +
			`<a name="section-1">Anchor target</a></p>` +
			`<h2 id="section-2">Section 2</h2>` +
			`</body></html>`

		got := buildEmailIframeDoc(body, "", "")

		assert.Contains(t, got, `<base target="_blank">`)
		assert.Contains(t, got, `<a href="about:srcdoc#section-1" target="_self">Jump</a>`)
		assert.Contains(t, got, `<a href="about:srcdoc#section-2" target="_self">Jump 2</a>`)
		assert.Contains(t, got, `href="https://example.com#frag"`)
		assert.Contains(t, got, `target="_blank"`)
		assert.Contains(t, got, `rel="noopener noreferrer"`)
		assert.NotContains(t, got, `about:srcdochttps://example.com`)
		assert.Contains(t, got, `<a name="section-1">Anchor target</a>`)
		assert.NotContains(t, got, iframeTopAnchorID)
	})

	t.Run("injects top anchor for # and #top when no top target exists", func(t *testing.T) {
		body := `<p><a href="#top">Back to top</a> <a href="#">Empty hash</a></p>`

		got := buildEmailIframeDoc(body, "", "")

		assert.Contains(t, got, `<body><div id="`+iframeTopAnchorID+`" style="scroll-margin-top:20px"></div>`)
		assert.Contains(t, got, `<a href="about:srcdoc#`+iframeTopAnchorID+`" target="_self">Back to top</a>`)
		assert.Contains(t, got, `<a href="about:srcdoc#`+iframeTopAnchorID+`" target="_self">Empty hash</a>`)
	})

	t.Run("preserves #top when document defines id=top or name=top", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{"id=top", `<div id="top">Header</div><a href="#top">Back to top</a>`},
			{"name=top", `<a name="top"></a><a href="#top">Back to top</a>`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := buildEmailIframeDoc(tc.body, "", "")
				assert.Contains(t, got, `<a href="about:srcdoc#top" target="_self">Back to top</a>`)
				assert.NotContains(t, got, iframeTopAnchorID)
			})
		}
	})

	t.Run("does not duplicate doctype when input already has one", func(t *testing.T) {
		body := `<!DOCTYPE html><html><head></head><body><a href="#sec">Sec</a></body></html>`
		got := buildEmailIframeDoc(body, "", "")
		assert.Equal(t, 1, strings.Count(strings.ToLower(got), "<!doctype"))
	})

	t.Run("leaves html without fragment links unchanged", func(t *testing.T) {
		body := `<p style="color:#333"><a href="https://example.com#frag" target="_blank">Link</a></p>`
		got := buildEmailIframeDoc(body, "", "")
		assert.Contains(t, got, body)
		assert.NotContains(t, got, "about:srcdoc")
	})
}
