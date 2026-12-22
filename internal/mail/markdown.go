package mail

import (
	"bytes"
	"fmt"
	"html"
	"regexp"
	"strings"
)

var (
	mdHeadingRe     = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	mdOrderedListRe = regexp.MustCompile(`^(\s*)\d+\.\s+(.*)$`)
	mdUnordListRe   = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	mdTableSepRe    = regexp.MustCompile(`^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?$`)

	mdInlineCodeRe   = regexp.MustCompile("`([^`\n]+)`")
	mdInlineImgRe    = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)\)`)
	mdInlineLinkRe   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	mdInlineBoldRe   = regexp.MustCompile(`\*\*([^\*\n]+?)\*\*`)
	mdInlineStrikeRe = regexp.MustCompile(`~~([^~\n]+?)~~`)
	mdInlineItalicRe = regexp.MustCompile(`\*([^\*\n]+?)\*`)
)

// RenderMarkdownToHTML converts user-authored Markdown into safe, inline-styled
// HTML suitable for outbound emails and live compose previews.
// Single newlines inside paragraphs become <br> so natural email formatting and
// signatures render as written.
func RenderMarkdownToHTML(md string) string {
	trimmedAll := strings.TrimSpace(md)
	if trimmedAll == "" {
		return ""
	}
	inner := renderEmailMarkdownBlocks(strings.ReplaceAll(md, "\r\n", "\n"))
	return `<div style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.6;color:#1f2937">` + inner + `</div>`
}

func renderEmailMarkdownBlocks(md string) string {
	lines := strings.Split(md, "\n")
	var out bytes.Buffer

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence := trimmed[:3]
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
			fmt.Fprintf(&out, `<pre style="background-color:#f3f4f6;border:1px solid #e5e7eb;border-radius:6px;padding:12px 14px;overflow-x:auto;font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:13px;line-height:1.5;margin:12px 0;color:#111827"><code>%s</code></pre>`, html.EscapeString(code))
			continue
		}

		// Heading
		if m := mdHeadingRe.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			style := emailHeadingStyle(level)
			fmt.Fprintf(&out, `<h%d style="%s">%s</h%d>`, level, style, renderEmailInline(strings.TrimSpace(m[2])), level)
			i++
			continue
		}

		// Horizontal rule
		if isEmailHR(line) {
			out.WriteString(`<hr style="border:0;border-top:1px solid #e5e7eb;margin:16px 0">`)
			i++
			continue
		}

		// Blockquote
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
			inner := renderEmailMarkdownBlocks(strings.Join(qLines, "\n"))
			fmt.Fprintf(&out, `<blockquote style="border-left:3px solid #d1d5db;margin:12px 0;padding:4px 0 4px 14px;color:#4b5563">%s</blockquote>`, inner)
			continue
		}

		// Pipe table
		if strings.Contains(line, "|") && i+1 < len(lines) && mdTableSepRe.MatchString(strings.TrimSpace(lines[i+1])) {
			headerCells := splitEmailTableRow(line)
			aligns := parseEmailTableAligns(lines[i+1], len(headerCells))
			i += 2

			var rows [][]string
			for i < len(lines) {
				rt := strings.TrimSpace(lines[i])
				if rt == "" || !strings.Contains(rt, "|") {
					break
				}
				rows = append(rows, splitEmailTableRow(lines[i]))
				i++
			}

			out.WriteString(`<table style="border-collapse:collapse;width:100%;margin:12px 0;font-size:13px"><thead><tr>`)
			for cIdx, cell := range headerCells {
				align := ""
				if cIdx < len(aligns) && aligns[cIdx] != "" {
					align = ";text-align:" + aligns[cIdx]
				}
				fmt.Fprintf(&out, `<th style="border:1px solid #e5e7eb;background-color:#f9fafb;padding:8px 10px;text-align:left;font-weight:600;color:#374151%s">%s</th>`, align, renderEmailInline(cell))
			}
			out.WriteString(`</tr></thead><tbody>`)
			for _, row := range rows {
				out.WriteString(`<tr>`)
				for cIdx := 0; cIdx < len(headerCells); cIdx++ {
					cell := ""
					if cIdx < len(row) {
						cell = row[cIdx]
					}
					align := ""
					if cIdx < len(aligns) && aligns[cIdx] != "" {
						align = ";text-align:" + aligns[cIdx]
					}
					fmt.Fprintf(&out, `<td style="border:1px solid #e5e7eb;padding:8px 10px;vertical-align:top%s">%s</td>`, align, renderEmailInline(cell))
				}
				out.WriteString(`</tr>`)
			}
			out.WriteString(`</tbody></table>`)
			continue
		}

		// Lists
		if mdUnordListRe.MatchString(line) || mdOrderedListRe.MatchString(line) {
			listHTML, nextIdx := renderEmailList(lines, i)
			out.WriteString(listHTML)
			i = nextIdx
			continue
		}

		// Paragraph (preserving single line breaks as <br>)
		var paraLines []string
		for i < len(lines) {
			cur := lines[i]
			curTrim := strings.TrimSpace(cur)
			if curTrim == "" ||
				strings.HasPrefix(curTrim, "```") ||
				strings.HasPrefix(curTrim, "~~~") ||
				strings.HasPrefix(curTrim, ">") ||
				mdHeadingRe.MatchString(cur) ||
				isEmailHR(cur) ||
				mdUnordListRe.MatchString(cur) ||
				mdOrderedListRe.MatchString(cur) ||
				(strings.Contains(cur, "|") && i+1 < len(lines) && mdTableSepRe.MatchString(strings.TrimSpace(lines[i+1]))) {
				break
			}
			paraLines = append(paraLines, strings.TrimRight(cur, " \t"))
			i++
		}
		var renderedLines []string
		for _, pl := range paraLines {
			renderedLines = append(renderedLines, renderEmailInline(strings.TrimSpace(pl)))
		}
		fmt.Fprintf(&out, `<p style="margin:0 0 12px 0">%s</p>`, strings.Join(renderedLines, "<br>"))
	}

	return out.String()
}

