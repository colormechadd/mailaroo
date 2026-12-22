package dns

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// CheckResult holds the outcome of a single DNS verification check.
type CheckResult struct {
	Passed   bool
	Found    string
	Expected string
}

var externalIPClient = &http.Client{
	Timeout: 5 * time.Second,
}

// CheckMX verifies that domain has an MX record pointing at smtpDomain (or a subdomain of it).
func CheckMX(ctx context.Context, domain, smtpDomain string) CheckResult {
	resolver := net.DefaultResolver
	mxRecords, err := resolver.LookupMX(ctx, domain)
	if err != nil || len(mxRecords) == 0 {
		return CheckResult{Expected: smtpDomain}
	}
	for _, mx := range mxRecords {
		host := strings.TrimSuffix(mx.Host, ".")
		if host == smtpDomain || strings.HasSuffix(host, "."+smtpDomain) {
			return CheckResult{Passed: true, Found: fmt.Sprintf("MX %d %s", mx.Pref, mx.Host)}
		}
	}
	found := fmt.Sprintf("%s (priority %d)", mxRecords[0].Host, mxRecords[0].Pref)
	return CheckResult{Found: found, Expected: smtpDomain}
}

// CheckSPF verifies that domain publishes an SPF TXT record authorizing this server's IP.
func CheckSPF(ctx context.Context, domain, smtpDomain string) CheckResult {
	expected := fmt.Sprintf("v=spf1 mx include:%s ~all", smtpDomain)
	resolver := net.DefaultResolver

	serverIPs := resolveServerIPs(ctx, smtpDomain)

	txts, err := resolver.LookupTXT(ctx, domain)
	if err != nil {
		return CheckResult{Expected: expected}
	}
	var spfRecord string
	for _, txt := range txts {
		if strings.HasPrefix(txt, "v=spf1") {
			spfRecord = txt
			break
		}
	}
	if spfRecord == "" {
		return CheckResult{Expected: expected}
	}
	if len(serverIPs) > 0 && SPFAuthorizes(ctx, resolver, domain, spfRecord, serverIPs, 0) {
		return CheckResult{Passed: true, Found: spfRecord}
	}
	return CheckResult{Found: spfRecord, Expected: expected}
}

// resolveServerIPs returns the server's public IPs using an external service,
// falling back to DNS resolution of smtpDomain.
func resolveServerIPs(ctx context.Context, smtpDomain string) []string {
	ips := fetchExternalIP(ctx)
	if len(ips) > 0 {
		return ips
	}
	ips, _ = net.DefaultResolver.LookupHost(ctx, smtpDomain)
	return ips
}

// fetchExternalIP queries a public service to determine the server's external IP.
func fetchExternalIP(ctx context.Context) []string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://icanhazip.com", nil)
	if err != nil {
		return nil
	}
	resp, err := externalIPClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return nil
	}
	ip := strings.TrimSpace(string(body))
	if net.ParseIP(ip) == nil {
		return nil
	}
	return []string{ip}
}

// CheckDKIM verifies that selector._domainkey.domain publishes a DKIM TXT record matching expectedValue.
func CheckDKIM(ctx context.Context, domain, selector, expectedValue string) CheckResult {
	dkimHost := selector + "._domainkey." + domain
	resolver := net.DefaultResolver
	txts, err := resolver.LookupTXT(ctx, dkimHost)
	if err != nil || len(txts) == 0 {
		return CheckResult{Expected: expectedValue}
	}
	full := strings.Join(txts, "")
	if strings.Contains(full, "v=DKIM1") {
		pubKeyStart := strings.Index(expectedValue, "p=")
		foundStart := strings.Index(full, "p=")
		if pubKeyStart >= 0 && foundStart >= 0 {
			expectedPub := expectedValue[pubKeyStart:]
			foundPub := full[foundStart:]
			if expectedPub == foundPub {
				return CheckResult{Passed: true, Found: truncateDKIM(full)}
			}
		}
		return CheckResult{Found: truncateDKIM(full), Expected: truncateDKIM(expectedValue)}
	}
	return CheckResult{Found: full, Expected: expectedValue}
}

func truncateDKIM(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}
