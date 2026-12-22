package docs

import (
	"bytes"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Frontmatter defines the YAML metadata header supported in Markdown doc files.
type Frontmatter struct {
	Title        string   `yaml:"title"`
	Slug         string   `yaml:"slug"`
	Section      string   `yaml:"section"`
	SectionOrder int      `yaml:"section_order"`
	Order        int      `yaml:"order"`
	Summary      string   `yaml:"summary"`
	Keywords     []string `yaml:"keywords"`
}

// ParseFrontmatter extracts leading YAML frontmatter delimited by --- lines.
func ParseFrontmatter(raw []byte) (Frontmatter, string, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	var fm Frontmatter
	if !strings.HasPrefix(text, "---\n") {
		return fm, text, nil
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---\n")
	if end == -1 {
		if strings.HasSuffix(rest, "\n---") {
			end = len(rest) - 4
			if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
				return fm, "", fmt.Errorf("invalid frontmatter YAML: %w", err)
			}
			return fm, "", nil
		}
		return fm, text, nil
	}
	if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
		return fm, "", fmt.Errorf("invalid frontmatter YAML: %w", err)
	}
	return fm, strings.TrimLeft(rest[end+5:], "\n"), nil
}

var (
	headingRe     = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	orderedListRe = regexp.MustCompile(`^(\s*)\d+\.\s+(.*)$`)
	unordListRe   = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	calloutRe     = regexp.MustCompile(`^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$`)
	tableSepRe    = regexp.MustCompile(`^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?$`)
)

func isHorizontalRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < 3 {
		return false
	}
	var marker byte
	count := 0
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == ' ' || ch == '\t' {
			continue
		}
		if ch != '-' && ch != '*' && ch != '_' {
			return false
		}
		if marker == 0 {
			marker = ch
		} else if ch != marker {
			return false
		}
		count++
	}
	return count >= 3
}

