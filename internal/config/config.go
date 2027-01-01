package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type SMTPConfig struct {
	Ports          []int         `mapstructure:"PORTS"`
	TLSCertFile    string        `mapstructure:"TLS_CERT_FILE"`
	TLSKeyFile     string        `mapstructure:"TLS_KEY_FILE"`
	Domain         string        `mapstructure:"DOMAIN"`
	Relay          string        `mapstructure:"RELAY"` // Optional smarthost, e.g. "localhost:1025"
	ReadTimeout    time.Duration `mapstructure:"READ_TIMEOUT"`
	WriteTimeout   time.Duration `mapstructure:"WRITE_TIMEOUT"`
	MaxMessageSize int64         `mapstructure:"MAX_MESSAGE_SIZE"`
	MaxRecipients  int           `mapstructure:"MAX_RECIPIENTS"`
	RequireTLS     bool          `mapstructure:"REQUIRE_TLS"`
	AuthEnabled    bool          `mapstructure:"AUTH_ENABLED"`
}

type LocalStorageConfig struct {
	BasePath string `mapstructure:"BASE_PATH"`
}

type S3StorageConfig struct {
	Bucket   string `mapstructure:"BUCKET"`
	Region   string `mapstructure:"REGION"`
	Endpoint string `mapstructure:"ENDPOINT"` // Optional, for Minio/Custom S3
	Prefix   string `mapstructure:"PREFIX"`
}

type GCSStorageConfig struct {
	Bucket string `mapstructure:"BUCKET"`
	Prefix string `mapstructure:"PREFIX"`
}

type ClassifierConfig struct {
	Type   string `mapstructure:"TYPE"`
	APIKey string `mapstructure:"API_KEY"`
	Model  string `mapstructure:"MODEL"`
	URL    string `mapstructure:"URL"`
}

type RateLimitConfig struct {
	SMTPConnectionsPerMinute int           `mapstructure:"SMTP_CONNECTIONS_PER_MINUTE"`
	SMTPAutoBlockThreshold   int           `mapstructure:"SMTP_AUTO_BLOCK_THRESHOLD"`
	SMTPAutoBlockDuration    time.Duration `mapstructure:"SMTP_AUTO_BLOCK_DURATION"`
	OutboundPerUserHour      int           `mapstructure:"OUTBOUND_PER_USER_HOUR"`
	GreylistEnabled          bool          `mapstructure:"GREYLIST_ENABLED"`
	GreylistDelay            time.Duration `mapstructure:"GREYLIST_DELAY"`
}

type Config struct {
	DatabaseURL string `mapstructure:"DATABASE_URL"`
	WebPort     int    `mapstructure:"WEB_PORT"`

	Log struct {
		Level  string `mapstructure:"LEVEL"`  // info, debug, error, warn
		Format string `mapstructure:"FORMAT"` // text, json
	} `mapstructure:"LOG"`

	Spam struct {
		RBLServers          []string `mapstructure:"RBL_SERVERS"`
		RspamdURL           string   `mapstructure:"RSPAMD_URL"`
		QuarantineThreshold float64  `mapstructure:"QUARANTINE_THRESHOLD"`
	} `mapstructure:"SPAM"`

	SMTP      SMTPConfig      `mapstructure:"SMTP"`
	RateLimit RateLimitConfig `mapstructure:"RATE_LIMIT"`

	StorageType string `mapstructure:"STORAGE_TYPE"` // "local", "s3", "gcs"
	Compression string `mapstructure:"COMPRESSION"`  // "zstd", "gzip", "none"

	DKIM struct {
		EncryptionKey string `mapstructure:"ENCRYPTION_KEY"`
	} `mapstructure:"DKIM"`

	Web struct {
		CSRFAuthKey              string   `mapstructure:"CSRF_AUTH_KEY"`
		CSRFAuthKeyFile          string   `mapstructure:"CSRF_AUTH_KEY_FILE"`
		TrustProxy               bool     `mapstructure:"TRUST_PROXY"`
		TrustedProxies           []string `mapstructure:"TRUSTED_PROXIES"`
		CertFile                 string   `mapstructure:"CERT_FILE"`
		CertKeyFile              string   `mapstructure:"CERT_KEY_FILE"`
		SessionExpirationSeconds int      `mapstructure:"SESSION_EXPIRATION_SECONDS"`
		BaseURL                  string   `mapstructure:"BASE_URL"`
	} `mapstructure:"WEB"`

	Classifier ClassifierConfig `mapstructure:"CLASSIFIER"`

	LocalStorage LocalStorageConfig `mapstructure:"LOCAL_STORAGE"`
	S3Storage    S3StorageConfig    `mapstructure:"S3_STORAGE"`
	GCSStorage   GCSStorageConfig   `mapstructure:"GCS_STORAGE"`
}