func renderEmailList(lines []string, start int) (string, int) {
	isOrdered := mdOrderedListRe.MatchString(lines[start])
	baseIndent := emailLeadingSpaces(lines[start])

	tag := "ul"
	if isOrdered {
		tag = "ol"
	}

	var out bytes.Buffer
	fmt.Fprintf(&out, `<%s style="margin:8px 0 12px 0;padding-left:24px">`, tag)

	i := start
	for i < len(lines) {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) && emailLeadingSpaces(lines[j]) == baseIndent && matchesEmailListType(lines[j], isOrdered) {
				i = j
				continue
			}
			break
		}

		indent := emailLeadingSpaces(line)
		if indent < baseIndent {
			break
		}
		if indent == baseIndent {
			itemText, ok := extractEmailListItemText(line, isOrdered)
			if !ok {
				break
			}
			i++
			var contLines []string
			var nested bytes.Buffer
			for i < len(lines) {
				if strings.TrimSpace(lines[i]) == "" {
					j := i + 1
					for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
						j++
					}
					if j < len(lines) && emailLeadingSpaces(lines[j]) > baseIndent {
						i = j
						continue
					}
					break
				}
				curIndent := emailLeadingSpaces(lines[i])
				if curIndent > baseIndent && (mdUnordListRe.MatchString(lines[i]) || mdOrderedListRe.MatchString(lines[i])) {
					subHTML, nextIdx := renderEmailList(lines, i)
					nested.WriteString(subHTML)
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
			full := itemText
			if len(contLines) > 0 {
				full = itemText + "\n" + strings.Join(contLines, "\n")
			}
			parts := strings.Split(full, "\n")
			liStyle := "margin:4px 0"
			if !isOrdered && len(parts) > 0 {
				if strings.HasPrefix(parts[0], "[ ] ") {
					liStyle = "margin:4px 0;list-style:none;margin-left:-18px"
					parts[0] = `<span style="color:#9ca3af;margin-right:6px">&#9744;</span>` + renderEmailInline(strings.TrimPrefix(parts[0], "[ ] "))
					for idx := 1; idx < len(parts); idx++ {
						parts[idx] = renderEmailInline(parts[idx])
					}
					fmt.Fprintf(&out, `<li style="%s">%s%s</li>`, liStyle, strings.Join(parts, "<br>"), nested.String())
					continue
				} else if strings.HasPrefix(parts[0], "[x] ") || strings.HasPrefix(parts[0], "[X] ") {
					liStyle = "margin:4px 0;list-style:none;margin-left:-18px"
					parts[0] = `<span style="color:#7e22ce;margin-right:6px">&#9745;</span>` + renderEmailInline(parts[0][4:])
					for idx := 1; idx < len(parts); idx++ {
						parts[idx] = renderEmailInline(parts[idx])
					}
					fmt.Fprintf(&out, `<li style="%s">%s%s</li>`, liStyle, strings.Join(parts, "<br>"), nested.String())
					continue
				}
			}
			for idx := range parts {
				parts[idx] = renderEmailInline(parts[idx])
			}
			fmt.Fprintf(&out, `<li style="%s">%s%s</li>`, liStyle, strings.Join(parts, "<br>"), nested.String())
			continue
		}
		break
	}

	fmt.Fprintf(&out, `</%s>`, tag)
	return out.String(), i
}

