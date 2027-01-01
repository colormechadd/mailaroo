package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	gosmtp "github.com/emersion/go-smtp"

	_ "github.com/emersion/go-message/charset"

	"github.com/colormechadd/mailaroo/internal/classifier"
	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/outbound"
	"github.com/colormechadd/mailaroo/internal/pipeline"
	"github.com/colormechadd/mailaroo/internal/proxy"
	"github.com/colormechadd/mailaroo/internal/rspamd"
	"github.com/colormechadd/mailaroo/internal/smtp"
	"github.com/colormechadd/mailaroo/internal/storage"
	"github.com/colormechadd/mailaroo/internal/trashpurge"
	"github.com/colormechadd/mailaroo/internal/web"
	"github.com/spf13/cobra"
)

var (
	cfg               *config.Config
	skipMigrations    bool
	migrateDownSteps  int
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Run database migrations (defaults to up)",
	Run: func(cmd *cobra.Command, args []string) {
		runMigrateUpCLI(cmd)
	},
}

var migrateUpCmd = &cobra.Command{
	Use:   "up",
	Short: "Apply all pending database migrations",
	Run: func(cmd *cobra.Command, args []string) {
		runMigrateUpCLI(cmd)
	},
}

var migrateDownCmd = &cobra.Command{
	Use:   "down",
	Short: "Roll back database migrations",
	Run: func(cmd *cobra.Command, args []string) {
		database, err := db.Connect(cfg.DatabaseURL)
		if err != nil {
			slog.Error("failed to connect to database", "error", err)
			os.Exit(1)
		}
		defer database.Close()

		rolledBack, err := database.MigrateDown(context.Background(), migrateDownSteps)
		if err != nil {
			slog.Error("database rollback failed", "error", err)
			os.Exit(1)
		}
		if len(rolledBack) == 0 {
			cmd.Println("No migrations to roll back.")
			return
		}
		for _, m := range rolledBack {
			cmd.Printf("Rolled back %s_%s\n", m.Version, m.Name)
		}
	},
}

var migrateStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show database migration status",
	Run: func(cmd *cobra.Command, args []string) {
		database, err := db.Connect(cfg.DatabaseURL)
		if err != nil {
			slog.Error("failed to connect to database", "error", err)
			os.Exit(1)
		}
		defer database.Close()

		statuses, err := database.MigrationStatus(context.Background())
		if err != nil {
			slog.Error("failed to check migration status", "error", err)
			os.Exit(1)
		}
		for _, s := range statuses {
			state := "pending"
			if s.Applied {
				state = "applied"
			}
			cmd.Printf("[%s] %s_%s\n", state, s.Version, s.Name)
		}
	},
}

func init() {
	config.BindFlags(rootCmd.PersistentFlags())
	rootCmd.PersistentFlags().Bool("skip-migrations", false, "Skip running migrations on startup")

	// Hide config flags from the brief usage shown on errors.
	config.HideFlags(rootCmd.PersistentFlags())

	// When --help is explicitly requested, show all flags including the hidden ones.
	defaultHelp := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		config.UnhideFlags(cmd.PersistentFlags())
		defaultHelp(cmd, args)
	})

	migrateDownCmd.Flags().IntVar(&migrateDownSteps, "steps", 1, "Number of migrations to roll back")
	migrateCmd.AddCommand(migrateUpCmd, migrateDownCmd, migrateStatusCmd)
	rootCmd.AddCommand(migrateCmd)
}

var rootCmd = &cobra.Command{
	Use:   "mailaroo",
	Short: "MAILAROO is an all-in-one email platform",
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		var err error
		cfg, err = config.LoadConfig()
		if err != nil {
			slog.Error("failed to load configuration", "error", err)
			os.Exit(1)
		}
		skipMigrations, _ = cmd.Root().PersistentFlags().GetBool("skip-migrations")
	},
	Run: func(cmd *cobra.Command, args []string) {
		// Default behavior is to start the server
		runServe()
	},
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		slog.Error("command execution failed", "error", err)
		os.Exit(1)
	}
}

