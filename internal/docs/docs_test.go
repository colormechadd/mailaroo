package docs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseFrontmatter(t *testing.T) {
	raw := []byte("---\ntitle: Test Guide\nslug: admin/test\nsection: Administration\norder: 15\nsummary: Short summary\nkeywords:\n  - dkim\n  - dns\n---\n\n## Hello\nBody text.\n")
	fm, body, err := ParseFrontmatter(raw)
	require.NoError(t, err)
	assert.Equal(t, "Test Guide", fm.Title)
	assert.Equal(t, "admin/test", fm.Slug)
	assert.Equal(t, "Administration", fm.Section)
	assert.Equal(t, 15, fm.Order)
	assert.Equal(t, "Short summary", fm.Summary)
	assert.Equal(t, []string{"dkim", "dns"}, fm.Keywords)
	assert.Equal(t, "## Hello\nBody text.\n", body)
}

func TestRenderMarkdownFeaturesAndSafety(t *testing.T) {
	md := strings.Join([]string{
		"## DNS Setup",
		"",
		"Use `MAILAROO_DKIM_ENCRYPTION_KEY` and **strong** *encryption* with ~~old~~ text.",
		"",
		"> [!WARNING]",
		"> Never lose your key.",
		"",
		"| Record | Type |",
		"| --- | :---: |",
		"| `example.com` | `MX` |",
		"",
		"- First item",
		"  - Nested item",
		"- Second item",
		"",
		"```bash",
		"echo <script>alert(1)</script>",
		"```",
		"",
		"Unsafe HTML: <script>alert('xss')</script>",
		"Unsafe link: [click](javascript:alert(1))",
		"Internal link: [Users](/docs/admin/users)",
		"Anchor link: [Records](/docs/admin/domains-dns#dns-records)",
		"External link: [Example](https://example.com)",
	}, "\n")

	htmlOut, plain, headings := RenderMarkdown(md)

	// Heading and anchor
	require.Len(t, headings, 1)
	assert.Equal(t, Heading{Level: 2, ID: "dns-setup", Text: "DNS Setup"}, headings[0])
	assert.Contains(t, htmlOut, `<h2 id="dns-setup">DNS Setup`)

	// Inline formatting without mangling underscores in env var names
	assert.Contains(t, htmlOut, "<code>MAILAROO_DKIM_ENCRYPTION_KEY</code>")
	assert.Contains(t, htmlOut, "<strong>strong</strong>")
	assert.Contains(t, htmlOut, "<em>encryption</em>")
	assert.Contains(t, htmlOut, "<del>old</del>")

	// Callout
	assert.Contains(t, htmlOut, `<div class="doc-callout" data-callout="warning">`)
	assert.Contains(t, htmlOut, `Never lose your key.`)

	// Table
	assert.Contains(t, htmlOut, `<table><thead><tr><th>Record</th><th style="text-align:center">Type</th></tr></thead>`)
	assert.Contains(t, htmlOut, `<td><code>example.com</code></td>`)

	// Nested list
	assert.Contains(t, htmlOut, "<ul>")
	assert.Contains(t, htmlOut, "<li>Nested item</li>")

	// Code block and XSS escaping
	assert.Contains(t, htmlOut, `<div class="doc-code-lang">bash</div>`)
	assert.NotContains(t, htmlOut, "<script>")
	assert.Contains(t, htmlOut, "&lt;script&gt;alert(&#39;xss&#39;)&lt;/script&gt;")

	// Link handling & javascript: blocking
	assert.NotContains(t, htmlOut, "javascript:")
	assert.Contains(t, htmlOut, `hx-get="/docs/admin/users"`)
	assert.Contains(t, htmlOut, `<a href="/docs/admin/domains-dns#dns-records">Records</a>`)
	assert.NotContains(t, htmlOut, `hx-get="/docs/admin/domains-dns#dns-records"`)
	assert.Contains(t, htmlOut, `<a href="https://example.com" target="_blank" rel="noopener noreferrer">Example</a>`)

	// Plain text extracted for search
	assert.Contains(t, plain, "DNS Setup")
	assert.Contains(t, plain, "MAILAROO_DKIM_ENCRYPTION_KEY")
}

