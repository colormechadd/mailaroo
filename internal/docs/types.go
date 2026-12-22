package docs

import (
	"encoding/json"
	"fmt"
)

// LoadJSON unmarshals a compiled documentation index and initializes runtime lookup maps.
func LoadJSON(data []byte) (*Index, error) {
	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("unmarshal docs index: %w", err)
	}
	idx.initRuntime()
	return &idx, nil
}

// Heading represents a rendered heading anchor within a documentation page.
type Heading struct {
	Level int    `json:"level"`
	ID    string `json:"id"`
	Text  string `json:"text"`
}

// Doc represents a single compiled documentation page.
type Doc struct {
	Slug         string    `json:"slug"`
	Title        string    `json:"title"`
	Section      string    `json:"section"`
	SectionOrder int       `json:"section_order"`
	Order        int       `json:"order"`
	Summary      string    `json:"summary"`
	Keywords     []string  `json:"keywords,omitempty"`
	HTML         string    `json:"html"`
	PlainText    string    `json:"plain_text"`
	Headings     []Heading `json:"headings,omitempty"`
	SourceFile   string    `json:"source_file"`
}

// Posting is a single entry in the build-time inverted search index.
type Posting struct {
	DocIndex int     `json:"d"`
	Weight   float64 `json:"w"`
}

// Index holds all compiled documentation pages and the pre-built inverted search index.
type Index struct {
	Docs     []Doc                `json:"docs"`
	Inverted map[string][]Posting `json:"inverted"`

	bySlug   map[string]int
	sections []Section
}

// Section groups documentation pages for sidebar navigation.
type Section struct {
	Name string
	Docs []*Doc
}

// SearchResult represents a ranked search hit with a highlighted snippet.
type SearchResult struct {
	Doc            *Doc
	Score          float64
	SnippetHTML    string
	MatchedHeading *Heading
}

// initRuntime builds in-memory lookup maps after loading or constructing an Index.
func (idx *Index) initRuntime() {
	idx.bySlug = make(map[string]int, len(idx.Docs))
	idx.sections = nil

	secMap := make(map[string]int)
	for i := range idx.Docs {
		doc := &idx.Docs[i]
		idx.bySlug[doc.Slug] = i

		secName := doc.Section
		if secName == "" {
			secName = "Documentation"
		}
		secIdx, exists := secMap[secName]
		if !exists {
			secIdx = len(idx.sections)
			secMap[secName] = secIdx
			idx.sections = append(idx.sections, Section{Name: secName})
		}
		idx.sections[secIdx].Docs = append(idx.sections[secIdx].Docs, doc)
	}
}

// Get returns the Doc with the given slug, or nil if not found.
func (idx *Index) Get(slug string) *Doc {
	if idx == nil {
		return nil
	}
	if i, ok := idx.bySlug[slug]; ok {
		return &idx.Docs[i]
	}
	return nil
}

// First returns the first documentation page in navigation order, or nil if empty.
func (idx *Index) First() *Doc {
	if idx == nil || len(idx.Docs) == 0 {
		return nil
	}
	return &idx.Docs[0]
}

// Sections returns all documentation sections in navigation order.
func (idx *Index) Sections() []Section {
	if idx == nil {
		return nil
	}
	return idx.sections
}

// PrevNext returns the previous and next docs relative to slug in navigation order.
func (idx *Index) PrevNext(slug string) (prev *Doc, next *Doc) {
	if idx == nil {
		return nil, nil
	}
	i, ok := idx.bySlug[slug]
	if !ok {
		return nil, nil
	}
	if i > 0 {
		prev = &idx.Docs[i-1]
	}
	if i+1 < len(idx.Docs) {
		next = &idx.Docs[i+1]
	}
	return prev, next
}