func runServe() {
	initLogger(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("Configuration loaded", "config", cfg.Sanitized())

	slog.Info("Starting MAILAROO Monolith...")

	database, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer database.Close()

	if !skipMigrations {
		runMigrations(ctx, database)
	}

	var store storage.Storage
	switch cfg.StorageType {
	case "local":
		store, err = storage.NewLocalStorage(cfg.LocalStorage)
	case "s3":
		store, err = storage.NewS3Storage(ctx, cfg.S3Storage)
	case "gcs":
		store, err = storage.NewGCSStorage(ctx, cfg.GCSStorage)
	default:
		slog.Error("unknown storage type", "type", cfg.StorageType)
		os.Exit(1)
	}
	if err != nil {
		slog.Error("failed to initialize storage", "error", err)
		os.Exit(1)
	}

	hub := web.NewHub()

	csrfKey, csrfGenerated, csrfKeyPath, err := cfg.EnsureCSRFAuthKey()
	if err != nil {
		slog.Error("invalid CSRF auth key", "error", err)
		os.Exit(1)
	}
	if csrfGenerated {
		slog.Info("Generated and saved CSRF auth key", "path", csrfKeyPath)
	} else if csrfKeyPath != "" {
		slog.Info("Loaded CSRF auth key from file", "path", csrfKeyPath)
	}
	proxyKey, err := proxy.DeriveKey(csrfKey)
	if err != nil {
		slog.Error("failed to derive proxy signing key", "error", err)
		os.Exit(1)
	}
	signURL := func(rawURL string) string { return proxy.SignURL(proxyKey, rawURL) }

	mailSvc := mail.NewService(database, store, cfg.Compression, signURL)
	rspamdClient := rspamd.NewClient(cfg.Spam.RspamdURL)

	classifierClient, err := classifier.New(cfg.Classifier)
	if err != nil {
		slog.Error("failed to create classifier", "error", err)
		os.Exit(1)
	}

	ingestionPipeline := pipeline.NewPipeline(cfg, database, store, hub, mailSvc, rspamdClient, classifierClient)

	var dkimSigner *outbound.DKIMSigner
	dkimEncKey, err := cfg.DKIMEncryptionKeyBytes()
	if err != nil {
		slog.Error("invalid DKIM encryption key", "error", err)
		os.Exit(1)
	}
	if dkimEncKey != nil {
		dkimSigner = outbound.NewDKIMSigner(database, dkimEncKey)
	}
	mta := outbound.NewMTA(cfg.SMTP.Domain, cfg.SMTP.Relay, dkimSigner, cfg.SMTP.RequireTLS)

	smtpServers, err := smtp.CreateServers(cfg.SMTP, cfg.RateLimit, database, database, ingestionPipeline, database, database, dkimSigner)
	if err != nil {
		slog.Error("failed to initialize SMTP servers", "error", err)
		os.Exit(1)
	}

	webServer := web.NewServer(web.ServerConfig{
		Config:      *cfg,
		DB:          database,
		AdminDB:     database,
		RateLimitDB: database,
		Storage:     store,
		Hub:         hub,
		Sender:      mta,
		Mail:        mailSvc,
		Rspamd:      rspamdClient,
		DKIMEncKey:  dkimEncKey,
	})

	// Services
	var smtpWG sync.WaitGroup
	smtpWG.Add(1)
	go func() {
		defer smtpWG.Done()
		runSmtp(ctx, smtpServers)
	}()

	go runOutboundQueue(ctx, database, mta)
	go runRateLimitCleaner(ctx, database)
	go runTrashPurge(ctx, database, store)

	var webWG sync.WaitGroup
	webWG.Add(1)
	go func() {
		defer webWG.Done()
		runWebServer(ctx, cfg, webServer)
	}()

	<-ctx.Done()
	slog.Info("Shutting down MAILAROO...")

	// Wait for SMTP servers to stop accepting new mail and finish active transactions.
	smtpWG.Wait()

	// Drain in-flight async pipeline work (e.g. classify_email workers) before closing DB.
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer drainCancel()
	if err := ingestionPipeline.Close(drainCtx); err != nil {
		slog.Error("pipeline drain failed", "error", err)
	}

	// Wait for web server shutdown to finish before defer database.Close().
	webWG.Wait()
	slog.Info("MAILAROO shutdown complete")
}

func runSmtp(ctx context.Context, servers []*gosmtp.Server) {
	log := slog.With("service", "smtp")
	log.Info("Starting SMTP servers")
	for _, s := range servers {
		go func(s *gosmtp.Server) {
			smtp.StartServer(s)
		}(s)
	}
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(shutdownCtx); err != nil && err != gosmtp.ErrServerClosed {
			log.Error("SMTP server graceful shutdown failed, closing", "addr", s.Addr, "error", err)
			_ = s.Close()
		}
	}
	log.Info("Stopped SMTP servers")

}

