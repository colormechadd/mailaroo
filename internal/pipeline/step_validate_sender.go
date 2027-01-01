package pipeline

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"
	"github.com/zaccone/spf"
	"golang.org/x/net/publicsuffix"
)

var mimeAddressParser = &mail.AddressParser{
	WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader},
}

const (
	dnsLookupTimeout     = 5 * time.Second
	maxDKIMVerifications = 5
)

type dkimResult struct {
	Domain string
	Pass   bool
	Err    error
}

func errString(err error) any {
	if err == nil {
		return nil
	}
	return err.Error()
}

// domainsAlign checks RFC 7489 relaxed vs strict domain alignment between
// an authenticated domain (SPF/DKIM) and the RFC 5322 From header domain.
func domainsAlign(authDomain, headerDomain string, mode dmarc.AlignmentMode) bool {
	authDomain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(authDomain)), ".")
	headerDomain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(headerDomain)), ".")
	if authDomain == "" || headerDomain == "" {
		return false
	}
	if strings.EqualFold(authDomain, headerDomain) {
		return true
	}
	if mode == dmarc.AlignmentStrict {
		return false
	}
	authOrg, err1 := publicsuffix.EffectiveTLDPlusOne(authDomain)
	headerOrg, err2 := publicsuffix.EffectiveTLDPlusOne(headerDomain)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(authOrg, headerOrg)
}

// lookupDMARC queries the DMARC policy for domain, falling back to the
// organizational domain per RFC 7489 Section 6.6.3 when no policy is found
// at the exact domain.
func lookupDMARC(ctx context.Context, domain string, lookupTXT func(context.Context, string) ([]string, error)) (*dmarc.Record, bool, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" {
		return nil, false, dmarc.ErrNoPolicy
	}
	if lookupTXT == nil {
		lookupTXT = net.DefaultResolver.LookupTXT
	}

	opts := &dmarc.LookupOptions{
		LookupTXT: func(name string) ([]string, error) {
			lctx, cancel := context.WithTimeout(ctx, dnsLookupTimeout)
			defer cancel()
			return lookupTXT(lctx, name)
		},
	}

	rec, err := dmarc.LookupWithOptions(domain, opts)
	if err == nil {
		return rec, false, nil
	}
	if errors.Is(err, dmarc.ErrNoPolicy) {
		orgDomain, psErr := publicsuffix.EffectiveTLDPlusOne(domain)
		if psErr == nil && !strings.EqualFold(orgDomain, domain) {
			rec, orgErr := dmarc.LookupWithOptions(orgDomain, opts)
			if orgErr == nil {
				return rec, true, nil
			}
			return nil, true, orgErr
		}
	}
	return nil, false, err
}

