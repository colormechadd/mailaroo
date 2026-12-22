package web

import (
	"fmt"
	"net/http"

	"github.com/colormechadd/mailaroo/pkg/models"
)

func (s *Server) handleAdminRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
}

func redirectAdmin(w http.ResponseWriter, r *http.Request, dest string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", dest)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func activeDomains(keys []models.DKIMKey) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		if k.IsActive && !seen[k.Domain] {
			seen[k.Domain] = true
			out = append(out, k.Domain)
		}
	}
	return out
}

func (s *Server) domainDNSRecords() (mxRecord, spfRecord string) {
	smtpDomain := s.Config.SMTP.Domain
	return smtpDomain + ".", fmt.Sprintf("v=spf1 mx include:%s ~all", smtpDomain)
}
