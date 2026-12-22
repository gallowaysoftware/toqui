package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all configuration for the Toqui backend.
// Values are loaded in three layers:
//  1. Parse env/.env.{TARGET_ENV} file (no-overwrite of existing env vars)
//  2. Read os.Getenv() with defaults
//  3. Resolve gcsm:// prefixes via GCP Secret Manager
type Config struct {
	// TargetEnv is the environment name: "local", "staging", or "prod".
	TargetEnv string

	Port        string
	DatabaseURL string

	// Google OAuth. Optional — when GoogleClientID or GoogleClientSecret
	// is empty, the GoogleLogin RPC returns Unimplemented and the
	// /auth/google/* HTTP routes return 501. Self-hosters who don't want
	// to provision a Google OAuth client get email+password only.
	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURI  string

	// JWT
	JWTSecret string

	// AI providers
	AnthropicAPIKey string

	// Gemini — supports two backends (both use Gemini 3 models):
	// 1. Developer API (generativelanguage.googleapis.com) — uses API key
	// 2. Vertex AI (aiplatform.googleapis.com, global endpoint) — uses ADC
	// When GeminiAPIKey is set, the Developer API is used (preferred).
	// When only VertexAIProjectID is set, Vertex AI is used as fallback.
	GeminiAPIKey      string // Gemini Developer API key (from Secret Manager)
	VertexAIProjectID string // GCP project for Vertex AI calls (fallback)
	VertexAILocation  string // Overridden to "global" for Gemini 3 (config default: us-central1)

	// OpenAI — talks to any OpenAI-compatible /v1/chat/completions endpoint.
	// Set OpenAIBaseURL to point at Ollama (http://host:11434/v1),
	// OpenRouter (https://openrouter.ai/api/v1), vLLM, LM Studio,
	// Together AI, etc. Empty defaults to https://api.openai.com/v1.
	OpenAIAPIKey  string
	OpenAIBaseURL string
	// OpenAIExtraBody is raw JSON merged into every OpenAI request (see
	// ai.ParseOpenAIExtraBody), e.g. to turn off a local model's thinking.
	OpenAIExtraBody string

	// Cost control
	DailyAITokenBudget int // Max total tokens per day (0 = unlimited) — legacy in-memory guard

	// AI daily cost budget — DB-backed hard limit on total AI spend per day.
	// Expressed in cents (e.g. 50000 = $500/day). 0 = unlimited.
	AIDailyBudgetCents int

	// GCP project ID used for Secret Manager resolution, telemetry, and as
	// the Vertex AI project fallback. Historically named after Firestore,
	// which no longer stores anything (chat moved to Postgres); the env var
	// name is kept for deploy compatibility.
	FirestoreProjectID string

	// Frontend URL for CORS (primary origin)
	FrontendURL string

	// CORSAllowedOrigins is the full list of allowed CORS origins.
	// If empty, defaults to FrontendURL only.
	CORSAllowedOrigins []string

	// WebAuthnRPID overrides the passkey relying-party id, which otherwise is
	// FrontendURL's host. Set it to a parent domain to share passkeys across
	// subdomains; changing it later orphans every passkey already registered.
	WebAuthnRPID string

	// Google APIs (tools)
	GoogleCustomSearchAPIKey string
	GoogleCustomSearchCX     string
	GooglePlacesAPIKey       string
	// Geocoder picks the service that finds map positions for itinerary
	// items: "google", "nominatim" or "off". Empty keeps the old behaviour,
	// Google when its key is set.
	Geocoder           string
	NominatimURL       string
	NominatimUserAgent string

	// Web search backend for the web_search tool: "google" | "searxng" |
	// "" (auto: SearXNG if SEARXNG_URL is set, else Google if its keys are
	// set, else a graceful stub).
	SearchProvider string
	SearXNGURL     string
	// SearXNGToken, when set, is sent as a Bearer token — for instances
	// behind an authenticating proxy.
	SearXNGToken string

	// Generic OIDC / SSO login (Authelia, Authentik, Keycloak, ...). Enabled
	// when Issuer + ClientID + ClientSecret are all set. Google stays a
	// separate, independent option.
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCProviderName string // display name for the sign-in button (default "SSO")
	OIDCRedirectURI  string // fallback redirect; clients normally send their own
	// When false (default), a login is rejected unless the ID token asserts
	// email_verified:true. Set OIDC_ALLOW_UNVERIFIED_EMAIL=true only for an
	// IdP that omits the claim AND that you trust to own its email namespace
	// — otherwise an unverified email is an account-takeover vector, since
	// identity is keyed on the email.
	OIDCAllowUnverifiedEmail bool

	// AI provider priority: "gemini" (default) or "claude"
	AIProvider string

	// LLM response caching
	LLMCacheEnabled bool
	LLMCacheTTL     time.Duration

	// Email (Resend) for transactional emails
	ResendAPIKey string
	EmailFrom    string

	// Signup restrictions
	AllowedEmailDomains []string // Empty = allow all

	// GDPR export storage
	GCSExportBucket string // GCS bucket for GDPR data exports (empty = local filesystem fallback)
	ExportLocalDir  string // Local directory for exports when GCS is not configured

	// ChatRetentionDays controls how long chat history survives after a
	// trip completes (and how long idle selection-mode chats are kept).
	// 0 disables the purge entirely — chat is kept until the trip or
	// account is deleted.
	ChatRetentionDays int

	// IMAP booking-import poller. Enabled only when Host + Username +
	// Password are all set. Watches a mailbox users forward booking
	// confirmations to; each message is matched to its sender's account
	// and ingested. Off by default.
	IMAPHost         string
	IMAPPort         int
	IMAPUsername     string
	IMAPPassword     string
	IMAPMailbox      string        // default "INBOX"
	IMAPPollInterval time.Duration // default 60s
	IMAPTLS          bool          // default true; false only for local/testing

	// Resend inbound-email webhook, an alternative to IMAP for booking
	// import. Enabled when ResendAPIKey (above) and the signing secret are
	// both set; the key must be allowed to read received emails.
	ResendWebhookSecret    string
	ResendRequireDMARCPass bool
}