func runOutboundQueue(ctx context.Context, database *db.DB, mta *outbound.MTA) {
	log := slog.With("service", "outbound")
	log.Info("Starting outbound queue")
	outbound.NewQueue(database, mta).Start(ctx)
	<-ctx.Done()
	log.Info("Stopped outbound queue")
}

func runRateLimitCleaner(ctx context.Context, database *db.DB) {
	log := slog.With("service", "main")
	log.Info("Starting rate limit cleaner")
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := database.PurgeExpiredRateLimitData(context.Background()); err != nil {
				log.Error("failed to purge expired rate limit data", "error", err)
			}
		case <-ctx.Done():
			log.Info("Stopped rate limit cleaner")
			return
		}
	}
}

func runTrashPurge(ctx context.Context, database *db.DB, store storage.Storage) {
	log := slog.With("service", "purge")
	log.Info("Starting trash purge")
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	trashpurge.Run(database, store)
	for {
		select {
		case <-ticker.C:
			trashpurge.Run(database, store)
		case <-ctx.Done():
			log.Info("Stopped trash purge")
			return
		}
	}
}

func runWebServer(ctx context.Context, cfg *config.Config, webServer *web.Server) {
	defer webServer.Close()
	log := slog.With("service", "web")
	log.Info("Starting web server")

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.WebPort),
		Handler:           webServer.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		var err error
		if len(cfg.Web.CertFile) > 0 && len(cfg.Web.CertKeyFile) > 0 {
			log.Info("Starting Secure Webmail interface", "port", cfg.WebPort)
			err = srv.ListenAndServeTLS(cfg.Web.CertFile, cfg.Web.CertKeyFile)
		} else {
			log.Info("Starting Webmail interface", "port", cfg.WebPort)
			err = srv.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			log.Error("Web server failed", "error", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("Web server shutdown failed", "error", err)
	}
	log.Info("Stopped web server")
}

func initLogger(cfg *config.Config) {
	var level slog.Level
	switch strings.ToLower(cfg.Log.Level) {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	var handler slog.Handler
	if strings.ToLower(cfg.Log.Format) == "json" {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	} else {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	}

	logger := slog.New(handler)
	slog.SetDefault(logger)
}

func runMigrations(ctx context.Context, database *db.DB) {
	slog.Info("Running database migrations...")
	applied, err := database.MigrateUp(ctx)
	if err != nil {
		slog.Error("database migration failed", "error", err)
		os.Exit(1)
	}
	for _, m := range applied {
		slog.Info("Applied migration", "version", m.Version, "name", m.Name)
	}
	slog.Info("Database migrations completed", "applied", len(applied))
}

func runMigrateUpCLI(cmd *cobra.Command) {
	database, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer database.Close()

	applied, err := database.MigrateUp(context.Background())
	if err != nil {
		slog.Error("database migration failed", "error", err)
		os.Exit(1)
	}
	if len(applied) == 0 {
		cmd.Println("Database is already up to date.")
		return
	}
	for _, m := range applied {
		cmd.Printf("Applied %s_%s\n", m.Version, m.Name)
	}
}
