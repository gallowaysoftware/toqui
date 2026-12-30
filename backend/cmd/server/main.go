package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	gcstorage "cloud.google.com/go/storage"
	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/config"
	"github.com/gallowaysoftware/toqui/backend/internal/csrf"
	"github.com/gallowaysoftware/toqui/backend/internal/db"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/email"
	"github.com/gallowaysoftware/toqui/backend/internal/emailimport"
	"github.com/gallowaysoftware/toqui/backend/internal/exportstorage"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/lifecycle"
	"github.com/gallowaysoftware/toqui/backend/internal/location"
	"github.com/gallowaysoftware/toqui/backend/internal/middleware"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
	"github.com/gallowaysoftware/toqui/backend/internal/places"
	"github.com/gallowaysoftware/toqui/backend/internal/ratelimit"
	"github.com/gallowaysoftware/toqui/backend/internal/requestid"
	"github.com/gallowaysoftware/toqui/backend/internal/telemetry"
	"github.com/gallowaysoftware/toqui/backend/internal/theme"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
	"github.com/gallowaysoftware/toqui/backend/internal/validate"

	toquiv1connect "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1/toquiv1connect"
)

func main() {
	startTime := time.Now()
	ctx := context.Background()

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config failed", "error", err)
		os.Exit(1)
	}

	// OpenTelemetry tracing + metrics — non-fatal, server continues without telemetry if init fails.
	// Resolves gcsm:// in OTEL_EXPORTER_OTLP_HEADERS via GCP Secret Manager.
	otelShutdown, otelErr := telemetry.Init(ctx, "toqui-backend", cfg.FirestoreProjectID)
	if otelErr != nil {
		slog.Error("failed to initialize OpenTelemetry, continuing without telemetry", "error", otelErr)
	}
	if otelShutdown != nil {
		defer func() {
			if err := otelShutdown(context.Background()); err != nil {
				slog.Error("OpenTelemetry shutdown error", "error", err)
			}
		}()
	}

	// OpenTelemetry metrics instruments — safe no-ops when exporter is not configured.
	otelMetrics, metricsErr := telemetry.NewMetrics()
	if metricsErr != nil {
		slog.Error("failed to create OpenTelemetry metrics, continuing without metrics", "error", metricsErr)
	}

	// Use JSON structured logging in non-local environments for Cloud Logging.
	// Cloud Logging automatically parses JSON from stdout and indexes severity,
	// message, and structured fields for querying and alerting.
	if cfg.TargetEnv != "local" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		})))
	}

	// Database
	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect to database failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	// Auth
	authSvc := auth.NewService(
		cfg.GoogleClientID,
		cfg.GoogleClientSecret,
		cfg.GoogleRedirectURI,
		cfg.JWTSecret,
	)

	// Google OAuth is optional. Self-hosters who don't configure
	// GOOGLE_CLIENT_ID + GOOGLE_CLIENT_SECRET get email+password only;
	// GoogleLogin returns Unimplemented and /auth/google/* returns 501.
	googleOAuthEnabled := cfg.GoogleClientID != "" && cfg.GoogleClientSecret != ""
	if googleOAuthEnabled {
		slog.Info("google oauth enabled")
	} else {
		slog.Info("google oauth disabled (GOOGLE_CLIENT_ID and/or GOOGLE_CLIENT_SECRET not set) — email+password only")
	}

	// Allow frontend origins to use their own /auth/callback as redirect URI.
	// This is needed because the SPA sends the auth code to GoogleLogin with
	// the frontend callback URL, not the backend's server-side redirect URI.
	for _, origin := range append(cfg.CORSAllowedOrigins, cfg.FrontendURL) {
		if origin != "" {
			auth.AllowedRedirectURIs[origin+"/auth/callback"] = true
		}
	}

	// AI Provider — Gemini primary (cost-effective), Claude fallback.
	// OpenAI (or any OpenAI-compatible endpoint via OPENAI_BASE_URL —
	// Ollama, OpenRouter, vLLM, LM Studio, Together AI, etc.) is opt-in
	// via AI_PROVIDER=openai or as the only configured provider for
	// self-hosters.
	// Override with AI_PROVIDER=claude to reverse priority.
	var aiProvider ai.Provider
	{
		// Resolve Vertex AI project ID: explicit env > Firestore project (same GCP project).
		vertexProjectID := cfg.VertexAIProjectID
		if vertexProjectID == "" {
			vertexProjectID = cfg.FirestoreProjectID
		}

		var geminiProvider ai.Provider
		var claudeProvider ai.Provider
		var openAIProvider ai.Provider

		// Prefer Developer API when API key is available;
		// fall back to Vertex AI (global endpoint) otherwise.
		// Both paths use Gemini 3 models.
		if gp, err := ai.NewGeminiProvider(cfg.GeminiAPIKey, vertexProjectID, cfg.VertexAILocation); err != nil {
			slog.Warn("failed to initialize Gemini provider", "error", err)
		} else {
			geminiProvider = gp
		}

		if cfg.AnthropicAPIKey != "" {
			claudeProvider = ai.NewClaudeProvider(cfg.AnthropicAPIKey)
			slog.Info("AI provider initialized", "provider", "claude")
		}

		if cfg.OpenAIAPIKey != "" {
			extraBody, err := ai.ParseOpenAIExtraBody(cfg.OpenAIExtraBody)
			if err != nil {
				slog.Error("invalid OpenAI config", "error", err)
				os.Exit(1)
			}
			openAIProvider = ai.NewOpenAIProvider(cfg.OpenAIAPIKey, cfg.OpenAIBaseURL).WithExtraBody(extraBody)
			slog.Info("AI provider initialized",
				"provider", "openai",
				"base_url_override", cfg.OpenAIBaseURL != "",
				"extra_body_keys", len(extraBody),
			)
		}

		switch cfg.AIProvider {
		case "openai":
			if openAIProvider != nil {
				// Prefer Gemini as fallback when available, otherwise Claude.
				fallback := geminiProvider
				if fallback == nil {
					fallback = claudeProvider
				}
				aiProvider = ai.NewFallbackProvider(openAIProvider, fallback)
				slog.Info("AI provider priority", "primary", "openai")
			} else if geminiProvider != nil {
				aiProvider = geminiProvider
				slog.Warn("AI_PROVIDER=openai but OPENAI_API_KEY not set, using Gemini only")
			} else if claudeProvider != nil {
				aiProvider = claudeProvider
				slog.Warn("AI_PROVIDER=openai but OPENAI_API_KEY not set, using Claude only")
			}
		case "claude":
			if claudeProvider != nil {
				aiProvider = ai.NewFallbackProvider(claudeProvider, geminiProvider)
				slog.Info("AI provider priority", "primary", "claude", "fallback", "gemini")
			} else if geminiProvider != nil {
				aiProvider = geminiProvider
				slog.Warn("AI_PROVIDER=claude but ANTHROPIC_API_KEY not set, using Gemini only")
			}
		default: // "gemini" or unset
			if geminiProvider != nil {
				aiProvider = ai.NewFallbackProvider(geminiProvider, claudeProvider)
				slog.Info("AI provider priority", "primary", "gemini", "fallback", "claude")
			} else if claudeProvider != nil {
				aiProvider = claudeProvider
				slog.Warn("Gemini unavailable, using Claude only")
			} else if openAIProvider != nil {
				// No explicit selection and no Gemini/Claude creds — auto-fall
				// through to OpenAI when it's the only thing configured. This
				// is the common self-host case.
				aiProvider = openAIProvider
				slog.Info("AI provider priority", "primary", "openai", "reason", "only_provider_configured")
			}
		}
	}

	// Tool registry — register global tools available in all chat modes.
	// web_search and place_lookup are ALWAYS registered: when configured they
	// hit their backend; when not, they return a success-shaped "unavailable"
	// response (NOT an error) so the AI never treats it as a failure, never
	// retries, and falls back to parametric knowledge with a clear caveat
	// (#194, Run 4 R-16). Both tools are advertised in the persona prompt, so
	// they must exist in the registry regardless of configuration.
	toolRegistry := tools.NewRegistry()

	// web_search backend selection: SEARCH_PROVIDER picks explicitly, else
	// auto (SearXNG if SEARXNG_URL set, else Google if its keys are set).
	googleSearchConfigured := cfg.GoogleCustomSearchAPIKey != "" && cfg.GoogleCustomSearchCX != ""
	switch {
	case cfg.SearchProvider == "searxng" || (cfg.SearchProvider == "" && cfg.SearXNGURL != ""):
		if cfg.SearXNGURL != "" {
			toolRegistry.Register(tools.NewWebSearchSearXNG(cfg.SearXNGURL, cfg.SearXNGToken))
			slog.Info("web_search tool registered (SearXNG backend)", "url", cfg.SearXNGURL, "token", cfg.SearXNGToken != "")
		} else {
			toolRegistry.Register(tools.NewWebSearchStub())
			slog.Warn("web_search: SEARCH_PROVIDER=searxng but SEARXNG_URL not set — registered as stub")
		}
	case cfg.SearchProvider == "google" || (cfg.SearchProvider == "" && googleSearchConfigured):
		if googleSearchConfigured {
			toolRegistry.Register(tools.NewWebSearch(cfg.GoogleCustomSearchAPIKey, cfg.GoogleCustomSearchCX))
			slog.Info("web_search tool registered (Google Custom Search backend)")
		} else {
			toolRegistry.Register(tools.NewWebSearchStub())
			slog.Warn("web_search: SEARCH_PROVIDER=google but GOOGLE_CUSTOM_SEARCH_API_KEY/CX not set — registered as stub")
		}
	default:
		toolRegistry.Register(tools.NewWebSearchStub())
		slog.Warn("web_search tool registered as stub — no search backend configured (set SEARXNG_URL, or GOOGLE_CUSTOM_SEARCH_API_KEY + CX); tool returns 'no_web_access' to the AI")
	}

	// place_lookup: Google Places when a key is set, else a graceful stub.
	if cfg.GooglePlacesAPIKey != "" {
		toolRegistry.Register(tools.NewPlaceLookup(cfg.GooglePlacesAPIKey))
		slog.Info("place_lookup tool registered (Google Places backend)")
	} else {
		toolRegistry.Register(tools.NewPlaceLookupStub())
		slog.Warn("place_lookup tool registered as stub — GOOGLE_PLACES_API_KEY not set; tool returns 'no_place_data' to the AI")
	}

	// Chat store (Postgres-backed)
	chatStr := chatstore.New(pool)

	// Personas — composer generates expert identities via AI, falls back to templates
	var identityGen persona.IdentityGenerator
	if aiProvider != nil {
		identityGen = newAIIdentityGenerator(aiProvider)
	}
	personaComposer := persona.NewComposer(identityGen)
	personaRegistry := persona.NewRegistry(personaComposer)

	// Theme tagger — uses AI to classify trip themes
	var themeSvc *theme.Service
	if aiProvider != nil {
		tagger := persona.NewThemeTagger(newSimpleChatFn(aiProvider))
		themeSvc = theme.NewService(pool, tagger)
	}

	if aiProvider == nil {
		slog.Error("no AI provider available — set GEMINI_API_KEY, ANTHROPIC_API_KEY, or OPENAI_API_KEY (+ OPENAI_BASE_URL for OpenAI-compatible endpoints)")
		os.Exit(1)
	}

	// Services
	tripSvc := trip.NewService(pool)
	chatSvc := chat.NewService(aiProvider, chatStr, toolRegistry, personaRegistry)

	// LLM response cache — avoids redundant LLM calls for popular destination intros.
	if cfg.LLMCacheEnabled {
		responseCache := ai.NewResponseCache(ai.WithTTL(cfg.LLMCacheTTL))
		chatSvc.SetCache(responseCache)
		slog.Info("llm response cache enabled", "ttl", cfg.LLMCacheTTL)
	}

	// Daily token budget — legacy in-memory global limit across all AI calls.
	if cfg.DailyAITokenBudget > 0 {
		tokenBudget := ai.NewTokenBudget(cfg.DailyAITokenBudget)
		chatSvc.SetBudget(tokenBudget)
		slog.Info("daily AI token budget configured (legacy)", "limit", cfg.DailyAITokenBudget)
	}

	bookingSvc := booking.NewService(pool, aiProvider)
	locationSvc := location.NewService(cfg.GooglePlacesAPIKey)
	locationCache := location.NewCache(location.DefaultCacheTTL)
	lifecycleSvc := lifecycle.NewService(pool, chatStr)
	lifecycleSvc.SetChatRetentionDays(cfg.ChatRetentionDays)
	// Log the effective (clamped) value, not the raw env value.
	if days := lifecycleSvc.ChatRetentionDays(); days == 0 {
		slog.Info("chat retention disabled — chat history kept until trip/account deletion")
	} else {
		slog.Info("chat retention configured", "days", days)
	}

	// GDPR export storage — GCS in production, local filesystem for development.
	if cfg.GCSExportBucket != "" {
		gcsClient, gcsErr := gcstorage.NewClient(ctx)
		if gcsErr != nil {
			slog.Error("failed to create GCS client for export storage", "error", gcsErr)
		} else {
			lifecycleSvc.SetExportStore(exportstorage.NewGCSStore(gcsClient, cfg.GCSExportBucket))
			slog.Info("GDPR export storage: GCS", "bucket", cfg.GCSExportBucket)
		}
	} else {
		localStore, localErr := exportstorage.NewLocalStore(cfg.ExportLocalDir)
		if localErr != nil {
			slog.Error("failed to create local export store", "error", localErr)
		} else {
			lifecycleSvc.SetExportStore(localStore)
			slog.Info("GDPR export storage: local filesystem", "dir", cfg.ExportLocalDir)
		}
	}
	if otelMetrics != nil {
		chatSvc.SetAITokenMetric(otelMetrics.AITokenUsage)
	}

	// Interceptors — handles both unary and streaming RPCs
	rateLimiter := ratelimit.NewInterceptor(10, 60)
	if otelMetrics != nil {
		rateLimiter.SetRateLimitHitsMetric(otelMetrics.RateLimitHits)
	}
	defer rateLimiter.Stop()

	queries := dbgen.New(pool)

	interceptors := connect.WithInterceptors(
		validate.NewInterceptor(),
		auth.NewAuthInterceptor(authSvc),
		rateLimiter,
	)

	// Register handlers
	mux := http.NewServeMux()

	// Auth lockout — block IPs after 5 failed auth attempts within 15 minutes, for 15 minutes.
	authLimiter := ratelimit.NewAuthLimiter(5, 15*time.Minute, 15*time.Minute)
	defer authLimiter.Stop()

	// Generic OIDC / SSO (Authelia, Authentik, ...) — independent of Google.
	// Discovery is lazy, so a nil-check on config is all we need at boot.
	var oidcProvider *auth.OIDCProvider
	if cfg.OIDCIssuer != "" && cfg.OIDCClientID != "" && cfg.OIDCClientSecret != "" {
		oidcProvider = auth.NewOIDCProvider(cfg.OIDCIssuer, cfg.OIDCClientID, cfg.OIDCClientSecret, cfg.OIDCRedirectURI, cfg.OIDCProviderName, cfg.OIDCAllowUnverifiedEmail)
		slog.Info("oidc sso enabled", "issuer", cfg.OIDCIssuer, "provider", oidcProvider.Name(), "allow_unverified_email", cfg.OIDCAllowUnverifiedEmail)
	} else {
		slog.Info("oidc sso disabled — OIDC_ISSUER/CLIENT_ID/CLIENT_SECRET not all set")
	}

	var passkeys *auth.Passkeys
	if rpID, origins, err := auth.PasskeyRelyingParty(cfg.FrontendURL, cfg.CORSAllowedOrigins, cfg.WebAuthnRPID); err != nil {
		slog.Warn("passkeys disabled", "reason", err.Error())
	} else if passkeys, err = auth.NewPasskeys(rpID, origins); err != nil {
		slog.Warn("passkeys disabled", "reason", err.Error())
	} else {
		slog.Info("passkeys enabled", "rp_id", rpID, "origins", origins)
	}

	authHandler := handlers.NewAuthHandler(authSvc, pool, lifecycleSvc, cfg.AllowedEmailDomains, authLimiter).
		WithGoogleOAuthEnabled(googleOAuthEnabled).
		WithOIDC(oidcProvider).
		WithPasskeys(passkeys)
	geocoder, err := places.NewGeocoder(places.Config{
		Service:            cfg.Geocoder,
		GoogleAPIKey:       cfg.GooglePlacesAPIKey,
		NominatimURL:       cfg.NominatimURL,
		NominatimUserAgent: cfg.NominatimUserAgent,
	})
	if err != nil {
		slog.Error("place lookup misconfigured", "error", err)
		os.Exit(1)
	}
	locator := places.NewLocator(places.NewPGStore(pool), geocoder)
	if geocoder != nil {
		slog.Info("place lookup enabled", "service", geocoder.Name())
	}

	tripHandler := handlers.NewTripHandler(tripSvc, lifecycleSvc, themeSvc, dbgen.New(pool)).
		WithLocator(locator)
	chatHandler := handlers.NewChatHandler(chatSvc, tripSvc, themeSvc, locationCache, locationSvc, pool).
		WithLocator(locator).
		WithAIProvider(aiProvider)
	bookingHandler := handlers.NewBookingHandler(bookingSvc, queries)
	locationHandler := handlers.NewLocationHandler(locationSvc, locationCache)
	personaHandler := handlers.NewPersonaHandler(personaRegistry, pool)
	secureCookies := cfg.TargetEnv != "local"
	if cfg.TargetEnv != "local" {
		auth.SetAuthCookieDomain(".toqui.travel")
	}
	// Email sender for transactional emails (verification, invites, welcome emails)
	var emailSender *email.Sender
	if cfg.ResendAPIKey != "" {
		emailSender = email.NewSender(cfg.ResendAPIKey, cfg.EmailFrom)
	} else if cfg.TargetEnv != "local" {
		slog.Warn("RESEND_API_KEY not configured — transactional emails will be skipped")
	}
	oauthHandler := handlers.NewOAuthHandler(authSvc, pool, cfg.FrontendURL, secureCookies, cfg.AllowedEmailDomains, authLimiter, emailSender).
		WithGoogleOAuthEnabled(googleOAuthEnabled)

	// Shared trip handler (public + authenticated routes)
	sharedHandler := handlers.NewSharedHandler(tripSvc, authSvc, cfg.FrontendURL).
		WithBookingService(bookingSvc)

	// Liveness probe (no auth, no external checks).
	// Used by Cloud Run to verify the process is alive — never killed due to transient DB issues.
	mux.HandleFunc("/livez", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"alive"}`))
	})

	// Health check (no auth, used by Cloud Run and load balancers).
	// Pings the database to ensure the connection pool is healthy.
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := pool.Ping(r.Context()); err != nil {
			slog.Error("healthz: database ping failed", "error", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"status":"unhealthy","reason":"database"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})

	// Readiness probe (no auth) — Kubernetes/Cloud Run uses this to gate
	// traffic during rollout. Returns 503 until the database is reachable
	// (#185).
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := pool.Ping(r.Context()); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"status":"not_ready","reason":"database"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ready"}`))
	})

	// Debug/profiling endpoints — local only, never exposed in staging/prod.
	if cfg.TargetEnv == "local" {
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	}

	// Auth HTTP routes (outside ConnectRPC)
	mux.HandleFunc("/auth/google/login", oauthHandler.HandleLogin)
	mux.HandleFunc("/auth/google/callback", oauthHandler.HandleCallback)
	mux.HandleFunc("/auth/exchange", oauthHandler.HandleExchange)
	mux.HandleFunc("/auth/refresh", oauthHandler.HandleRefresh)
	mux.HandleFunc("/auth/logout", oauthHandler.HandleLogout)

	// Health checks (public, no auth — for load balancer probes)
	healthHandler := handlers.NewHealthHandler(pool, startTime)
	// Resend inbound-email webhook — opt-in booking import. Under /webhooks/,
	// so CSRF-exempt; it authenticates by signature instead.
	var resendWebhook *emailimport.ResendWebhook
	if cfg.ResendAPIKey != "" && cfg.ResendWebhookSecret != "" {
		wh, err := emailimport.NewResendWebhook(emailimport.ResendConfig{
			APIKey:           cfg.ResendAPIKey,
			WebhookSecret:    cfg.ResendWebhookSecret,
			RequireDMARCPass: cfg.ResendRequireDMARCPass,
		}, emailimport.NewImporter(queries, bookingHandler))
		if err != nil {
			slog.Error("invalid Resend config", "error", err)
			os.Exit(1)
		}
		resendWebhook = wh
		mux.Handle("/webhooks/resend/inbound", resendWebhook)
		slog.Info("resend inbound webhook enabled", "path", "/webhooks/resend/inbound")
	} else {
		slog.Info("resend inbound webhook disabled (RESEND_API_KEY/RESEND_WEBHOOK_SECRET not both set)")
	}

	mux.HandleFunc("/health", healthHandler.HandleHealth)
	mux.HandleFunc("/ready", healthHandler.HandleReadiness)

	// Well-known files for deep linking (public, no auth)
	mux.HandleFunc("/.well-known/apple-app-site-association", handlers.HandleAppleAppSiteAssociation)
	mux.HandleFunc("/.well-known/assetlinks.json", handlers.HandleAssetLinks)

	// Public destination guides (no auth required)
	guidesHandler := handlers.NewGuidesHandler(cfg.FrontendURL)
	mux.HandleFunc("/api/guides/", guidesHandler.HandleGetGuide)
	mux.HandleFunc("/api/guides", guidesHandler.HandleListGuides)

	// User feedback
	feedbackHandler := handlers.NewFeedbackHandler(authSvc, pool)
	mux.HandleFunc("/api/feedback", feedbackHandler.HandleSubmitFeedback)

	// Destination autocomplete (public — no auth required)
	destinationHandler := handlers.NewDestinationSearchHandler()
	mux.HandleFunc("/api/destinations/search", destinationHandler.HandleSearch)

	// Cross-trip search endpoints (authenticated)
	searchHandler := handlers.NewSearchHandler(authSvc, pool)
	mux.HandleFunc("/api/search/itinerary", searchHandler.HandleSearchItinerary)
	mux.HandleFunc("/api/search/bookings", searchHandler.HandleSearchBookings)

	// Data export download (GDPR Article 20)
	mux.HandleFunc("/api/export/", authHandler.HandleExportDownload)

	// User preferences (authenticated)
	preferencesHandler := handlers.NewPreferencesHandler(authSvc, pool)
	mux.HandleFunc("/api/preferences", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			preferencesHandler.HandleGetPreferences(w, r)
		case http.MethodPut:
			preferencesHandler.HandlePutPreferences(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Export handlers (authenticated)
	icalHandler := handlers.NewICalExportHandler(tripSvc, authSvc, pool)
	pdfHandler := handlers.NewPDFExportHandler(tripSvc, authSvc, pool)

	// Offline bundle handler (authenticated) — returns a complete trip
	// snapshot for offline companion mode (issue #11).
	bundleHandler := handlers.NewBundleHandler(tripSvc, bookingSvc, authSvc, chatStr, themeSvc, pool, guidesHandler)

	// Trip collaboration routes (authenticated)
	collabHandler := handlers.NewCollaborateHandler(authSvc, pool, emailSender, cfg.FrontendURL)
	mux.HandleFunc("/api/trips/accept-invite", collabHandler.HandleAcceptInvite)
	// Pattern-based routes for trip-specific collaboration endpoints.
	// Go 1.22+ ServeMux doesn't support path params, so we use prefix matching
	// and parse the trip ID in the handler.
	mux.HandleFunc("/api/trips/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/export/ical") && r.Method == http.MethodGet:
			icalHandler.HandleExportICal(w, r)
		case strings.HasSuffix(path, "/export/pdf") && r.Method == http.MethodGet:
			pdfHandler.HandleExportPDF(w, r)
		case strings.HasSuffix(path, "/bundle") && r.Method == http.MethodGet:
			bundleHandler.HandleBundle(w, r)
		case strings.HasSuffix(path, "/invite") && r.Method == http.MethodPost:
			collabHandler.HandleInvite(w, r)
		case strings.HasSuffix(path, "/collaborators") && r.Method == http.MethodGet:
			collabHandler.HandleListCollaborators(w, r)
		case strings.Contains(path, "/collaborators/") && r.Method == http.MethodDelete:
			collabHandler.HandleRemoveCollaborator(w, r)
		default:
			http.NotFound(w, r)
		}
	})

	// Shared trip routes
	mux.HandleFunc("/api/trips/share", sharedHandler.HandleShare)     // GET — is it shared; POST — share it (auth, owner)
	mux.HandleFunc("/api/trips/unshare", sharedHandler.HandleDisable) // POST — stop sharing (auth, owner)
	mux.HandleFunc("/shared/", sharedHandler.HandlePublicView)        // GET — public view (no auth)

	mux.Handle(toquiv1connect.NewAuthServiceHandler(authHandler, interceptors))
	mux.Handle(toquiv1connect.NewTripServiceHandler(tripHandler, interceptors))
	handleChat(mux, chatHandler, interceptors)
	handleBookings(mux, bookingHandler, interceptors)
	mux.Handle(toquiv1connect.NewLocationServiceHandler(locationHandler, interceptors))
	mux.Handle(toquiv1connect.NewPersonaServiceHandler(personaHandler, interceptors))

	// gRPC reflection — enables service discovery for tools like grpcurl and Bruno.
	// Disabled in production to avoid exposing the full API surface to attackers (#237).
	if cfg.TargetEnv == "local" || cfg.TargetEnv == "staging" {
		reflector := grpcreflect.NewStaticReflector(
			toquiv1connect.AuthServiceName,
			toquiv1connect.TripServiceName,
			toquiv1connect.ChatServiceName,
			toquiv1connect.BookingServiceName,
			toquiv1connect.LocationServiceName,
			toquiv1connect.PersonaServiceName,
		)
		mux.Handle(grpcreflect.NewHandlerV1(reflector))
		mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
	}

	// Per-IP rate limiting — 120 requests/min sustained, burst of 20.
	// Applies to all routes (public + authenticated). The per-user ConnectRPC
	// interceptor provides tighter limits on authenticated AI endpoints.
	ipLimiter := ratelimit.NewIPRateLimiter(120, 20)
	if otelMetrics != nil {
		ipLimiter.SetRateLimitHitsMetric(otelMetrics.RateLimitHits)
	}
	defer ipLimiter.Stop()

	// Build CORS allowed origins: use CORS_ALLOWED_ORIGINS if set, otherwise
	// fall back to FRONTEND_URL only. This ensures a strict allowlist in all envs.
	corsOrigins := cfg.CORSAllowedOrigins
	if len(corsOrigins) == 0 {
		corsOrigins = []string{cfg.FrontendURL}
	}

	handler := withMiddleware(mux, corsOrigins, ipLimiter, otelMetrics, os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "")

	server := newServer(":"+cfg.Port, handler)

	// Background lifecycle jobs — token cleanup, trip archival, deletion retries.
	// Cancelling jobsCtx signals the jobs goroutine to stop gracefully.
	jobsCtx, jobsCancel := context.WithCancel(context.Background())
	defer jobsCancel()
	lifecycleJobs := lifecycle.NewJobs(lifecycleSvc, pool)
	go lifecycleJobs.Start(jobsCtx)
	go locator.Run(jobsCtx)

	// IMAP booking-import poller — opt-in, enabled only when IMAP creds are
	// configured. Watches a mailbox users forward booking confirmations to
	// and ingests each against its sender's account (same pipeline as the
	// IngestEmail RPC).
	if cfg.IMAPHost != "" && cfg.IMAPUsername != "" && cfg.IMAPPassword != "" {
		poller := emailimport.NewPoller(emailimport.IMAPConfig{
			Host:         cfg.IMAPHost,
			Port:         cfg.IMAPPort,
			Username:     cfg.IMAPUsername,
			Password:     cfg.IMAPPassword,
			Mailbox:      cfg.IMAPMailbox,
			PollInterval: cfg.IMAPPollInterval,
			TLS:          cfg.IMAPTLS,
		}, queries, bookingHandler)
		go poller.Start(jobsCtx)
	} else {
		slog.Info("imap booking-import poller disabled (IMAP_HOST/USERNAME/PASSWORD not all set)")
	}
	if resendWebhook != nil {
		go resendWebhook.Start(jobsCtx)
	}

	// Graceful shutdown
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh

		// Stop background jobs first.
		jobsCancel()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		slog.Info("shutting down server")
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("server shutdown error", "error", err)
		}
	}()

	slog.Info("server starting", "port", cfg.Port, "env", cfg.TargetEnv)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h2c.NewHandler(handler, &http2.Server{}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      300 * time.Second, // the chat stream has its own: chatWriteTimeout
		IdleTimeout:       120 * time.Second,
	}
}

