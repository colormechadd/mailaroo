package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/templates"
)

func (s *Server) handleAdminConfiguration(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	view := s.buildAdminConfigView()
	s.renderAdmin(w, r, user, "configuration", templates.AdminConfiguration(view), "Configuration")
}

func (s *Server) buildAdminConfigView() templates.AdminConfigView {
	cfg := s.Config

	// --- Database ---
	dialect := db.DetectDialect(cfg.DatabaseURL)
	isSQLite := dialect == db.DialectSQLite
	dbActiveLabel := "PostgreSQL"
	if isSQLite {
		dbActiveLabel = "SQLite (Embedded)"
	}
	dbRedacted := redactDatabaseURL(cfg.DatabaseURL)

	// --- Storage ---
	storageType := strings.ToLower(strings.TrimSpace(cfg.StorageType))
	if storageType == "" {
		storageType = "local"
	}
	storageLabel := "Local Disk"
	storageDetail := cfg.LocalStorage.BasePath
	switch storageType {
	case "s3":
		storageLabel = "Amazon S3 / Compatible"
		parts := []string{}
		if cfg.S3Storage.Bucket != "" {
			parts = append(parts, "bucket="+cfg.S3Storage.Bucket)
		}
		if cfg.S3Storage.Region != "" {
			parts = append(parts, "region="+cfg.S3Storage.Region)
		}
		if cfg.S3Storage.Endpoint != "" {
			parts = append(parts, "endpoint="+cfg.S3Storage.Endpoint)
		}
		if cfg.S3Storage.Prefix != "" {
			parts = append(parts, "prefix="+cfg.S3Storage.Prefix)
		}
		storageDetail = strings.Join(parts, " · ")
	case "gcs":
		storageLabel = "Google Cloud Storage"
		parts := []string{}
		if cfg.GCSStorage.Bucket != "" {
			parts = append(parts, "bucket="+cfg.GCSStorage.Bucket)
		}
		if cfg.GCSStorage.Prefix != "" {
			parts = append(parts, "prefix="+cfg.GCSStorage.Prefix)
		}
		storageDetail = strings.Join(parts, " · ")
	}

	// --- Compression ---
	comp := strings.ToLower(strings.TrimSpace(cfg.Compression))
	if comp == "" {
		comp = "none"
	}
	compLabel := map[string]string{
		"none": "None",
		"zstd": "Zstandard (zstd)",
		"gzip": "Gzip",
	}[comp]
	if compLabel == "" {
		compLabel = comp
	}

	// --- Outbound Delivery ---
	relayConfigured := strings.TrimSpace(cfg.SMTP.Relay) != ""
	outboundLabel := "Direct MX"
	outboundDetail := ""
	if relayConfigured {
		outboundLabel = "Smarthost Relay"
		outboundDetail = cfg.SMTP.Relay
	}

	// --- Spam (rspamd) ---
	rspamdConfigured := strings.TrimSpace(cfg.Spam.RspamdURL) != ""
	rspamdLabel := "Built-in Only"
	rspamdDetail := ""
	if rspamdConfigured {
		rspamdLabel = "rspamd Enabled"
		rspamdDetail = redactURLCredentials(cfg.Spam.RspamdURL)
	}

	// --- AI Classifier ---
	classifierType := strings.ToLower(strings.TrimSpace(cfg.Classifier.Type))
	classifierLabel := "Disabled"
	classifierDetail := ""
	switch classifierType {
	case "openai":
		classifierLabel = "OpenAI"
	case "claude":
		classifierLabel = "Claude (Anthropic)"
	case "gemini":
		classifierLabel = "Gemini (Google)"
	case "deepseek":
		classifierLabel = "DeepSeek"
	case "jev":
		classifierLabel = "Jev (TypeSafe AI)"
	default:
		if classifierType != "" {
			classifierLabel = classifierType
		}
	}
	if classifierType != "" {
		parts := []string{}
		if cfg.Classifier.Model != "" {
			parts = append(parts, "model="+cfg.Classifier.Model)
		} else {
			parts = append(parts, "model=(provider default)")
		}
		if cfg.Classifier.URL != "" {
			parts = append(parts, "url="+cfg.Classifier.URL)
		}
		classifierDetail = strings.Join(parts, " · ")
	}

	optionCards := []templates.ConfigOptionCard{
		{
			Title:        "Database Engine",
			EnvVar:       "MAILAROO_DATABASE_URL",
			ActiveLabel:  dbActiveLabel,
			ActiveDetail: dbRedacted,
			Choices: []templates.ConfigChoice{
				{
					Label:       "SQLite (Embedded)",
					Value:       "sqlite://./data/mailaroo.db",
					Description: "Zero-dependency pure-Go SQLite with WAL mode & FTS5 search. Default for single-binary deployments.",
					Active:      isSQLite,
				},
				{
					Label:       "PostgreSQL 18",
					Value:       "postgres://user:pass@host:5432/mailaroo",
					Description: "External PostgreSQL database with GIN tsvector search and SKIP LOCKED job claiming for scale-out workloads.",
					Active:      !isSQLite,
				},
			},
		},
		{
			Title:        "Blob Storage Backend",
			EnvVar:       "MAILAROO_STORAGE_TYPE",
			ActiveLabel:  storageLabel,
			ActiveDetail: storageDetail,
			Choices: []templates.ConfigChoice{
				{
					Label:       "Local Filesystem",
					Value:       "local",
					Description: "Stores raw emails and attachments on local disk (MAILAROO_LOCAL_STORAGE_BASE_PATH).",
					Active:      storageType == "local",
				},
				{
					Label:       "Amazon S3 / MinIO",
					Value:       "s3",
					Description: "Stores blobs in S3 or any S3-compatible object store (MAILAROO_S3_STORAGE_*).",
					Active:      storageType == "s3",
				},
				{
					Label:       "Google Cloud Storage",
					Value:       "gcs",
					Description: "Stores blobs in a GCS bucket using Application Default Credentials (MAILAROO_GCS_STORAGE_*).",
					Active:      storageType == "gcs",
				},
			},
		},
		{
			Title:       "Blob Compression",
			EnvVar:      "MAILAROO_COMPRESSION",
			ActiveLabel: compLabel,
			Choices: []templates.ConfigChoice{
				{
					Label:       "None",
					Value:       "none",
					Description: "Stores uncompressed messages and attachments with zero CPU overhead.",
					Active:      comp == "none",
				},
				{
					Label:       "Zstandard",
					Value:       "zstd",
					Description: "Fast modern compression with strong space savings for raw emails and attachments.",
					Active:      comp == "zstd",
				},
				{
					Label:       "Gzip",
					Value:       "gzip",
					Description: "Standard gzip compression compatible with common external tools.",
					Active:      comp == "gzip",
				},
			},
		},
		{
			Title:        "Outbound Delivery Mode",
			EnvVar:       "MAILAROO_SMTP_RELAY",
			ActiveLabel:  outboundLabel,
			ActiveDetail: outboundDetail,
			Choices: []templates.ConfigChoice{
				{
					Label:       "Direct MX Delivery",
					Value:       "(unset)",
					Description: "Resolves recipient MX records and delivers outbound mail directly over SMTP.",
					Active:      !relayConfigured,
				},
				{
					Label:       "Smarthost Relay",
					Value:       "host:port",
					Description: "Forwards all outbound mail through an upstream SMTP relay (e.g. Mailpit in dev or SES/Postmark).",
					Active:      relayConfigured,
				},
			},
		},
		{
			Title:        "Spam Scoring (rspamd)",
			EnvVar:       "MAILAROO_SPAM_RSPAMD_URL",
			ActiveLabel:  rspamdLabel,
			ActiveDetail: rspamdDetail,
			Choices: []templates.ConfigChoice{
				{
					Label:       "Built-in Pipeline Only",
					Value:       "(unset)",
					Description: "Uses DNSBL/RBL, SPF/DKIM/DMARC, rate limits, greylisting, blocklists, and mailbox filter rules.",
					Active:      !rspamdConfigured,
				},
				{
					Label:       "rspamd Integration",
					Value:       "http://... or unix:///...",
					Description: "Adds rspamd spam scoring (threshold-based quarantine) and spam/ham learning from webmail.",
					Active:      rspamdConfigured,
				},
			},
		},
		{
			Title:        "AI Email Classifier",
			EnvVar:       "MAILAROO_CLASSIFIER_TYPE",
			ActiveLabel:  classifierLabel,
			ActiveDetail: classifierDetail,
			Choices: []templates.ConfigChoice{
				{
					Label:       "Disabled",
					Value:       "(unset)",
					Description: "Manual email categorization only; no external LLM API calls.",
					Active:      classifierType == "",
				},
				{
					Label:       "OpenAI",
					Value:       "openai",
					Description: "Async inbox categorization using OpenAI (default: gpt-4o-mini).",
					Active:      classifierType == "openai",
				},
				{
					Label:       "Claude",
					Value:       "claude",
					Description: "Async inbox categorization using Anthropic Claude (default: claude-sonnet-4-20250514).",
					Active:      classifierType == "claude",
				},
				{
					Label:       "Gemini",
					Value:       "gemini",
					Description: "Async inbox categorization using Google Gemini (default: gemini-2.0-flash).",
					Active:      classifierType == "gemini",
				},
				{
					Label:       "DeepSeek",
					Value:       "deepseek",
					Description: "Async inbox categorization using DeepSeek (default: deepseek-chat).",
					Active:      classifierType == "deepseek",
				},
				{
					Label:       "Jev",
					Value:       "jev",
					Description: "Async inbox categorization using a Jev / System One decision model (default: jev-latest).",
					Active:      classifierType == "jev",
				},
			},
		},
	}

	// Helper builders for rows
	boolRow := func(label, envVar string, enabled bool, options string) templates.ConfigRow {
		val, tone := "Disabled", "muted"
		if enabled {
			val, tone = "Enabled", "active"
		}
		return templates.ConfigRow{
			Label:      label,
			EnvVar:     envVar,
			Value:      val,
			Options:    options,
			StatusTone: tone,
		}
	}

	secretRow := func(label, envVar string, set bool, setLabel, unsetLabel, options string) templates.ConfigRow {
		val, tone := unsetLabel, "muted"
		if set {
			val, tone = setLabel, "active"
		}
		return templates.ConfigRow{
			Label:      label,
			EnvVar:     envVar,
			Value:      val,
			Options:    options,
			StatusTone: tone,
			IsSecret:   true,
		}
	}

	// Storage detail rows
	storageRows := []templates.ConfigRow{
		{
			Label:   "Database URL",
			EnvVar:  "MAILAROO_DATABASE_URL",
			Value:   dbRedacted,
			Options: "Default: sqlite://./data/mailaroo.db · Alternatives: postgres://user:pass@host:5432/db?sslmode=disable",
		},
		{
			Label:   "Storage Type",
			EnvVar:  "MAILAROO_STORAGE_TYPE",
			Value:   storageType,
			Options: "Default: local · Options: local, s3, gcs",
		},
		{
			Label:   "Compression",
			EnvVar:  "MAILAROO_COMPRESSION",
			Value:   comp,
			Options: "Default: none · Options: none, zstd, gzip",
		},
	}
	switch storageType {
	case "local":
		storageRows = append(storageRows, templates.ConfigRow{
			Label:   "Local Storage Base Path",
			EnvVar:  "MAILAROO_LOCAL_STORAGE_BASE_PATH",
			Value:   cfg.LocalStorage.BasePath,
			Options: "Default: ./data/emails",
		})
	case "s3":
		storageRows = append(storageRows,
			templates.ConfigRow{Label: "S3 Bucket", EnvVar: "MAILAROO_S3_STORAGE_BUCKET", Value: fallbackEmpty(cfg.S3Storage.Bucket, "(unset)"), Options: "Required when STORAGE_TYPE=s3"},
			templates.ConfigRow{Label: "S3 Region", EnvVar: "MAILAROO_S3_STORAGE_REGION", Value: fallbackEmpty(cfg.S3Storage.Region, "(unset)"), Options: "AWS region (e.g. us-east-1)"},
			templates.ConfigRow{Label: "S3 Endpoint", EnvVar: "MAILAROO_S3_STORAGE_ENDPOINT", Value: fallbackEmpty(cfg.S3Storage.Endpoint, "(AWS default)"), Options: "Optional custom endpoint for MinIO / R2 / S3-compatible stores"},
			templates.ConfigRow{Label: "S3 Key Prefix", EnvVar: "MAILAROO_S3_STORAGE_PREFIX", Value: fallbackEmpty(cfg.S3Storage.Prefix, "(none)"), Options: "Optional prefix inside bucket (e.g. emails/)"},
		)
	case "gcs":
		storageRows = append(storageRows,
			templates.ConfigRow{Label: "GCS Bucket", EnvVar: "MAILAROO_GCS_STORAGE_BUCKET", Value: fallbackEmpty(cfg.GCSStorage.Bucket, "(unset)"), Options: "Required when STORAGE_TYPE=gcs"},
			templates.ConfigRow{Label: "GCS Key Prefix", EnvVar: "MAILAROO_GCS_STORAGE_PREFIX", Value: fallbackEmpty(cfg.GCSStorage.Prefix, "(none)"), Options: "Optional object prefix inside bucket"},
		)
	}

	webTLS := len(cfg.Web.CertFile) > 0 && len(cfg.Web.CertKeyFile) > 0
	webTLSVal, webTLSTone := "HTTP (Plain)", "muted"
	if webTLS {
		webTLSVal, webTLSTone = "Direct HTTPS", "active"
	}

	smtpTLS := len(cfg.SMTP.TLSCertFile) > 0 && len(cfg.SMTP.TLSKeyFile) > 0
	smtpTLSVal, smtpTLSTone := "Disabled (Plain SMTP only)", "muted"
	if smtpTLS {
		smtpTLSVal, smtpTLSTone = "Enabled (STARTTLS + Implicit TLS)", "active"
	}

	dkimEnabled := len(s.DKIMEncKey) > 0 || strings.TrimSpace(cfg.DKIM.EncryptionKey) != ""

	sections := []templates.ConfigSection{
		{
			Title:       "Database & Blob Storage",
			Description: "Active database dialect, blob storage backend, and compression settings.",
			Rows:        storageRows,
		},
		{
			Title:       "Web Server & Security",
			Description: "Webmail HTTP/HTTPS listener, reverse proxy trust, sessions, and cryptographic keys.",
			Rows: []templates.ConfigRow{
				{
					Label:   "Web Port",
					EnvVar:  "MAILAROO_WEB_PORT",
					Value:   strconv.Itoa(cfg.WebPort),
					Options: "Default: 8080",
				},
				{
					Label:      "Web TLS Mode",
					EnvVar:     "MAILAROO_WEB_CERT_FILE / MAILAROO_WEB_CERT_KEY_FILE",
					Value:      webTLSVal,
					Options:    "Default: HTTP (use behind a TLS-terminating reverse proxy, or set both cert & key files for direct HTTPS)",
					StatusTone: webTLSTone,
				},
				{
					Label:   "Canonical Base URL",
					EnvVar:  "MAILAROO_WEB_BASE_URL",
					Value:   fallbackEmpty(cfg.Web.BaseURL, "(derived from request Host)"),
					Options: "Public URL for links in emails (e.g. https://mail.example.com) · Required for password resets when Trust Reverse Proxy Headers is enabled",
				},
				boolRow("Trust Reverse Proxy Headers", "MAILAROO_WEB_TRUST_PROXY", cfg.Web.TrustProxy, "Default: false · Set true only behind nginx, Caddy, or Traefik"),
				{
					Label:   "Trusted Proxy CIDRs",
					EnvVar:  "MAILAROO_WEB_TRUSTED_PROXIES",
					Value:   fallbackEmpty(strings.Join(cfg.Web.TrustedProxies, ", "), "(all peers — set CIDRs to restrict)"),
					Options: "Comma-separated IPs or CIDRs allowed to supply X-Forwarded-For / X-Forwarded-Host when Trust Reverse Proxy Headers is enabled",
				},
				{
					Label:   "Session Lifetime",
					EnvVar:  "MAILAROO_WEB_SESSION_EXPIRATION_SECONDS",
					Value:   formatSecondsDuration(cfg.Web.SessionExpirationSeconds),
					Options: "Default: 2592000 (30 days)",
				},
				secretRow("CSRF & Image Proxy Key", "MAILAROO_WEB_CSRF_AUTH_KEY", strings.TrimSpace(cfg.Web.CSRFAuthKey) != "", "Configured (32-byte key)", "Not configured", "Base64 32-byte key · Auto-generated on boot if unset"),
				{
					Label:   "Auto-Generated CSRF Key File",
					EnvVar:  "MAILAROO_WEB_CSRF_AUTH_KEY_FILE",
					Value:   fallbackEmpty(cfg.Web.CSRFAuthKeyFile, "(disabled)"),
					Options: "Default: ./data/csrf.key (mode 0600) · Used when MAILAROO_WEB_CSRF_AUTH_KEY is unset",
				},
				secretRow("DKIM Key Encryption Key", "MAILAROO_DKIM_ENCRYPTION_KEY", dkimEnabled, "Configured (AES-256-GCM)", "Not set (DKIM signing disabled)", "Base64 32-byte AES-256 key · Required for DKIM key generation & outbound signing"),
			},
		},
		{
			Title:       "SMTP & Outbound Delivery",
			Description: "Inbound SMTP listeners, TLS, submission relay auth, and outbound MTA configuration.",
			Rows: []templates.ConfigRow{
				{
					Label:   "SMTP Hostname",
					EnvVar:  "MAILAROO_SMTP_DOMAIN",
					Value:   fallbackEmpty(cfg.SMTP.Domain, "localhost"),
					Options: "Default: localhost · Advertised in EHLO and checked by DNS verification",
				},
				{
					Label:   "Listening Ports",
					EnvVar:  "MAILAROO_SMTP_PORTS",
					Value:   formatPorts(cfg.SMTP.Ports),
					Options: "Default: 25 · Ports 465 & 4650 use implicit TLS; all other ports advertise STARTTLS when TLS is configured",
				},
				{
					Label:      "SMTP TLS Certificates",
					EnvVar:     "MAILAROO_SMTP_TLS_CERT_FILE / MAILAROO_SMTP_TLS_KEY_FILE",
					Value:      smtpTLSVal,
					Options:    "Optional PEM cert & key files for STARTTLS and implicit TLS on 465/4650",
					StatusTone: smtpTLSTone,
				},
				{
					Label:   "Outbound Relay (Smarthost)",
					EnvVar:  "MAILAROO_SMTP_RELAY",
					Value:   fallbackEmpty(cfg.SMTP.Relay, "Direct MX delivery"),
					Options: "Default: (empty, direct MX) · Set host:port to route outbound mail through a smarthost",
				},
				boolRow("Require Outbound TLS", "MAILAROO_SMTP_REQUIRE_TLS", cfg.SMTP.RequireTLS, "Default: false · Fail delivery if remote MX does not support STARTTLS"),
				boolRow("SMTP AUTH Relay", "MAILAROO_SMTP_AUTH_ENABLED", cfg.SMTP.AuthEnabled, "Default: false · Allow authenticated clients (SASL PLAIN) to relay via authorized sending addresses"),
				{
					Label:   "Max Message Size",
					EnvVar:  "MAILAROO_SMTP_MAX_MESSAGE_SIZE",
					Value:   formatBytes(cfg.SMTP.MaxMessageSize),
					Options: "Default: 50 MiB (52428800 bytes)",
				},
				{
					Label:   "Max Recipients per Message",
					EnvVar:  "MAILAROO_SMTP_MAX_RECIPIENTS",
					Value:   strconv.Itoa(cfg.SMTP.MaxRecipients),
					Options: "Default: 50",
				},
				{
					Label:   "Read / Write Timeouts",
					EnvVar:  "MAILAROO_SMTP_READ_TIMEOUT / MAILAROO_SMTP_WRITE_TIMEOUT",
					Value:   fmt.Sprintf("%s / %s", cfg.SMTP.ReadTimeout, cfg.SMTP.WriteTimeout),
					Options: "Default: 10s / 10s (Go durations)",
				},
			},
		},
		{
			Title:       "Spam Protection, Rate Limiting & Greylisting",
			Description: "Inbound DNSBL/RBL checks, rspamd integration, IP auto-blocking, and outbound quotas.",
			Rows: []templates.ConfigRow{
				{
					Label:   "DNSBL / RBL Servers",
					EnvVar:  "MAILAROO_SPAM_RBL_SERVERS",
					Value:   formatStringList(cfg.Spam.RBLServers, "(disabled)"),
					Options: "Default: zen.spamhaus.org · Comma-separated DNSBL hostnames",
				},
				{
					Label:   "rspamd Endpoint",
					EnvVar:  "MAILAROO_SPAM_RSPAMD_URL",
					Value:   fallbackEmpty(redactURLCredentials(cfg.Spam.RspamdURL), "(disabled)"),
					Options: "Default: (empty) · Supports http://host:11333 or unix:///path/to/rspamd.sock",
				},
				{
					Label:   "Quarantine Spam Threshold",
					EnvVar:  "MAILAROO_SPAM_QUARANTINE_THRESHOLD",
					Value:   strconv.FormatFloat(cfg.Spam.QuarantineThreshold, 'f', -1, 64),
					Options: "Default: 5.0 · Messages with rspamd score >= threshold are quarantined",
				},
				{
					Label:   "Inbound Connections / IP / Min",
					EnvVar:  "MAILAROO_RATE_LIMIT_SMTP_CONNECTIONS_PER_MINUTE",
					Value:   formatRateLimit(cfg.RateLimit.SMTPConnectionsPerMinute, "/min"),
					Options: "Default: 10 · Set 0 to disable",
				},
				{
					Label:   "Auto-Block Violation Threshold & Duration",
					EnvVar:  "MAILAROO_RATE_LIMIT_SMTP_AUTO_BLOCK_THRESHOLD / DURATION",
					Value:   fmt.Sprintf("%s · %s", formatRateLimit(cfg.RateLimit.SMTPAutoBlockThreshold, " violations"), cfg.RateLimit.SMTPAutoBlockDuration),
					Options: "Default: 30 violations · 1h (set threshold to 0 to disable auto-blocking)",
				},
				{
					Label:   "Outbound Limit / User / Hour",
					EnvVar:  "MAILAROO_RATE_LIMIT_OUTBOUND_PER_USER_HOUR",
					Value:   formatRateLimit(cfg.RateLimit.OutboundPerUserHour, "/hr"),
					Options: "Default: 100 · Applies to webmail and SMTP AUTH relay (0 disables)",
				},
				boolRow("Greylisting", "MAILAROO_RATE_LIMIT_GREYLIST_ENABLED", cfg.RateLimit.GreylistEnabled, fmt.Sprintf("Default: false · Current retry delay: %s (MAILAROO_RATE_LIMIT_GREYLIST_DELAY, default 1m)", cfg.RateLimit.GreylistDelay)),
			},
		},
		{
			Title:       "AI Classifier & Logging",
			Description: "Optional asynchronous LLM inbox categorization and structured log formatting.",
			Rows: []templates.ConfigRow{
				{
					Label:   "Classifier Provider",
					EnvVar:  "MAILAROO_CLASSIFIER_TYPE",
					Value:   fallbackEmpty(classifierType, "(disabled)"),
					Options: "Default: (empty, disabled) · Options: openai, deepseek, gemini, claude, jev",
				},
				{
					Label:   "Classifier Model",
					EnvVar:  "MAILAROO_CLASSIFIER_MODEL",
					Value:   fallbackEmpty(cfg.Classifier.Model, "(provider default)"),
					Options: "Defaults: gpt-4o-mini (openai), deepseek-chat (deepseek), gemini-2.0-flash (gemini), claude-sonnet-4-20250514 (claude), jev-latest (jev)",
				},
				{
					Label:   "Classifier API Base URL",
					EnvVar:  "MAILAROO_CLASSIFIER_URL",
					Value:   fallbackEmpty(cfg.Classifier.URL, "(provider default)"),
					Options: "Optional override for self-hosted, OpenAI-compatible, or Jev-compatible endpoints",
				},
				secretRow("Classifier API Key", "MAILAROO_CLASSIFIER_API_KEY", strings.TrimSpace(cfg.Classifier.APIKey) != "", "Configured", "Not set", "Required when MAILAROO_CLASSIFIER_TYPE is set"),
				{
					Label:   "Log Level",
					EnvVar:  "MAILAROO_LOG_LEVEL",
					Value:   fallbackEmpty(strings.ToLower(cfg.Log.Level), "info"),
					Options: "Default: info · Options: debug, info, warn, error",
				},
				{
					Label:   "Log Format",
					EnvVar:  "MAILAROO_LOG_FORMAT",
					Value:   fallbackEmpty(strings.ToLower(cfg.Log.Format), "text"),
					Options: "Default: text · Options: text, json",
				},
			},
		},
	}

	return templates.AdminConfigView{
		OptionCards: optionCards,
		Sections:    sections,
	}
}

