package docs

import (
	"fmt"
	"html"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

var defaultSectionOrder = map[string]int{
	"Getting Started": 1,
	"Using Mailaroo":  2,
	"Administration":  3,
	"Reference":       4,
}

var stopwords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "for": true,
	"of": true, "in": true, "on": true, "at": true, "by": true, "as": true,
	"is": true, "be": true, "are": true, "was": true, "were": true, "been": true,
	"it": true, "its": true, "this": true, "that": true, "these": true, "those": true,
	"with": true, "from": true, "into": true, "than": true, "then": true,
	"have": true, "has": true, "had": true, "not": true, "but": true,
	"you": true, "your": true, "can": true, "will": true, "may": true,
	"all": true, "any": true, "each": true, "also": true, "only": true,
	"when": true, "what": true, "which": true, "where": true, "how": true,
	"they": true, "them": true, "their": true, "there": true, "more": true,
	"some": true, "such": true, "very": true, "just": true, "about": true,
}

// Tokenize splits text into normalized lowercase search tokens.
// Identifiers like MAILAROO_DKIM_ENCRYPTION_KEY are split on underscores/punctuation
// so both parts and compound queries match reliably.
func Tokenize(text string) []string {
	var tokens []string
	var cur strings.Builder

	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := cur.String()
		cur.Reset()
		if len(tok) < 2 {
			return
		}
		if stopwords[tok] {
			return
		}
		tokens = append(tokens, tok)
	}

	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