// chatWriteTimeout is how long a chat reply may take to write, in place of the
// server's WriteTimeout. The minute past the turn's own ceiling is for what
// the handler does around the turn: reading the trip before it, storing and
// sending the closing note after it.
const chatWriteTimeout = chat.TurnCeiling + time.Minute

// handleChat registers the chat service, with its own write deadline for the
// one RPC whose response is written for as long as a turn lasts.
func handleChat(mux *http.ServeMux, svc toquiv1connect.ChatServiceHandler, opts ...connect.HandlerOption) {
	path, rpcs := toquiv1connect.NewChatServiceHandler(svc, opts...)
	mux.Handle(path, rpcs)
	mux.Handle(toquiv1connect.ChatServiceSendMessageProcedure, middleware.WriteDeadline(rpcs, chatWriteTimeout))
}

// picturesReadTimeout is how long pictures may take to arrive, in place of the
// server's ReadTimeout: five of them on a hotel's network.
const picturesReadTimeout = 2 * time.Minute

// handleBookings registers the booking service, with its own read deadline for
// the one RPC that takes pictures.
func handleBookings(mux *http.ServeMux, svc toquiv1connect.BookingServiceHandler, opts ...connect.HandlerOption) {
	path, rpcs := toquiv1connect.NewBookingServiceHandler(svc, opts...)
	mux.Handle(path, rpcs)
	mux.Handle(toquiv1connect.BookingServiceIngestBookingProcedure, middleware.ReadDeadline(rpcs, picturesReadTimeout))
}