// redactDatabaseURL formats a database URL for display without ever exposing passwords.
func redactDatabaseURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "(not configured)"
	}
	if db.DetectDialect(trimmed) == db.DialectSQLite {
		return trimmed
	}
	return redactURLCredentials(trimmed)
}

func redactURLCredentials(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "***"
	}
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			u.User = url.UserPassword(u.User.Username(), "REDACTED")
			// Replace URL-encoded or plain placeholder with a clean masked string.
			return strings.Replace(u.String(), ":REDACTED@", ":***@", 1)
		}
	}
	return u.String()
}

func fallbackEmpty(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

func formatPorts(ports []int) string {
	if len(ports) == 0 {
		return "(none)"
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}

func formatStringList(items []string, empty string) string {
	var clean []string
	for _, s := range items {
		if t := strings.TrimSpace(s); t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return empty
	}
	return strings.Join(clean, ", ")
}

func formatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const mib = 1024 * 1024
	const kib = 1024
	if n >= mib && n%mib == 0 {
		return fmt.Sprintf("%d MiB (%d bytes)", n/mib, n)
	}
	if n >= kib && n%kib == 0 {
		return fmt.Sprintf("%d KiB (%d bytes)", n/kib, n)
	}
	return fmt.Sprintf("%d bytes", n)
}

func formatSecondsDuration(seconds int) string {
	if seconds <= 0 {
		return "0s"
	}
	d := time.Duration(seconds) * time.Second
	if seconds%86400 == 0 {
		return fmt.Sprintf("%dd (%ds)", seconds/86400, seconds)
	}
	return fmt.Sprintf("%s (%ds)", d, seconds)
}

func formatRateLimit(n int, suffix string) string {
	if n <= 0 {
		return "Disabled (0)"
	}
	return fmt.Sprintf("%d%s", n, suffix)
}