func TestBuildIndexAndSearch(t *testing.T) {
	dir := t.TempDir()

	writeDoc := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}

	writeDoc("dkim.md", `---
title: Domains & DKIM
slug: admin/domains
section: Administration
order: 10
summary: Configure DKIM signing keys and DNS records.
keywords:
  - dkim
  - spf
  - mx
---

## Rotating Keys

Run `+"`mailaroo admin dkim rotate`"+` to rotate your RSA key.
`)

	writeDoc("filters.md", `---
title: Filter Rules
slug: user/filters
section: Using Mailaroo
order: 10
summary: Automatically sort incoming email into archive or trash.
keywords:
  - quarantine
  - rules
---

## Priority Order

Lower priority numbers execute first.
`)

	idx, err := BuildIndex(dir)
	require.NoError(t, err)
	require.Len(t, idx.Docs, 2)
	assert.NotEmpty(t, idx.Inverted)

	// Section order: Using Mailaroo (2) comes before Administration (3)
	assert.Equal(t, "user/filters", idx.Docs[0].Slug)
	assert.Equal(t, "admin/domains", idx.Docs[1].Slug)

	// Exact search
	hits := idx.Search("dkim", 10)
	require.NotEmpty(t, hits)
	assert.Equal(t, "admin/domains", hits[0].Doc.Slug)
	assert.Contains(t, hits[0].SnippetHTML, "<mark>")

	// Prefix search (live typing)
	prefixHits := idx.Search("quarant", 10)
	require.NotEmpty(t, prefixHits)
	assert.Equal(t, "user/filters", prefixHits[0].Doc.Slug)

	// Heading match
	rotHits := idx.Search("rotating keys", 10)
	require.NotEmpty(t, rotHits)
	assert.Equal(t, "admin/domains", rotHits[0].Doc.Slug)
	require.NotNil(t, rotHits[0].MatchedHeading)
	assert.Equal(t, "rotating-keys", rotHits[0].MatchedHeading.ID)

	// PrevNext
	prev, next := idx.PrevNext("user/filters")
	assert.Nil(t, prev)
	require.NotNil(t, next)
	assert.Equal(t, "admin/domains", next.Slug)
}

func TestRepoDocsBuildAndCrossLinks(t *testing.T) {
	idx, err := BuildIndex("../../docs")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(idx.Docs), 10)
	assert.NotEmpty(t, idx.Inverted)

	// Verify key admin and user pages exist
	for _, slug := range []string{
		"overview",
		"user/mail-and-search",
		"user/compose-and-contacts",
		"user/filter-rules",
		"user/account-and-security",
		"user/validation-pipeline",
		"admin/users",
		"admin/mailboxes",
		"admin/address-mappings",
		"admin/sending-addresses",
		"admin/domains-dns",
		"admin/configuration",
	} {
		assert.NotNil(t, idx.Get(slug), "expected doc slug %q to exist", slug)
	}

	// Verify representative searches return the expected top doc
	cases := []struct {
		query    string
		wantSlug string
	}{
		{"dkim rotate", "admin/domains-dns"},
		{"catch-all regex", "admin/address-mappings"},
		{"sending address", "admin/sending-addresses"},
		{"filter rules", "user/filter-rules"},
		{"backup codes totp", "user/account-and-security"},
		{"validation pipeline dmarc", "user/validation-pipeline"},
	}
	for _, tc := range cases {
		hits := idx.Search(tc.query, 5)
		require.NotEmpty(t, hits, "expected results for query %q", tc.query)
		assert.Equal(t, tc.wantSlug, hits[0].Doc.Slug, "top hit for query %q", tc.query)
	}
}