// ValidateSender performs SPF, DKIM and DMARC checks with alignment
// per RFC 7489. For DMARC to pass, either SPF or DKIM must authenticate
// a domain that aligns with the RFC5322.From header domain.
func ValidateSender(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	envelopeDomain := extractDomain(ictx.FromAddress)
	headerFromDomain, headerFromInvalid := extractHeaderFrom(ictx.RawMessage)

	// 1. SPF Check (handle null envelope sender for bounces/DSNs cleanly)
	var (
		spfPass   bool
		spfDetail map[string]any
	)
	if ictx.FromAddress == "" {
		spfDetail = map[string]any{
			"result":      "none",
			"explanation": "null envelope sender",
			"error":       nil,
		}
	} else {
		spfRes, spfExp, spfErr := spf.CheckHost(ictx.RemoteIP, envelopeDomain, ictx.FromAddress)
		spfPass = (spfRes == spf.Pass)
		spfDetail = map[string]any{
			"result":      spfRes.String(),
			"explanation": spfExp,
			"error":       errString(spfErr),
		}
	}

	// 2. DKIM Check
	dkimStatus, dkimResults, dkimErr := checkDKIM(ctx, ictx.RawMessage)
	dkimPass := (dkimStatus == StatusPass)

	dkimDetail := make([]any, 0, len(dkimResults))
	for _, r := range dkimResults {
		vStatus := "pass"
		if !r.Pass {
			vStatus = "fail"
		}
		dkimDetail = append(dkimDetail, map[string]any{
			"domain": r.Domain,
			"status": vStatus,
			"error":  errString(r.Err),
		})
	}

	results := map[string]any{
		"spf":  spfDetail,
		"dkim": dkimDetail,
	}
	if dkimErr != nil {
		results["dkim_error"] = dkimErr.Error()
	}

	// Reject/quarantine malformed, multi-header, or multi-address RFC 5322 From headers
	// so they cannot bypass DMARC alignment checks.
	if headerFromInvalid != "" {
		results["dmarc"] = map[string]any{
			"status": "invalid_from",
			"error":  headerFromInvalid,
		}
		ictx.Quarantined = true
		ictx.FilterAction = models.FilterActionQuarantine
		return StatusQuarantined, results, nil
	}

	// 3. DMARC Check
	dmarcDomain := headerFromDomain
	if dmarcDomain == "" {
		dmarcDomain = envelopeDomain
	}
	dmarcRecord, usedOrgDomain, dmarcErr := lookupDMARC(ctx, dmarcDomain, nil)
	if dmarcErr == nil && dmarcRecord != nil {
		policy := dmarcRecord.Policy
		if usedOrgDomain && dmarcRecord.SubdomainPolicy != "" {
			policy = dmarcRecord.SubdomainPolicy
		}

		results["dmarc"] = map[string]any{
			"policy":          string(policy),
			"used_org_domain": usedOrgDomain,
			"status":          "found",
		}

		// DMARC alignment: authenticated domain must align with the RFC5322.From domain
		spfAligned := spfPass && domainsAlign(envelopeDomain, dmarcDomain, dmarcRecord.SPFAlignment)
		dkimAligned := false
		for _, r := range dkimResults {
			if r.Pass && domainsAlign(r.Domain, dmarcDomain, dmarcRecord.DKIMAlignment) {
				dkimAligned = true
				break
			}
		}

		if spfAligned || dkimAligned {
			return StatusPass, results, nil
		}

		// Neither SPF nor DKIM aligned — apply DMARC policy
		switch policy {
		case dmarc.PolicyNone:
			return StatusPass, results, nil
		case dmarc.PolicyReject, dmarc.PolicyQuarantine:
			ictx.Quarantined = true
			ictx.FilterAction = models.FilterActionQuarantine
			return StatusQuarantined, results, nil
		default:
			ictx.Quarantined = true
			ictx.FilterAction = models.FilterActionQuarantine
			return StatusQuarantined, results, nil
		}
	}

	if dmarcErr != nil && !errors.Is(dmarcErr, dmarc.ErrNoPolicy) {
		// Fail closed on transient DMARC lookup/parse errors instead of bypassing DMARC.
		results["dmarc"] = map[string]any{
			"status": "error",
			"error":  errString(dmarcErr),
		}
		ictx.Quarantined = true
		ictx.FilterAction = models.FilterActionQuarantine
		return StatusQuarantined, results, nil
	}

	results["dmarc"] = map[string]any{
		"status": "not_found",
		"error":  errString(dmarcErr),
	}

	// No DMARC policy published by the domain — fall back to traditional SPF/DKIM
	// validation so legitimate third-party ESPs (SendGrid, Mailchimp, etc.) sending
	// on behalf of domains without DMARC are not falsely quarantined.
	if spfPass || dkimPass {
		return StatusPass, results, nil
	}

	// Both SPF and DKIM failed with no DMARC policy — conservative quarantine
	ictx.Quarantined = true
	ictx.FilterAction = models.FilterActionQuarantine
	return StatusQuarantined, results, nil
}

func checkDKIM(ctx context.Context, raw []byte) (StepStatus, []dkimResult, error) {
	r := bytes.NewReader(raw)
	verifications, err := dkim.VerifyWithOptions(r, &dkim.VerifyOptions{
		MaxVerifications: maxDKIMVerifications,
		LookupTXT: func(domain string) ([]string, error) {
			lctx, cancel := context.WithTimeout(ctx, dnsLookupTimeout)
			defer cancel()
			return net.DefaultResolver.LookupTXT(lctx, domain)
		},
	})
	if err != nil {
		if errors.Is(err, dkim.ErrTooManySignatures) {
			return StatusFail, nil, err
		}
		return StatusError, nil, err
	}

	status := StatusNone
	results := []dkimResult{}
	for _, v := range verifications {
		pass := v.Err == nil
		if pass {
			status = StatusPass
		} else if status != StatusPass {
			status = StatusFail
		}
		results = append(results, dkimResult{
			Domain: v.Domain,
			Pass:   pass,
			Err:    v.Err,
		})
	}
	return status, results, nil
}

func extractDomain(address string) string {
	if address == "" {
		return ""
	}
	parts := strings.Split(address, "@")
	if len(parts) != 2 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(parts[1]))
}

// extractHeaderFrom parses the RFC 5322 From header from the raw message.
// It returns (domain, "") for a valid single-address From header or when no
// From header is present, and ("", reason) for malformed headers, multiple From
// headers, multi-address From headers, or blank/malformed From headers.
func extractHeaderFrom(raw []byte) (string, string) {
	if len(raw) == 0 {
		return "", ""
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return "", "malformed message headers"
	}
	fromHeaders := msg.Header["From"]
	if len(fromHeaders) == 0 {
		return "", ""
	}
	if len(fromHeaders) > 1 {
		return "", "multiple From headers"
	}
	from := strings.TrimSpace(fromHeaders[0])
	if from == "" {
		return "", "empty From header"
	}
	addrs, err := mimeAddressParser.ParseList(from)
	if err != nil {
		return "", "malformed From header"
	}
	if len(addrs) == 0 {
		return "", "empty From header"
	}
	if len(addrs) > 1 {
		return "", "multiple addresses in From header"
	}
	domain := extractDomain(addrs[0].Address)
	if domain == "" {
		return "", "invalid From address"
	}
	return domain, ""
}