// RenderMarkdown converts Markdown text into safe HTML, extracted plain text
// (for search indexing and snippets), and a slice of heading anchors.
func RenderMarkdown(md string) (string, string, []Heading) {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")

	var out bytes.Buffer
	var plain bytes.Buffer
	var headings []Heading
	usedIDs := make(map[string]int)

	uniqueSlug := func(text string) string {
		base := slugifyHeading(text)
		if base == "" {
			base = "section"
		}
		n := usedIDs[base]
		usedIDs[base] = n + 1
		if n == 0 {
			return base
		}
		return fmt.Sprintf("%s-%d", base, n)
	}

	addPlain := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if plain.Len() > 0 {
			plain.WriteByte('\n')
		}
		plain.WriteString(s)
	}

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		// Blank line
		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block (``` or ~~~)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence := trimmed[:3]
			lang := strings.TrimSpace(trimmed[3:])
			i++
			var codeLines []string
			for i < len(lines) {
				if strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
					i++
					break
				}
				codeLines = append(codeLines, lines[i])
				i++
			}
			code := strings.Join(codeLines, "\n")
			if lang != "" {
				fmt.Fprintf(&out, `<div class="doc-code-block"><div class="doc-code-lang">%s</div><pre><code class="language-%s">%s</code></pre></div>`,
					html.EscapeString(lang), html.EscapeString(lang), html.EscapeString(code))
			} else {
				fmt.Fprintf(&out, `<div class="doc-code-block"><pre><code>%s</code></pre></div>`, html.EscapeString(code))
			}
			out.WriteByte('\n')
			addPlain(code)
			continue
		}

		// Heading
		if m := headingRe.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			rawText := strings.TrimSpace(m[2])
			plainText := stripInlineMarkdown(rawText)
			id := uniqueSlug(plainText)
			headings = append(headings, Heading{
				Level: level,
				ID:    id,
				Text:  plainText,
			})
			rendered := renderInline(rawText)
			if level >= 2 && level <= 3 {
				fmt.Fprintf(&out, `<h%d id="%s">%s <a class="doc-heading-anchor" href="#%s" aria-label="Link to %s">#</a></h%d>`,
					level, html.EscapeString(id), rendered, html.EscapeString(id), html.EscapeString(plainText), level)
			} else {
				fmt.Fprintf(&out, `<h%d id="%s">%s</h%d>`, level, html.EscapeString(id), rendered, level)
			}
			out.WriteByte('\n')
			addPlain(plainText)
			i++
			continue
		}

		// Horizontal rule
		if isHorizontalRule(line) {
			out.WriteString("<hr/>\n")
			i++
			continue
		}

		// Blockquote / Callout
		if strings.HasPrefix(trimmed, ">") {
			var qLines []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				content := strings.TrimPrefix(t, ">")
				content = strings.TrimPrefix(content, " ")
				qLines = append(qLines, content)
				i++
			}
			if len(qLines) > 0 {
				if cm := calloutRe.FindStringSubmatch(strings.TrimSpace(qLines[0])); cm != nil {
					kind := strings.ToLower(cm[1])
					label := titleCaseCallout(kind)
					var bodyLines []string
					if rest := strings.TrimSpace(cm[2]); rest != "" {
						bodyLines = append(bodyLines, rest)
					}
					bodyLines = append(bodyLines, qLines[1:]...)
					innerHTML, innerPlain, _ := RenderMarkdown(strings.Join(bodyLines, "\n"))
					fmt.Fprintf(&out, `<div class="doc-callout" data-callout="%s"><div class="doc-callout-title">%s</div><div class="doc-callout-body">%s</div></div>`,
						html.EscapeString(kind), html.EscapeString(label), innerHTML)
					out.WriteByte('\n')
					addPlain(innerPlain)
					continue
				}
			}
			innerHTML, innerPlain, _ := RenderMarkdown(strings.Join(qLines, "\n"))
			fmt.Fprintf(&out, "<blockquote>\n%s</blockquote>\n", innerHTML)
			addPlain(innerPlain)
			continue
		}

		// GFM Pipe Table
		if strings.Contains(line, "|") && i+1 < len(lines) && tableSepRe.MatchString(strings.TrimSpace(lines[i+1])) {
			headerCells := splitTableRow(line)
			aligns := parseTableAlignments(lines[i+1], len(headerCells))
			i += 2

			var rows [][]string
			for i < len(lines) {
				rTrim := strings.TrimSpace(lines[i])
				if rTrim == "" || !strings.Contains(rTrim, "|") {
					break
				}
				rows = append(rows, splitTableRow(lines[i]))
				i++
			}

			out.WriteString(`<div class="doc-table-wrap"><table><thead><tr>`)
			var plainRow []string
			for cIdx, cell := range headerCells {
				alignAttr := ""
				if cIdx < len(aligns) && aligns[cIdx] != "" {
					alignAttr = fmt.Sprintf(` style="text-align:%s"`, aligns[cIdx])
				}
				fmt.Fprintf(&out, `<th%s>%s</th>`, alignAttr, renderInline(cell))
				plainRow = append(plainRow, stripInlineMarkdown(cell))
			}
			out.WriteString("</tr></thead><tbody>")
			addPlain(strings.Join(plainRow, " "))

			for _, row := range rows {
				out.WriteString("<tr>")
				plainRow = plainRow[:0]
				for cIdx := 0; cIdx < len(headerCells); cIdx++ {
					cell := ""
					if cIdx < len(row) {
						cell = row[cIdx]
					}
					alignAttr := ""
					if cIdx < len(aligns) && aligns[cIdx] != "" {
						alignAttr = fmt.Sprintf(` style="text-align:%s"`, aligns[cIdx])
					}
					fmt.Fprintf(&out, `<td%s>%s</td>`, alignAttr, renderInline(cell))
					plainRow = append(plainRow, stripInlineMarkdown(cell))
				}
				out.WriteString("</tr>")
				addPlain(strings.Join(plainRow, " "))
			}
			out.WriteString("</tbody></table></div>\n")
			continue
		}

		// Lists (unordered or ordered)
		if unordListRe.MatchString(line) || orderedListRe.MatchString(line) {
			listHTML, listPlain, nextIdx := renderList(lines, i)
			out.WriteString(listHTML)
			addPlain(listPlain)
			i = nextIdx
			continue
		}

		// Paragraph: accumulate contiguous non-block lines
		var paraLines []string
		for i < len(lines) {
			cur := lines[i]
			curTrim := strings.TrimSpace(cur)
			if curTrim == "" ||
				strings.HasPrefix(curTrim, "```") ||
				strings.HasPrefix(curTrim, "~~~") ||
				strings.HasPrefix(curTrim, ">") ||
				headingRe.MatchString(cur) ||
				isHorizontalRule(cur) ||
				unordListRe.MatchString(cur) ||
				orderedListRe.MatchString(cur) ||
				(strings.Contains(cur, "|") && i+1 < len(lines) && tableSepRe.MatchString(strings.TrimSpace(lines[i+1]))) {
				break
			}
			paraLines = append(paraLines, cur)
			i++
		}
		paraText := joinParagraphLines(paraLines)
		fmt.Fprintf(&out, "<p>%s</p>\n", renderInline(paraText))
		addPlain(stripInlineMarkdown(strings.Join(paraLines, " ")))
	}

	return out.String(), plain.String(), headings
}