func (c *Config) CSRFAuthKeyBytes() ([]byte, error) {
	if c.Web.CSRFAuthKey == "" {
		return nil, fmt.Errorf("WEB_CSRF_AUTH_KEY must be a base64-encoded 32-byte key")
	}
	return decodeCSRFKey(c.Web.CSRFAuthKey)
}

func decodeCSRFKey(raw string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("WEB_CSRF_AUTH_KEY must be a valid base64-encoded 32-byte key: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("WEB_CSRF_AUTH_KEY must decode to 32 bytes, got %d", len(key))
	}
	return key, nil
}

// EnsureCSRFAuthKey returns the 32-byte CSRF key. If WEB_CSRF_AUTH_KEY is not
// configured, it loads the key from WEB_CSRF_AUTH_KEY_FILE or generates and
// persists a new 32-byte key with 0600 permissions, populating c.Web.CSRFAuthKey.
func (c *Config) EnsureCSRFAuthKey() (key []byte, generated bool, keyPath string, err error) {
	if strings.TrimSpace(c.Web.CSRFAuthKey) != "" {
		key, err = c.CSRFAuthKeyBytes()
		return key, false, "", err
	}

	keyPath = strings.TrimSpace(c.Web.CSRFAuthKeyFile)
	if keyPath == "" {
		return nil, false, "", fmt.Errorf("WEB_CSRF_AUTH_KEY must be set or WEB_CSRF_AUTH_KEY_FILE must be configured")
	}

	readExisting := func() ([]byte, error) {
		data, readErr := os.ReadFile(keyPath)
		if readErr != nil {
			return nil, readErr
		}
		trimmed := strings.TrimSpace(string(data))
		decoded, decErr := decodeCSRFKey(trimmed)
		if decErr != nil {
			return nil, fmt.Errorf("invalid CSRF auth key in %q: %w", keyPath, decErr)
		}
		c.Web.CSRFAuthKey = trimmed
		return decoded, nil
	}

	key, err = readExisting()
	if err == nil {
		return key, false, keyPath, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, keyPath, err
	}

	if dir := filepath.Dir(keyPath); dir != "" && dir != "." {
		if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
			return nil, false, keyPath, fmt.Errorf("failed to create directory for CSRF key file %q: %w", keyPath, mkErr)
		}
	}

	raw := make([]byte, 32)
	if _, randErr := rand.Read(raw); randErr != nil {
		return nil, false, keyPath, fmt.Errorf("failed to generate CSRF auth key: %w", randErr)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)

	f, openErr := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if openErr != nil {
		if errors.Is(openErr, os.ErrExist) {
			// Another process created the file first; read its key.
			key, err = readExisting()
			return key, false, keyPath, err
		}
		return nil, false, keyPath, fmt.Errorf("failed to create CSRF key file %q: %w", keyPath, openErr)
	}
	_, writeErr := f.WriteString(encoded + "\n")
	closeErr := f.Close()
	if writeErr != nil {
		return nil, false, keyPath, fmt.Errorf("failed to write CSRF key file %q: %w", keyPath, writeErr)
	}
	if closeErr != nil {
		return nil, false, keyPath, fmt.Errorf("failed to close CSRF key file %q: %w", keyPath, closeErr)
	}

	c.Web.CSRFAuthKey = encoded
	return raw, true, keyPath, nil
}