func matchesEmailListType(line string, ordered bool) bool {
	if ordered {
		return mdOrderedListRe.MatchString(line)
	}
	return mdUnordListRe.MatchString(line)
}

func extractEmailListItemText(line string, ordered bool) (string, bool) {
	if ordered {
		if m := mdOrderedListRe.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[2]), true
		}
		return "", false
	}
	if m := mdUnordListRe.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[2]), true
	}
	return "", false
}

func emailLeadingSpaces(s string) int {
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

func isEmailHR(line string) bool {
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

func emailHeadingStyle(level int) string {
	switch level {
	case 1:
		return "font-size:22px;font-weight:700;margin:18px 0 10px 0;color:#111827;line-height:1.3"
	case 2:
		return "font-size:18px;font-weight:700;margin:16px 0 8px 0;color:#111827;line-height:1.35"
	case 3:
		return "font-size:15px;font-weight:700;margin:14px 0 6px 0;color:#111827;line-height:1.4"
	default:
		return "font-size:14px;font-weight:700;margin:12px 0 4px 0;color:#374151;line-height:1.4"
	}
}

func splitEmailTableRow(line string) []string {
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

func parseEmailTableAligns(sepLine string, colCount int) []string {
	parts := splitEmailTableRow(sepLine)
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

func renderEmailInline(text string) string {
	var placeholders []string
	stash := func(val string) string {
		idx := len(placeholders)
		placeholders = append(placeholders, val)
		return fmt.Sprintf("\x00PH%d\x00", idx)
	}

	// 1. Inline code spans
	s := mdInlineCodeRe.ReplaceAllStringFunc(text, func(m string) string {
		inner := m[1 : len(m)-1]
		return stash(`<code style="background-color:#f3f4f6;border:1px solid #e5e7eb;border-radius:4px;padding:1px 5px;font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:12.5px;color:#6b21a8">` + html.EscapeString(inner) + `</code>`)
	})

	// 2. Images ![alt](src) — must run before links [label](href)
	s = mdInlineImgRe.ReplaceAllStringFunc(s, func(m string) string {
		parts := mdInlineImgRe.FindStringSubmatch(m)
		alt := strings.TrimSpace(parts[1])
		src := strings.TrimSpace(parts[2])
		if !isSafeEmailImageSrc(src) {
			return stash(html.EscapeString(alt))
		}
		return stash(fmt.Sprintf(`<img src="%s" alt="%s" style="max-width:100%%;height:auto;border-radius:6px;display:block;margin:8px 0">`,
			html.EscapeString(src), html.EscapeString(alt)))
	})

	// 3. Links
	s = mdInlineLinkRe.ReplaceAllStringFunc(s, func(m string) string {
		parts := mdInlineLinkRe.FindStringSubmatch(m)
		label := applyEmailEmphasis(html.EscapeString(parts[1]))
		for idx, val := range placeholders {
			label = strings.ReplaceAll(label, fmt.Sprintf("\x00PH%d\x00", idx), val)
		}
		href := strings.TrimSpace(parts[2])
		if !isSafeEmailHref(href) {
			return stash(label)
		}
		return stash(fmt.Sprintf(`<a href="%s" style="color:#7e22ce;text-decoration:underline" target="_blank" rel="noopener noreferrer">%s</a>`,
			html.EscapeString(href), label))
	})

	// 3. Escape remaining HTML
	s = html.EscapeString(s)

	// 4. Emphasis
	s = applyEmailEmphasis(s)

	// 5. Restore placeholders
	for pass := 0; pass < 2; pass++ {
		for idx, val := range placeholders {
			s = strings.ReplaceAll(s, fmt.Sprintf("\x00PH%d\x00", idx), val)
		}
	}
	return s
}

func applyEmailEmphasis(s string) string {
	s = mdInlineBoldRe.ReplaceAllString(s, "<strong>$1</strong>")
	s = mdInlineStrikeRe.ReplaceAllString(s, "<s>$1</s>")
	s = mdInlineItalicRe.ReplaceAllString(s, "<em>$1</em>")
	return s
}

func isSafeEmailHref(href string) bool {
	lower := strings.ToLower(strings.TrimSpace(href))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:")
}

var safeCIDRe = regexp.MustCompile(`^[A-Za-z0-9._@+-]+$`)

func isSafeEmailImageSrc(src string) bool {
	trimmed := strings.TrimSpace(src)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	if strings.HasPrefix(lower, "cid:") {
		id := trimmed[4:]
		return len(id) > 0 && len(id) <= 200 && safeCIDRe.MatchString(id)
	}
	return false
}