func renderList(lines []string, start int) (string, string, int) {
	isOrdered := orderedListRe.MatchString(lines[start])
	baseIndent := leadingSpaces(lines[start])

	tag := "ul"
	if isOrdered {
		tag = "ol"
	}

	var out bytes.Buffer
	var plain bytes.Buffer
	fmt.Fprintf(&out, "<%s>\n", tag)

	i := start
	for i < len(lines) {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			// Peek ahead: if next non-blank line continues same list at same indent, keep going
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) && leadingSpaces(lines[j]) == baseIndent && matchesListType(lines[j], isOrdered) {
				i = j
				continue
			}
			break
		}

		indent := leadingSpaces(line)
		if indent < baseIndent {
			break
		}
		if indent == baseIndent {
			itemText, ok := extractListItemText(line, isOrdered)
			if !ok {
				break
			}
			i++
			// Collect continuation lines and nested sublists
			var contLines []string
			var nestedHTML bytes.Buffer
			for i < len(lines) {
				if strings.TrimSpace(lines[i]) == "" {
					// Check if followed by a nested list or indented continuation
					j := i + 1
					for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
						j++
					}
					if j < len(lines) && leadingSpaces(lines[j]) > baseIndent {
						i = j
						continue
					}
					break
				}
				curIndent := leadingSpaces(lines[i])
				if curIndent > baseIndent && (unordListRe.MatchString(lines[i]) || orderedListRe.MatchString(lines[i])) {
					subHTML, subPlain, nextIdx := renderList(lines, i)
					nestedHTML.WriteString(subHTML)
					if subPlain != "" {
						if plain.Len() > 0 {
							plain.WriteByte('\n')
						}
						plain.WriteString(subPlain)
					}
					i = nextIdx
					continue
				}
				if curIndent > baseIndent {
					contLines = append(contLines, strings.TrimSpace(lines[i]))
					i++
					continue
				}
				break
			}
			fullItem := itemText
			if len(contLines) > 0 {
				fullItem = itemText + " " + strings.Join(contLines, " ")
			}
			fmt.Fprintf(&out, "<li>%s", renderInline(fullItem))
			if nestedHTML.Len() > 0 {
				out.WriteByte('\n')
				out.WriteString(nestedHTML.String())
			}
			out.WriteString("</li>\n")
			if plain.Len() > 0 {
				plain.WriteByte('\n')
			}
			plain.WriteString(stripInlineMarkdown(fullItem))
			continue
		}
		break
	}

	fmt.Fprintf(&out, "</%s>\n", tag)
	return out.String(), plain.String(), i
}

func matchesListType(line string, ordered bool) bool {
	if ordered {
		return orderedListRe.MatchString(line)
	}
	return unordListRe.MatchString(line)
}

func extractListItemText(line string, ordered bool) (string, bool) {
	if ordered {
		if m := orderedListRe.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[2]), true
		}
		return "", false
	}
	if m := unordListRe.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[2]), true
	}
	return "", false
}

func leadingSpaces(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 2
		default:
			return n
		}
	}
	return n
}

func joinParagraphLines(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			if strings.HasSuffix(lines[i-1], "  ") {
				b.WriteString("\n")
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString(strings.TrimSpace(l))
	}
	return b.String()
}

func splitTableRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if ch == '`' {
			inCode = !inCode
			cur.WriteByte(ch)
			continue
		}
		if ch == '|' && !inCode {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func parseTableAlignments(sepLine string, colCount int) []string {
	parts := splitTableRow(sepLine)
	aligns := make([]string, colCount)
	for i := 0; i < colCount && i < len(parts); i++ {
		p := strings.TrimSpace(parts[i])
		left := strings.HasPrefix(p, ":")
		right := strings.HasSuffix(p, ":")
		switch {
		case left && right:
			aligns[i] = "center"
		case right:
			aligns[i] = "right"
		case left:
			aligns[i] = "left"
		}
	}
	return aligns
}

func titleCaseCallout(kind string) string {
	switch kind {
	case "tip":
		return "Tip"
	case "important":
		return "Important"
	case "warning":
		return "Warning"
	case "caution":
		return "Caution"
	default:
		return "Note"
	}
}

func slugifyHeading(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '/':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// Inline Markdown rendering with placeholder protection for code spans and links.

var (
	inlineCodeRe   = regexp.MustCompile("`([^`\n]+)`")
	inlineLinkRe   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	inlineBoldRe   = regexp.MustCompile(`\*\*([^\*\n]+?)\*\*`)
	inlineStrikeRe = regexp.MustCompile(`~~([^~\n]+?)~~`)
	inlineItalicRe = regexp.MustCompile(`\*([^\*\n]+?)\*`)
)

func renderInline(text string) string {
	var placeholders []string
	stash := func(val string) string {
		idx := len(placeholders)
		placeholders = append(placeholders, val)
		return fmt.Sprintf("\x00PH%d\x00", idx)
	}

	// 1. Protect inline code spans first
	s := inlineCodeRe.ReplaceAllStringFunc(text, func(m string) string {
		inner := m[1 : len(m)-1]
		return stash("<code>" + html.EscapeString(inner) + "</code>")
	})

	// 2. Protect links [label](href)
	s = inlineLinkRe.ReplaceAllStringFunc(s, func(m string) string {
		parts := inlineLinkRe.FindStringSubmatch(m)
		label := renderInlineEmphasisOnly(parts[1], placeholders)
		href := strings.TrimSpace(parts[2])
		if !isSafeHref(href) {
			return stash(label)
		}
		if strings.HasPrefix(href, "/docs") && !strings.Contains(href, "#") {
			return stash(fmt.Sprintf(`<a href="%s" hx-get="%s" hx-target="#docs-content" hx-push-url="true">%s</a>`,
				html.EscapeString(href), html.EscapeString(href), label))
		}
		if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
			return stash(fmt.Sprintf(`<a href="%s" target="_blank" rel="noopener noreferrer">%s</a>`,
				html.EscapeString(href), label))
		}
		return stash(fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(href), label))
	})

	// 3. Escape remaining HTML
	s = html.EscapeString(s)

	// 4. Hard line breaks
	s = strings.ReplaceAll(s, "\n", "<br/>")

	// 5. Emphasis (bold, strike, italic)
	s = applyEmphasis(s)

	// 6. Restore placeholders (loop once in case links contained code placeholders)
	for pass := 0; pass < 2; pass++ {
		for idx, val := range placeholders {
			token := fmt.Sprintf("\x00PH%d\x00", idx)
			s = strings.ReplaceAll(s, token, val)
		}
	}
	return s
}

func renderInlineEmphasisOnly(s string, placeholders []string) string {
	escaped := html.EscapeString(s)
	escaped = applyEmphasis(escaped)
	for idx, val := range placeholders {
		token := fmt.Sprintf("\x00PH%d\x00", idx)
		escaped = strings.ReplaceAll(escaped, token, val)
	}
	return escaped
}

func applyEmphasis(s string) string {
	s = inlineBoldRe.ReplaceAllString(s, "<strong>$1</strong>")
	s = inlineStrikeRe.ReplaceAllString(s, "<del>$1</del>")
	s = inlineItalicRe.ReplaceAllString(s, "<em>$1</em>")
	return s
}

func isSafeHref(href string) bool {
	lower := strings.ToLower(strings.TrimSpace(href))
	if lower == "" {
		return false
	}
	return strings.HasPrefix(lower, "/") ||
		strings.HasPrefix(lower, "#") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:")
}

func stripInlineMarkdown(s string) string {
	s = inlineLinkRe.ReplaceAllString(s, "$1")
	s = inlineCodeRe.ReplaceAllString(s, "$1")
	s = inlineBoldRe.ReplaceAllString(s, "$1")
	s = inlineStrikeRe.ReplaceAllString(s, "$1")
	s = inlineItalicRe.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}
