package web

import (
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/a-h/templ"
	"github.com/colormechadd/mailaroo/internal/docs"
	"github.com/colormechadd/mailaroo/internal/docs/embedded"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/csrf"
)

func (s *Server) docsIndex() *docs.Index {
	if s.Docs != nil {
		return s.Docs
	}
	idx, err := embedded.Default()
	if err != nil {
		s.logger.Error("failed to load embedded documentation index", "error", err)
		return &docs.Index{}
	}
	return idx
}

func (s *Server) renderDocs(w http.ResponseWriter, r *http.Request, user *models.User, sections []docs.Section, activeSlug string, searchQuery string, content templ.Component, title string) {
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		content.Render(r.Context(), w)
		templates.DocsSidebarNav(sections, activeSlug, true).Render(r.Context(), w)
		if title != "" {
			fmt.Fprintf(w, "<title>%s - MAILAROO Docs</title>", html.EscapeString(title))
		}
		return
	}
	templates.DocsDashboard(user, sections, activeSlug, searchQuery, content, csrf.Token(r), title).Render(r.Context(), w)
}

func (s *Server) handleDocsIndex(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	idx := s.docsIndex()
	doc := idx.Get("overview")
	if doc == nil {
		doc = idx.First()
	}
	if doc == nil {
		w.WriteHeader(http.StatusNotFound)
		s.renderDocs(w, r, user, idx.Sections(), "", "", templates.DocsNotFound(""), "Not Found")
		return
	}
	prev, next := idx.PrevNext(doc.Slug)
	s.renderDocs(w, r, user, idx.Sections(), doc.Slug, "", templates.DocsArticle(doc, prev, next), doc.Title)
}

func (s *Server) handleDocsSearch(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	idx := s.docsIndex()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		s.handleDocsIndex(w, r)
		return
	}
	results := idx.Search(q, 20)
	title := fmt.Sprintf("Search: %s", q)
	s.renderDocs(w, r, user, idx.Sections(), "", q, templates.DocsSearchResults(q, results), title)
}

func (s *Server) handleDocsPage(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	idx := s.docsIndex()
	slug := strings.Trim(chi.URLParam(r, "*"), "/")
	if slug == "" {
		s.handleDocsIndex(w, r)
		return
	}
	doc := idx.Get(slug)
	if doc == nil {
		w.WriteHeader(http.StatusNotFound)
		s.renderDocs(w, r, user, idx.Sections(), "", "", templates.DocsNotFound(slug), "Not Found")
		return
	}
	prev, next := idx.PrevNext(doc.Slug)
	s.renderDocs(w, r, user, idx.Sections(), doc.Slug, "", templates.DocsArticle(doc, prev, next), doc.Title)
}