// Load builds a Config using the three-layer loading strategy:
// env file → os.Getenv with defaults → GCP Secret Manager resolution.
func Load() (*Config, error) {
	env := getEnv("TARGET_ENV", "local")

	// Layer 1: load env file (does not overwrite existing env vars)
	if err := loadEnvFile(env); err != nil {
		return nil, fmt.Errorf("load env file for %s: %w", env, err)
	}

	// Layer 2: read env vars with defaults
	cfg := &Config{
		TargetEnv:                env,
		Port:                     getEnv("PORT", "8090"),
		DatabaseURL:              getEnv("DATABASE_URL", "postgres://toqui:toqui@localhost:5432/toqui?sslmode=disable"),
		GoogleClientID:           os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret:       os.Getenv("GOOGLE_CLIENT_SECRET"),
		GoogleRedirectURI:        getEnv("GOOGLE_REDIRECT_URI", "http://localhost:8090/auth/google/callback"),
		JWTSecret:                getEnv("JWT_SECRET", "dev-secret-change-in-production"),
		AnthropicAPIKey:          os.Getenv("ANTHROPIC_API_KEY"),
		GeminiAPIKey:             os.Getenv("GEMINI_API_KEY"),
		VertexAIProjectID:        os.Getenv("VERTEX_AI_PROJECT_ID"),
		VertexAILocation:         getEnv("VERTEX_AI_LOCATION", "us-central1"),
		OpenAIAPIKey:             os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:            os.Getenv("OPENAI_BASE_URL"),
		OpenAIExtraBody:          os.Getenv("OPENAI_EXTRA_BODY"),
		DailyAITokenBudget:       getEnvInt("DAILY_AI_TOKEN_BUDGET", 0),
		AIDailyBudgetCents:       getEnvInt("AI_DAILY_BUDGET_CENTS", 0),
		FirestoreProjectID:       getEnv("FIRESTORE_PROJECT_ID", "toqui-dev"),
		FrontendURL:              getEnv("FRONTEND_URL", "http://localhost:3000"),
		GoogleCustomSearchAPIKey: os.Getenv("GOOGLE_CUSTOM_SEARCH_API_KEY"),
		GoogleCustomSearchCX:     os.Getenv("GOOGLE_CUSTOM_SEARCH_CX"),
		GooglePlacesAPIKey:       os.Getenv("GOOGLE_PLACES_API_KEY"),
		Geocoder:                 os.Getenv("GEOCODER"),
		NominatimURL:             os.Getenv("NOMINATIM_URL"),
		NominatimUserAgent:       os.Getenv("NOMINATIM_USER_AGENT"),
		SearchProvider:           strings.ToLower(strings.TrimSpace(os.Getenv("SEARCH_PROVIDER"))),
		SearXNGURL:               strings.TrimSpace(os.Getenv("SEARXNG_URL")),
		SearXNGToken:             strings.TrimSpace(os.Getenv("SEARXNG_TOKEN")),
		OIDCIssuer:               strings.TrimSpace(os.Getenv("OIDC_ISSUER")),
		OIDCClientID:             strings.TrimSpace(os.Getenv("OIDC_CLIENT_ID")),
		OIDCClientSecret:         strings.TrimSpace(os.Getenv("OIDC_CLIENT_SECRET")),
		OIDCProviderName:         strings.TrimSpace(os.Getenv("OIDC_PROVIDER_NAME")),
		OIDCRedirectURI:          strings.TrimSpace(os.Getenv("OIDC_REDIRECT_URI")),
		OIDCAllowUnverifiedEmail: strings.EqualFold(strings.TrimSpace(os.Getenv("OIDC_ALLOW_UNVERIFIED_EMAIL")), "true"),
		AIProvider:               getEnv("AI_PROVIDER", "gemini"),
		LLMCacheEnabled:          getEnvBool("LLM_CACHE_ENABLED", true),
		LLMCacheTTL:              getEnvDuration("LLM_CACHE_TTL", time.Hour),
		AllowedEmailDomains:      parseCSVEnv("ALLOWED_EMAIL_DOMAINS"),
		ResendAPIKey:             os.Getenv("RESEND_API_KEY"),
		EmailFrom:                getEnv("EMAIL_FROM", "Toqui <hello@toqui.travel>"),
		CORSAllowedOrigins:       parseCSVEnv("CORS_ALLOWED_ORIGINS"),
		WebAuthnRPID:             strings.TrimSpace(os.Getenv("WEBAUTHN_RP_ID")),
		GCSExportBucket:          getEnv("GCS_EXPORT_BUCKET", ""),
		ExportLocalDir:           getEnv("EXPORT_LOCAL_DIR", "/tmp/toqui-exports"),
		ChatRetentionDays:        getEnvInt("CHAT_RETENTION_DAYS", 90),
		IMAPHost:                 os.Getenv("IMAP_HOST"),
		IMAPPort:                 getEnvInt("IMAP_PORT", 993),
		IMAPUsername:             os.Getenv("IMAP_USERNAME"),
		IMAPPassword:             os.Getenv("IMAP_PASSWORD"),
		IMAPMailbox:              getEnv("IMAP_MAILBOX", "INBOX"),
		IMAPPollInterval:         getEnvDuration("IMAP_POLL_INTERVAL", 60*time.Second),
		IMAPTLS:                  getEnvBool("IMAP_TLS", true),
		ResendWebhookSecret:      strings.TrimSpace(os.Getenv("RESEND_WEBHOOK_SECRET")),
		ResendRequireDMARCPass:   getEnvBool("RESEND_REQUIRE_DMARC_PASS", true),
	}

	// Layer 3: resolve gcsm:// references
	if err := resolveSecrets(cfg); err != nil {
		return nil, fmt.Errorf("resolve secrets: %w", err)
	}

	if cfg.JWTSecret == "dev-secret-change-in-production" {
		if cfg.TargetEnv != "local" {
			return nil, fmt.Errorf("JWT_SECRET must be set in %s environment (default dev secret is not allowed)", cfg.TargetEnv)
		}
		slog.Warn("using default JWT secret — set JWT_SECRET for non-local environments")
	}

	slog.Info("config loaded", "env", env, "port", cfg.Port)
	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		slog.Warn("invalid integer env var, using default", "key", key, "value", v, "default", fallback)
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		slog.Warn("invalid boolean env var, using default", "key", key, "value", v, "default", fallback)
		return fallback
	}
	return b
}

func parseCSVEnv(key string) []string {
	v := os.Getenv(key)
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		slog.Warn("invalid duration env var, using default", "key", key, "value", v, "default", fallback)
		return fallback
	}
	return d
}