func (c *Config) DKIMEncryptionKeyBytes() ([]byte, error) {
	if c.DKIM.EncryptionKey == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(c.DKIM.EncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("MAILAROO_DKIM_ENCRYPTION_KEY must be a valid base64-encoded 32-byte value: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("MAILAROO_DKIM_ENCRYPTION_KEY must decode to 32 bytes, got %d", len(key))
	}
	return key, nil
}

func (c *Config) Sanitized() Config {
	sanitized := *c
	if sanitized.DatabaseURL != "" {
		sanitized.DatabaseURL = "***"
	}
	if sanitized.DKIM.EncryptionKey != "" {
		sanitized.DKIM.EncryptionKey = "***"
	}
	if sanitized.Classifier.APIKey != "" {
		sanitized.Classifier.APIKey = "***"
	}
	if sanitized.Web.CSRFAuthKey != "" {
		sanitized.Web.CSRFAuthKey = "***"
	}
	return sanitized
}

func LoadConfig() (*Config, error) {
	viper.SetDefault("DATABASE_URL", "sqlite://./data/mailaroo.db")
	viper.SetDefault("LOG.LEVEL", "info")
	viper.SetDefault("LOG.FORMAT", "text")
	viper.SetDefault("SPAM.RBL_SERVERS", []string{"zen.spamhaus.org"})
	viper.SetDefault("SPAM.RSPAMD_URL", "")
	viper.SetDefault("SPAM.QUARANTINE_THRESHOLD", 5.0)

	viper.SetDefault("WEB_PORT", 8080)
	viper.SetDefault("WEB.CSRF_AUTH_KEY_FILE", "./data/csrf.key")
	viper.SetDefault("WEB.TRUST_PROXY", false)
	viper.SetDefault("WEB.TRUSTED_PROXIES", []string{})
	viper.SetDefault("WEB.CERT_FILE", "")
	viper.SetDefault("WEB.CERT_KEY_FILE", "")
	viper.SetDefault("WEB.SESSION_EXPIRATION_SECONDS", 86400*30)
	viper.SetDefault("WEB.BASE_URL", "")
	viper.SetDefault("SMTP.PORTS", []int{25})
	viper.SetDefault("SMTP.DOMAIN", "localhost")
	viper.SetDefault("SMTP.READ_TIMEOUT", 10*time.Second)
	viper.SetDefault("SMTP.WRITE_TIMEOUT", 10*time.Second)
	viper.SetDefault("SMTP.MAX_MESSAGE_SIZE", 1024*1024*50) // 50MB
	viper.SetDefault("SMTP.MAX_RECIPIENTS", 50)
	viper.SetDefault("SMTP.REQUIRE_TLS", false)
	viper.SetDefault("SMTP.AUTH_ENABLED", false)

	viper.SetDefault("RATE_LIMIT.SMTP_CONNECTIONS_PER_MINUTE", 10)
	viper.SetDefault("RATE_LIMIT.SMTP_AUTO_BLOCK_THRESHOLD", 30)
	viper.SetDefault("RATE_LIMIT.SMTP_AUTO_BLOCK_DURATION", time.Hour)
	viper.SetDefault("RATE_LIMIT.OUTBOUND_PER_USER_HOUR", 100)
	viper.SetDefault("RATE_LIMIT.GREYLIST_ENABLED", false)
	viper.SetDefault("RATE_LIMIT.GREYLIST_DELAY", 1*time.Minute)

	viper.SetDefault("DKIM.ENCRYPTION_KEY", "")

	viper.SetDefault("STORAGE_TYPE", "local")
	viper.SetDefault("COMPRESSION", "none")
	viper.SetDefault("CLASSIFIER.TYPE", "")
	viper.SetDefault("CLASSIFIER.MODEL", "")
	viper.SetDefault("CLASSIFIER.URL", "")

	viper.SetDefault("LOCAL_STORAGE.BASE_PATH", "./data/emails")

	// Try to load .env file
	viper.SetConfigFile(".env")
	viper.SetConfigType("env")
	if err := viper.ReadInConfig(); err != nil {
		// It's okay if config file is not found
	}

	viper.SetEnvPrefix("MAILAROO")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
	viper.BindEnv("DATABASE_URL")
	viper.BindEnv("WEB.CSRF_AUTH_KEY")
	viper.BindEnv("WEB.CSRF_AUTH_KEY_FILE")
	viper.BindEnv("WEB.TRUST_PROXY")
	viper.BindEnv("WEB.TRUSTED_PROXIES")
	viper.BindEnv("WEB.CERT_FILE")
	viper.BindEnv("WEB.CERT_KEY_FILE")
	viper.BindEnv("WEB.SESSION_EXPIRATION_SECONDS")
	viper.BindEnv("WEB.BASE_URL")
	viper.BindEnv("LOG.LEVEL")
	viper.BindEnv("LOG.FORMAT")
	viper.BindEnv("SPAM.RBL_SERVERS")
	viper.BindEnv("SPAM.RSPAMD_URL")
	viper.BindEnv("SPAM.QUARANTINE_THRESHOLD")
	viper.BindEnv("SMTP.PORTS")
	viper.BindEnv("SMTP.TLS_CERT_FILE")
	viper.BindEnv("SMTP.TLS_KEY_FILE")
	viper.BindEnv("SMTP.DOMAIN")
	viper.BindEnv("SMTP.RELAY")
	viper.BindEnv("SMTP.READ_TIMEOUT")
	viper.BindEnv("SMTP.WRITE_TIMEOUT")
	viper.BindEnv("SMTP.MAX_MESSAGE_SIZE")
	viper.BindEnv("SMTP.MAX_RECIPIENTS")
	viper.BindEnv("SMTP.REQUIRE_TLS")
	viper.BindEnv("SMTP.AUTH_ENABLED")
	viper.BindEnv("RATE_LIMIT.SMTP_CONNECTIONS_PER_MINUTE")
	viper.BindEnv("RATE_LIMIT.SMTP_AUTO_BLOCK_THRESHOLD")
	viper.BindEnv("RATE_LIMIT.SMTP_AUTO_BLOCK_DURATION")
	viper.BindEnv("RATE_LIMIT.OUTBOUND_PER_USER_HOUR")
	viper.BindEnv("RATE_LIMIT.GREYLIST_ENABLED")
	viper.BindEnv("RATE_LIMIT.GREYLIST_DELAY")
	viper.BindEnv("DKIM.ENCRYPTION_KEY")
	viper.BindEnv("STORAGE_TYPE")
	viper.BindEnv("COMPRESSION")
	viper.BindEnv("CLASSIFIER.TYPE")
	viper.BindEnv("CLASSIFIER.API_KEY")
	viper.BindEnv("CLASSIFIER.MODEL")
	viper.BindEnv("CLASSIFIER.URL")
	viper.BindEnv("LOCAL_STORAGE.BASE_PATH")
	viper.BindEnv("S3_STORAGE.BUCKET")
	viper.BindEnv("S3_STORAGE.REGION")
	viper.BindEnv("S3_STORAGE.ENDPOINT")
	viper.BindEnv("S3_STORAGE.PREFIX")
	viper.BindEnv("GCS_STORAGE.BUCKET")
	viper.BindEnv("GCS_STORAGE.PREFIX")

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, err
	}

	// Manual override for comma-separated ports in ENV
	if envPorts := viper.GetString("SMTP_PORTS"); envPorts != "" {
		parts := strings.Split(envPorts, ",")
		var ports []int
		for _, p := range parts {
			if pi, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
				ports = append(ports, pi)
			}
		}
		if len(ports) > 0 {
			cfg.SMTP.Ports = ports
		}
	}

	// Manual override for TLS files because nested structs in viper can be tricky with prefixes
	if cert := viper.GetString("SMTP_TLS_CERT_FILE"); cert != "" {
		cfg.SMTP.TLSCertFile = cert
	}
	if key := viper.GetString("SMTP_TLS_KEY_FILE"); key != "" {
		cfg.SMTP.TLSKeyFile = key
	}
	if relay := viper.GetString("SMTP_RELAY"); relay != "" {
		cfg.SMTP.Relay = relay
	}
	if auth := viper.GetString("SMTP_AUTH_ENABLED"); auth != "" {
		cfg.SMTP.AuthEnabled = auth == "true"
	}

	if len(cfg.Web.TrustedProxies) == 0 {
		if envProxies := viper.GetString("WEB_TRUSTED_PROXIES"); envProxies != "" {
			var proxies []string
			for _, p := range strings.Split(envProxies, ",") {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					proxies = append(proxies, trimmed)
				}
			}
			if len(proxies) > 0 {
				cfg.Web.TrustedProxies = proxies
			}
		}
	}

	return &cfg, nil
}