// withMiddleware wraps the server's routes in its middleware. A layer that
// replaces the http.ResponseWriter must give its wrapper an Unwrap method:
// middleware.WriteDeadline reaches the connection only through it.
func withMiddleware(routes http.Handler, corsOrigins []string, ipLimiter *ratelimit.IPRateLimiter, otelMetrics *telemetry.Metrics, traced bool) http.Handler {
	// CSRF protection — validate Origin/Referer on state-changing requests.
	// Webhooks are exempt; each verifies its own signature.
	csrfProtected := csrf.Middleware(routes, corsOrigins, []string{"/webhooks/"})

	// Middleware chain: recovery → request ID → request logging → security headers → CORS → cookie auth → IP rate limit → CSRF → metrics → handler
	// IP rate limiter runs after cookie auth so it can use Bearer token (set by
	// CookieAuth for web browsers) as the rate limit key instead of spoofable X-Forwarded-For.
	// otelhttp wraps the outermost layer to trace all incoming HTTP requests.
	// telemetry.Middleware sits inside the chain to record request duration/count with accurate status codes.
	inner := recoveryMiddleware(requestid.Middleware(requestLoggingMiddleware(securityHeadersMiddleware(corsMiddleware(middleware.CookieAuth(ipLimiter.Middleware(telemetry.Middleware(otelMetrics, csrfProtected))), corsOrigins)))))

	// Traced only when there is an OTLP endpoint to export the spans to.
	if traced {
		return otelhttp.NewHandler(inner, "toqui-backend", otelhttp.WithFilter(telemetry.Traced))
	}
	return inner
}