// BuildIndex parses all Markdown files under srcDir, renders HTML, and builds
// a deterministic inverted search index ready to be serialized at build time.
func BuildIndex(srcDir string) (*Index, error) {
	var docs []Doc
	seenSlugs := make(map[string]string)

	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		fm, body, err := ParseFrontmatter(raw)
		if err != nil {
			return fmt.Errorf("parse frontmatter %s: %w", path, err)
		}

		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			rel = d.Name()
		}
		relSlash := filepath.ToSlash(rel)

		slug := strings.Trim(fm.Slug, "/")
		if slug == "" {
			slug = strings.TrimSuffix(relSlash, filepath.Ext(relSlash))
		}
		if prevFile, dup := seenSlugs[slug]; dup {
			return fmt.Errorf("duplicate doc slug %q in %s and %s", slug, prevFile, relSlash)
		}
		seenSlugs[slug] = relSlash

		renderedHTML, plainText, headings := RenderMarkdown(body)

		title := strings.TrimSpace(fm.Title)
		if title == "" {
			for _, h := range headings {
				if h.Level == 1 {
					title = h.Text
					break
				}
			}
		}
		if title == "" {
			title = slug
		}

		section := strings.TrimSpace(fm.Section)
		if section == "" {
			section = "Documentation"
		}
		secOrder := fm.SectionOrder
		if secOrder == 0 {
			if o, ok := defaultSectionOrder[section]; ok {
				secOrder = o
			} else {
				secOrder = 50
			}
		}

		summary := strings.TrimSpace(fm.Summary)
		if summary == "" {
			summary = firstSentence(plainText, 180)
		}

		docs = append(docs, Doc{
			Slug:         slug,
			Title:        title,
			Section:      section,
			SectionOrder: secOrder,
			Order:        fm.Order,
			Summary:      summary,
			Keywords:     fm.Keywords,
			HTML:         renderedHTML,
			PlainText:    plainText,
			Headings:     headings,
			SourceFile:   relSlash,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(docs, func(i, j int) bool {
		if docs[i].SectionOrder != docs[j].SectionOrder {
			return docs[i].SectionOrder < docs[j].SectionOrder
		}
		if docs[i].Section != docs[j].Section {
			return docs[i].Section < docs[j].Section
		}
		if docs[i].Order != docs[j].Order {
			return docs[i].Order < docs[j].Order
		}
		return docs[i].Title < docs[j].Title
	})

	inverted := buildInvertedIndex(docs)

	idx := &Index{
		Docs:     docs,
		Inverted: inverted,
	}
	idx.initRuntime()
	return idx, nil
}

func buildInvertedIndex(docs []Doc) map[string][]Posting {
	// Collect field-weighted term frequencies per doc
	docTermWeights := make([]map[string]float64, len(docs))
	docFreq := make(map[string]int)

	addField := func(weights map[string]float64, text string, fieldBoost float64) {
		counts := make(map[string]int)
		for _, tok := range Tokenize(text) {
			counts[tok]++
		}
		for tok, c := range counts {
			// Sublinear TF scaling so repeated words in long articles don't drown out focused ones
			weights[tok] += fieldBoost * (1.0 + math.Log(float64(c)))
		}
	}

	for i, d := range docs {
		w := make(map[string]float64)
		addField(w, d.Title, 8.0)
		addField(w, d.Slug, 4.0)
		addField(w, strings.Join(d.Keywords, " "), 6.0)
		addField(w, d.Summary, 3.0)
		for _, h := range d.Headings {
			addField(w, h.Text, 4.0)
		}
		addField(w, d.PlainText, 1.0)
		docTermWeights[i] = w

		for tok := range w {
			docFreq[tok]++
		}
	}

	numDocs := float64(len(docs))
	inverted := make(map[string][]Posting, len(docFreq))
	for i, w := range docTermWeights {
		for tok, rawWeight := range w {
			idf := math.Log(1.0 + (numDocs+1.0)/(float64(docFreq[tok])+0.5))
			score := math.Round(rawWeight*idf*1000) / 1000
			inverted[tok] = append(inverted[tok], Posting{
				DocIndex: i,
				Weight:   score,
			})
		}
	}

	for tok := range inverted {
		sort.Slice(inverted[tok], func(a, b int) bool {
			return inverted[tok][a].DocIndex < inverted[tok][b].DocIndex
		})
	}
	return inverted
}

// Search queries the pre-built inverted index and returns ranked SearchResults.
// Supports exact token matches, prefix matches (for live-as-you-type search),
// multi-term coverage boosting, exact phrase boosts, and highlighted snippets.
func (idx *Index) Search(query string, limit int) []SearchResult {
	if idx == nil || len(idx.Docs) == 0 {
		return nil
	}
	qTrim := strings.TrimSpace(query)
	if qTrim == "" {
		return nil
	}
	qLower := strings.ToLower(qTrim)
	tokens := Tokenize(qTrim)
	if len(tokens) == 0 {
		// Fall back to literal lowercase substring if query was only short/stopword chars
		if len(qLower) > 0 {
			tokens = []string{qLower}
		} else {
			return nil
		}
	}

	// Deduplicate query tokens preserving order
	uniqueTokens := make([]string, 0, len(tokens))
	seen := make(map[string]bool, len(tokens))
	for _, t := range tokens {
		if !seen[t] {
			seen[t] = true
			uniqueTokens = append(uniqueTokens, t)
		}
	}

	scores := make(map[int]float64)
	matchedTerms := make(map[int]int)

	for _, qt := range uniqueTokens {
		docBestForTerm := make(map[int]float64)

		// Exact token lookup in inverted index
		if postings, ok := idx.Inverted[qt]; ok {
			for _, p := range postings {
				docBestForTerm[p.DocIndex] = p.Weight
			}
		}

		// Prefix match in inverted index (great for incremental typing)
		if len(qt) >= 2 {
			for term, postings := range idx.Inverted {
				if term == qt || !strings.HasPrefix(term, qt) {
					continue
				}
				for _, p := range postings {
					w := p.Weight * 0.7
					if w > docBestForTerm[p.DocIndex] {
						docBestForTerm[p.DocIndex] = w
					}
				}
			}
		}

		for docIdx, w := range docBestForTerm {
			scores[docIdx] += w
			matchedTerms[docIdx]++
		}
	}

	// Apply multi-term coverage bonus & exact phrase boost
	results := make([]SearchResult, 0, len(scores))
	for docIdx, score := range scores {
		doc := &idx.Docs[docIdx]

		if len(uniqueTokens) > 1 {
			coverage := float64(matchedTerms[docIdx]) / float64(len(uniqueTokens))
			score *= (0.5 + 0.5*coverage)
			if matchedTerms[docIdx] == len(uniqueTokens) {
				score *= 1.35
			}
		}

		if strings.Contains(strings.ToLower(doc.Title), qLower) {
			score += 15.0
		} else if strings.Contains(strings.ToLower(doc.Summary), qLower) {
			score += 6.0
		} else if strings.Contains(strings.ToLower(doc.PlainText), qLower) {
			score += 3.0
		}

		matchedHeading := findBestHeading(doc.Headings, uniqueTokens, qLower)
		snippet := buildSnippetHTML(doc.PlainText, doc.Summary, uniqueTokens)

		results = append(results, SearchResult{
			Doc:            doc,
			Score:          score,
			SnippetHTML:    snippet,
			MatchedHeading: matchedHeading,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].Doc.SectionOrder != results[j].Doc.SectionOrder {
			return results[i].Doc.SectionOrder < results[j].Doc.SectionOrder
		}
		return results[i].Doc.Order < results[j].Doc.Order
	})

	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results
}

func findBestHeading(headings []Heading, tokens []string, qLower string) *Heading {
	var best *Heading
	bestHits := 0
	for i := range headings {
		h := &headings[i]
		if h.Level < 2 {
			continue
		}
		hLower := strings.ToLower(h.Text)
		if strings.Contains(hLower, qLower) {
			return h
		}
		hits := 0
		for _, tok := range tokens {
			if strings.Contains(hLower, tok) {
				hits++
			}
		}
		if hits > bestHits {
			bestHits = hits
			best = h
		}
	}
	return best
}

func buildSnippetHTML(plainText, summary string, tokens []string) string {
	clean := collapseWhitespace(plainText)
	if clean == "" {
		clean = collapseWhitespace(summary)
	}
	if clean == "" {
		return ""
	}

	lower := strings.ToLower(clean)
	bestPos := -1
	for _, tok := range tokens {
		if pos := strings.Index(lower, tok); pos != -1 {
			if bestPos == -1 || pos < bestPos {
				bestPos = pos
			}
		}
	}

	const maxLen = 200
	start := 0
	if bestPos > 60 {
		start = bestPos - 60
		// Snap forward to a word boundary
		if sp := strings.IndexByte(clean[start:], ' '); sp != -1 && sp < 20 {
			start += sp + 1
		}
	}
	end := start + maxLen
	if end > len(clean) {
		end = len(clean)
	} else {
		// Snap backward to a word boundary
		if sp := strings.LastIndexByte(clean[start:end], ' '); sp > maxLen/2 {
			end = start + sp
		}
	}

	excerpt := clean[start:end]
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(clean) {
		suffix = "…"
	}

	return prefix + highlightTokensHTML(excerpt, tokens) + suffix
}

func highlightTokensHTML(text string, tokens []string) string {
	if len(tokens) == 0 {
		return html.EscapeString(text)
	}

	// Highlight word-by-word so HTML escaping stays completely safe
	var out strings.Builder
	i := 0
	for i < len(text) {
		// Copy non-alphanumeric separator bytes verbatim (HTML-escaped)
		start := i
		for i < len(text) && !isASCIIAlphaNum(text[i]) {
			i++
		}
		if i > start {
			out.WriteString(html.EscapeString(text[start:i]))
		}
		if i >= len(text) {
			break
		}
		wStart := i
		for i < len(text) && isASCIIAlphaNum(text[i]) {
			i++
		}
		word := text[wStart:i]
		wLower := strings.ToLower(word)
		matched := false
		for _, tok := range tokens {
			if tok != "" && strings.HasPrefix(wLower, tok) {
				matched = true
				break
			}
		}
		if matched {
			out.WriteString("<mark>")
			out.WriteString(html.EscapeString(word))
			out.WriteString("</mark>")
		} else {
			out.WriteString(html.EscapeString(word))
		}
	}
	return out.String()
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func firstSentence(plain string, maxLen int) string {
	clean := collapseWhitespace(plain)
	if len(clean) <= maxLen {
		return clean
	}
	cut := clean[:maxLen]
	if sp := strings.LastIndexByte(cut, ' '); sp > maxLen/2 {
		cut = cut[:sp]
	}
	return cut + "…"
}