// HideFlags marks every flag in fs as hidden so it is omitted from brief usage output.
func HideFlags(fs *pflag.FlagSet) {
	fs.VisitAll(func(f *pflag.Flag) {
		fs.MarkHidden(f.Name)
	})
}

// UnhideFlags clears the Hidden bit on every flag in fs.
func UnhideFlags(fs *pflag.FlagSet) {
	fs.VisitAll(func(f *pflag.Flag) {
		f.Hidden = false
	})
}

func BindFlags(fs *pflag.FlagSet) {
	fs.String("database-url", "sqlite://./data/mailaroo.db", "Database connection URL (sqlite://path/to/mailaroo.db or postgres://...)")
	viper.BindPFlag("DATABASE_URL", fs.Lookup("database-url"))

	fs.Int("web-port", 8080, "Web server port")
	viper.BindPFlag("WEB_PORT", fs.Lookup("web-port"))

	fs.String("web-csrf-auth-key", "", "Base64-encoded 32-byte key for CSRF protection (auto-generated and stored in --web-csrf-auth-key-file when unset)")
	viper.BindPFlag("WEB.CSRF_AUTH_KEY", fs.Lookup("web-csrf-auth-key"))

	fs.String("web-csrf-auth-key-file", "./data/csrf.key", "Path to auto-generated CSRF auth key file when --web-csrf-auth-key is not set")
	viper.BindPFlag("WEB.CSRF_AUTH_KEY_FILE", fs.Lookup("web-csrf-auth-key-file"))

	fs.String("web-cert-file", "", "Certificate file for web application")
	viper.BindPFlag("WEB.CERT_FILE", fs.Lookup("web-cert-file"))

	fs.String("web-cert-key-file", "", "Certificate key file for web application")
	viper.BindPFlag("WEB.CERT_KEY_FILE", fs.Lookup("web-cert-key-file"))

	fs.Bool("web-trust-proxy", false, "Trust X-Forwarded-For / X-Real-IP headers from a reverse proxy")
	viper.BindPFlag("WEB.TRUST_PROXY", fs.Lookup("web-trust-proxy"))

	fs.StringSlice("web-trusted-proxies", []string{}, "Comma-separated trusted reverse proxy CIDRs or IPs (used when --web-trust-proxy is enabled)")
	viper.BindPFlag("WEB.TRUSTED_PROXIES", fs.Lookup("web-trusted-proxies"))

	fs.Int("web-session-expiration-seconds", 86400*30, "Duration of session cookie in seconds")
	viper.BindPFlag("WEB.SESSION_EXPIRATION_SECONDS", fs.Lookup("web-session-expiration-seconds"))

	fs.String("web-base-url", "", "Canonical public base URL for links in emails (e.g. https://mail.example.com)")
	viper.BindPFlag("WEB.BASE_URL", fs.Lookup("web-base-url"))

	fs.String("log-level", "info", "Log level (debug, info, warn, error)")
	viper.BindPFlag("LOG.LEVEL", fs.Lookup("log-level"))

	fs.String("log-format", "text", "Log format (text, json)")
	viper.BindPFlag("LOG.FORMAT", fs.Lookup("log-format"))

	fs.StringSlice("spam-rbl-servers", []string{"zen.spamhaus.org"}, "Spam RBL servers")
	viper.BindPFlag("SPAM.RBL_SERVERS", fs.Lookup("spam-rbl-servers"))

	fs.String("spam-rspamd-url", "", "Rspamd HTTP base URL (e.g. http://localhost:11333)")
	viper.BindPFlag("SPAM.RSPAMD_URL", fs.Lookup("spam-rspamd-url"))

	fs.Float64("spam-quarantine-threshold", 5.0, "Spam score threshold for quarantine")
	viper.BindPFlag("SPAM.QUARANTINE_THRESHOLD", fs.Lookup("spam-quarantine-threshold"))

	fs.IntSlice("smtp-ports", []int{25}, "SMTP ports to listen on")
	viper.BindPFlag("SMTP.PORTS", fs.Lookup("smtp-ports"))

	fs.String("smtp-domain", "localhost", "SMTP domain name")
	viper.BindPFlag("SMTP.DOMAIN", fs.Lookup("smtp-domain"))

	fs.Duration("smtp-read-timeout", 10*time.Second, "SMTP read timeout")
	viper.BindPFlag("SMTP.READ_TIMEOUT", fs.Lookup("smtp-read-timeout"))

	fs.Duration("smtp-write-timeout", 10*time.Second, "SMTP write timeout")
	viper.BindPFlag("SMTP.WRITE_TIMEOUT", fs.Lookup("smtp-write-timeout"))

	fs.Int64("smtp-max-message-size", 1024*1024*50, "SMTP max message size in bytes")
	viper.BindPFlag("SMTP.MAX_MESSAGE_SIZE", fs.Lookup("smtp-max-message-size"))

	fs.Int("smtp-max-recipients", 50, "SMTP max recipients per message")
	viper.BindPFlag("SMTP.MAX_RECIPIENTS", fs.Lookup("smtp-max-recipients"))

	fs.String("smtp-tls-cert-file", "", "SMTP TLS certificate file")
	viper.BindPFlag("SMTP.TLS_CERT_FILE", fs.Lookup("smtp-tls-cert-file"))

	fs.String("smtp-tls-key-file", "", "SMTP TLS key file")
	viper.BindPFlag("SMTP.TLS_KEY_FILE", fs.Lookup("smtp-tls-key-file"))

	fs.String("smtp-relay", "", "Optional smarthost relay for outbound mail (e.g. localhost:1025)")
	viper.BindPFlag("SMTP.RELAY", fs.Lookup("smtp-relay"))

	fs.Bool("smtp-require-tls", false, "Require TLS for outbound SMTP delivery (fail if STARTTLS is unavailable or fails)")
	viper.BindPFlag("SMTP.REQUIRE_TLS", fs.Lookup("smtp-require-tls"))

	fs.Bool("smtp-auth-enabled", false, "Enable SMTP AUTH for client MTA relay (verify credentials + sending permission)")
	viper.BindPFlag("SMTP.AUTH_ENABLED", fs.Lookup("smtp-auth-enabled"))

	fs.Int("rate-limit-smtp-connections-per-minute", 10, "Max inbound SMTP connections per IP per minute")
	viper.BindPFlag("RATE_LIMIT.SMTP_CONNECTIONS_PER_MINUTE", fs.Lookup("rate-limit-smtp-connections-per-minute"))

	fs.Int("rate-limit-smtp-auto-block-threshold", 30, "Connection count that triggers an automatic IP block")
	viper.BindPFlag("RATE_LIMIT.SMTP_AUTO_BLOCK_THRESHOLD", fs.Lookup("rate-limit-smtp-auto-block-threshold"))

	fs.Duration("rate-limit-smtp-auto-block-duration", time.Hour, "Duration of an automatic IP block")
	viper.BindPFlag("RATE_LIMIT.SMTP_AUTO_BLOCK_DURATION", fs.Lookup("rate-limit-smtp-auto-block-duration"))

	fs.Int("rate-limit-outbound-per-user-hour", 100, "Max outbound emails per user per hour")
	viper.BindPFlag("RATE_LIMIT.OUTBOUND_PER_USER_HOUR", fs.Lookup("rate-limit-outbound-per-user-hour"))

	fs.Bool("rate-limit-greylist-enabled", false, "Enable greylisting for inbound SMTP")
	viper.BindPFlag("RATE_LIMIT.GREYLIST_ENABLED", fs.Lookup("rate-limit-greylist-enabled"))

	fs.Duration("rate-limit-greylist-delay", time.Minute, "Greylist delay duration")
	viper.BindPFlag("RATE_LIMIT.GREYLIST_DELAY", fs.Lookup("rate-limit-greylist-delay"))

	fs.String("dkim-encryption-key", "", "Base64-encoded 32-byte AES-256 key for encrypting DKIM private keys")
	viper.BindPFlag("DKIM.ENCRYPTION_KEY", fs.Lookup("dkim-encryption-key"))

	fs.String("storage-type", "local", "Storage type (local, s3, gcs)")
	viper.BindPFlag("STORAGE_TYPE", fs.Lookup("storage-type"))

	fs.String("compression", "none", "Compression type (zstd, gzip, none)")
	viper.BindPFlag("COMPRESSION", fs.Lookup("compression"))

	fs.String("local-storage-base-path", "./data/emails", "Local storage base path")
	viper.BindPFlag("LOCAL_STORAGE.BASE_PATH", fs.Lookup("local-storage-base-path"))

	fs.String("s3-storage-bucket", "", "S3 storage bucket")
	viper.BindPFlag("S3_STORAGE.BUCKET", fs.Lookup("s3-storage-bucket"))

	fs.String("s3-storage-region", "", "S3 storage region")
	viper.BindPFlag("S3_STORAGE.REGION", fs.Lookup("s3-storage-region"))

	fs.String("s3-storage-endpoint", "", "S3 storage endpoint")
	viper.BindPFlag("S3_STORAGE.ENDPOINT", fs.Lookup("s3-storage-endpoint"))

	fs.String("s3-storage-prefix", "", "S3 storage prefix")
	viper.BindPFlag("S3_STORAGE.PREFIX", fs.Lookup("s3-storage-prefix"))

	fs.String("gcs-storage-bucket", "", "GCS storage bucket")
	viper.BindPFlag("GCS_STORAGE.BUCKET", fs.Lookup("gcs-storage-bucket"))

	fs.String("gcs-storage-prefix", "", "GCS storage prefix")
	viper.BindPFlag("GCS_STORAGE.PREFIX", fs.Lookup("gcs-storage-prefix"))

	fs.String("classifier-type", "", "Email classifier provider (openai, deepseek, gemini, claude, jev)")
	viper.BindPFlag("CLASSIFIER.TYPE", fs.Lookup("classifier-type"))

	fs.String("classifier-api-key", "", "API key for email classifier provider")
	viper.BindPFlag("CLASSIFIER.API_KEY", fs.Lookup("classifier-api-key"))

	fs.String("classifier-model", "", "Model name for email classifier provider")
	viper.BindPFlag("CLASSIFIER.MODEL", fs.Lookup("classifier-model"))

	fs.String("classifier-url", "", "Custom API base URL for email classifier provider")
	viper.BindPFlag("CLASSIFIER.URL", fs.Lookup("classifier-url"))
}