// newAIIdentityGenerator creates an IdentityGenerator that uses the AI provider
// to generate persona names, descriptions, and greetings for new location+theme combos.
func newAIIdentityGenerator(provider ai.Provider) persona.IdentityGenerator {
	return func(ctx context.Context, req *persona.IdentityRequest) (*persona.IdentityResult, error) {
		prompt := persona.IdentityGeneratorPrompt(req)

		aiReq := &ai.ChatRequest{
			SystemPrompt: "You are a creative writer who generates character identities for AI travel guides. Respond with JSON only.",
			Messages: []ai.Message{
				{Role: "user", Content: prompt},
			},
			MaxTokens:   256,
			Temperature: 0.8,
			ModelTier:   ai.ModelTierFast,
		}

		eventCh, err := provider.ChatStream(ctx, aiReq)
		if err != nil {
			return nil, fmt.Errorf("AI identity generation: %w", err)
		}

		var response strings.Builder
		for event := range eventCh {
			switch event.Type {
			case ai.EventTextDelta:
				response.WriteString(event.Text)
			case ai.EventError:
				return nil, fmt.Errorf("AI identity generation stream error: %w", event.Error)
			}
		}

		return persona.ParseIdentityResult(response.String())
	}
}

// newSimpleChatFn wraps a streaming AI provider into a simple request/response function
// for use by the theme tagger and other non-streaming AI consumers.
func newSimpleChatFn(provider ai.Provider) func(ctx context.Context, system, prompt string) (string, error) {
	return func(ctx context.Context, system, prompt string) (string, error) {
		req := &ai.ChatRequest{
			SystemPrompt: system,
			Messages:     []ai.Message{{Role: "user", Content: prompt}},
			MaxTokens:    256,
			Temperature:  0.3,
			ModelTier:    ai.ModelTierFast,
		}

		eventCh, err := provider.ChatStream(ctx, req)
		if err != nil {
			return "", err
		}

		var response strings.Builder
		for event := range eventCh {
			switch event.Type {
			case ai.EventTextDelta:
				response.WriteString(event.Text)
			case ai.EventError:
				return "", event.Error
			}
		}
		return response.String(), nil
	}
}

