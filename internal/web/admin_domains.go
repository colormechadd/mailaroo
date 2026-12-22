package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/dns"
	"github.com/colormechadd/mailaroo/internal/outbound"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/csrf"
)

func toTemplateDNSResult(res dns.CheckResult) templates.DNSCheckResult {
	return templates.DNSCheckResult{
		Passed:   res.Passed,
		Found:    res.Found,
		Expected: res.Expected,
	}
}

func (s *Server) handleAdminDomainList(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	keys, err := s.AdminDB.ListDKIMKeys(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list DKIM keys", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	s.renderAdmin(w, r, user, "domains", templates.AdminDomainList(keys, csrf.Token(r)), "Domains")
}

func (s *Server) handleAdminDomainCreate(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if len(s.DKIMEncKey) == 0 {
		http.Error(w, "DKIM encryption key not configured", http.StatusInternalServerError)
		return
	}
	domain := strings.ToLower(strings.TrimSpace(r.FormValue("domain")))
	if domain == "" {
		http.Error(w, "Domain required", http.StatusBadRequest)
		return
	}
	der, err := outbound.GenerateKeyDER()
	if err != nil {
		s.logger.Error("admin: failed to generate DKIM key", "domain", domain, "error", err)
		http.Error(w, "Failed to generate key", http.StatusInternalServerError)
		return
	}
	encrypted, err := outbound.EncryptKey(der, s.DKIMEncKey)
	if err != nil {
		s.logger.Error("admin: failed to encrypt DKIM key", "error", err)
		http.Error(w, "Failed to encrypt key", http.StatusInternalServerError)
		return
	}
	key := &models.DKIMKey{
		ID:       uuid.Must(uuid.NewV7()),
		Domain:   domain,
		Selector: "mailaroo",
		KeyData:  encrypted,
		IsActive: true,
	}
	if err := s.AdminDB.InsertDKIMKey(r.Context(), key); err != nil {
		s.logger.Error("admin: failed to insert DKIM key", "domain", domain, "error", err)
		http.Error(w, "Failed to save key", http.StatusInternalServerError)
		return
	}
	dnsValue, err := outbound.DERToDNSValue(der)
	if err != nil {
		s.logger.Error("admin: failed to derive DNS value", "error", err)
		http.Error(w, "Failed to derive DNS value", http.StatusInternalServerError)
		return
	}
	mxRecord, spfRecord := s.domainDNSRecords()
	s.renderAdmin(w, r, user, "domains", templates.AdminDomainDNS(domain, key.Selector, mxRecord, spfRecord, dnsValue, csrf.Token(r), nil), domain+" DNS")
}

func (s *Server) handleAdminDomainDNS(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if len(s.DKIMEncKey) == 0 {
		http.Error(w, "DKIM encryption key not configured", http.StatusInternalServerError)
		return
	}
	domain := chi.URLParam(r, "domain")
	key, err := s.AdminDB.GetActiveDKIMKey(r.Context(), domain, nil)
	if err != nil {
		http.Error(w, "Domain not found", http.StatusNotFound)
		return
	}
	der, err := outbound.DecryptKey(key.KeyData, s.DKIMEncKey)
	if err != nil {
		s.logger.Error("admin: failed to decrypt DKIM key", "domain", domain, "error", err)
		http.Error(w, "Failed to read key", http.StatusInternalServerError)
		return
	}
	dnsValue, err := outbound.DERToDNSValue(der)
	if err != nil {
		s.logger.Error("admin: failed to derive DNS value", "error", err)
		http.Error(w, "Failed to derive DNS value", http.StatusInternalServerError)
		return
	}
	mxRecord, spfRecord := s.domainDNSRecords()
	s.renderAdmin(w, r, user, "domains", templates.AdminDomainDNS(domain, key.Selector, mxRecord, spfRecord, dnsValue, csrf.Token(r), nil), domain+" DNS")
}

func (s *Server) handleAdminDomainVerify(w http.ResponseWriter, r *http.Request) {
	if len(s.DKIMEncKey) == 0 {
		http.Error(w, "DKIM encryption key not configured", http.StatusInternalServerError)
		return
	}
	domain := chi.URLParam(r, "domain")
	key, err := s.AdminDB.GetActiveDKIMKey(r.Context(), domain, nil)
	if err != nil {
		http.Error(w, "Domain not found", http.StatusNotFound)
		return
	}
	der, err := outbound.DecryptKey(key.KeyData, s.DKIMEncKey)
	if err != nil {
		http.Error(w, "Failed to read key", http.StatusInternalServerError)
		return
	}
	expectedDKIM, err := outbound.DERToDNSValue(der)
	if err != nil {
		http.Error(w, "Failed to derive DNS value", http.StatusInternalServerError)
		return
	}
	smtpDomain := s.Config.SMTP.Domain

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mx := toTemplateDNSResult(dns.CheckMX(ctx, domain, smtpDomain))
	spf := toTemplateDNSResult(dns.CheckSPF(ctx, domain, smtpDomain))
	dkim := toTemplateDNSResult(dns.CheckDKIM(ctx, domain, key.Selector, expectedDKIM))

	results := &[3]templates.DNSCheckResult{mx, spf, dkim}
	user := userFromContext(r)
	mxRecord, spfRecord := s.domainDNSRecords()
	s.renderAdmin(w, r, user, "domains", templates.AdminDomainDNS(domain, key.Selector, mxRecord, spfRecord, expectedDKIM, csrf.Token(r), results), domain+" DNS")
}

func (s *Server) handleAdminDomainRotate(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if len(s.DKIMEncKey) == 0 {
		http.Error(w, "DKIM encryption key not configured", http.StatusInternalServerError)
		return
	}
	domain := chi.URLParam(r, "domain")
	existing, err := s.AdminDB.GetActiveDKIMKey(r.Context(), domain, nil)
	if err != nil {
		http.Error(w, "Domain not found", http.StatusNotFound)
		return
	}
	der, err := outbound.GenerateKeyDER()
	if err != nil {
		s.logger.Error("admin: failed to generate new DKIM key", "domain", domain, "error", err)
		http.Error(w, "Failed to generate key", http.StatusInternalServerError)
		return
	}
	encrypted, err := outbound.EncryptKey(der, s.DKIMEncKey)
	if err != nil {
		http.Error(w, "Failed to encrypt key", http.StatusInternalServerError)
		return
	}
	if err := s.AdminDB.UpdateDKIMKeyData(r.Context(), existing.ID, encrypted); err != nil {
		s.logger.Error("admin: failed to update DKIM key", "domain", domain, "error", err)
		http.Error(w, "Failed to update key", http.StatusInternalServerError)
		return
	}
	dnsValue, err := outbound.DERToDNSValue(der)
	if err != nil {
		http.Error(w, "Failed to derive DNS value", http.StatusInternalServerError)
		return
	}
	mxRecord, spfRecord := s.domainDNSRecords()
	s.renderAdmin(w, r, user, "domains", templates.AdminDomainDNS(domain, existing.Selector, mxRecord, spfRecord, dnsValue, csrf.Token(r), nil), domain+" DNS")
}