// statusWriter wraps http.ResponseWriter to capture the status code.
// It also implements http.Flusher so server-streaming RPCs (e.g. chat)
// can flush chunks to the client.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

func (sw *statusWriter) Flush() {
	if f, ok := sw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (sw *statusWriter) Unwrap() http.ResponseWriter {
	return sw.ResponseWriter
}

// requestLoggingMiddleware logs each HTTP request with method, path, status, and
// duration. In non-local environments these become structured JSON entries in
// Cloud Logging, queryable for dashboards and alerting.
func requestLoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip noisy health/readiness probes.
		if r.URL.Path == "/healthz" || r.URL.Path == "/livez" || r.URL.Path == "/readyz" || r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		duration := time.Since(start)

		level := slog.LevelInfo
		if sw.status >= 500 {
			level = slog.LevelError
		} else if sw.status >= 400 {
			level = slog.LevelWarn
		}

		attrs := []any{
			"method", r.Method,
			"path", telemetry.RecordedPath(r.URL.Path),
			"status", sw.status,
			"duration_ms", duration.Milliseconds(),
			"user_agent", r.Header.Get("User-Agent"),
		}
		if reqID := requestid.FromContext(r.Context()); reqID != "" {
			attrs = append(attrs, "request_id", reqID)
		}

		slog.Log(r.Context(), level, "http_request", attrs...)
	})
}

func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered",
					"error", rec,
					"method", r.Method,
					"path", telemetry.RecordedPath(r.URL.Path),
					"stack", string(debug.Stack()),
				)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		// HSTS — only set on HTTPS (Cloud Run terminates TLS)
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(next http.Handler, allowedOrigins []string) http.Handler {
	// Build a set for fast lookup (lowercased for case-insensitive matching).
	originSet := make(map[string]string, len(allowedOrigins))
	for _, o := range allowedOrigins {
		originSet[strings.ToLower(o)] = o
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		// Always set Vary: Origin so caches don't serve a CORS response
		// to a non-CORS request or vice versa.
		w.Header().Set("Vary", "Origin")

		// Only set CORS headers if the request Origin matches our allowlist.
		// When AllowCredentials is true, we must echo the specific matched origin
		// (wildcard "*" is not allowed with credentials).
		if origin != "" {
			if matched, ok := originSet[strings.ToLower(origin)]; ok {
				w.Header().Set("Access-Control-Allow-Origin", matched)
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Connect-Protocol-Version")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Max-Age", "7200")
			}
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
