# Toqui Backend

AI-powered travel companion. Go backend with ConnectRPC, PostgreSQL + PostGIS, and a pluggable AI provider layer (Gemini / Claude / any OpenAI-compatible endpoint). Self-hostable OSS under AGPL-3.0-or-later — the hosted SaaS is being wound down.

## Core Principles

### User Privacy — Non-Negotiable

Toqui exists to help travelers, not to exploit them. These rules are absolute and override any business or feature consideration:

**Data Collection:**
- Collect only what's needed to deliver the feature. If in doubt, don't collect it.
- Travel data is inherently sensitive — destinations can reveal religion, health conditions, sexuality, and political activity. Treat ALL travel data as potentially sensitive under GDPR Article 9.
- Never log destination names, chat content, specific travel dates, hotel/flight names, or booking details outside the user's own data. Log counts and categories, never content.

**Compliance:**
- Comply with EU GDPR as the baseline for ALL users, regardless of their location. Do not maintain separate privacy standards by region.
- Comply with Canadian PIPEDA. As a Canadian company, PIPEDA applies to all commercial activities.
- No tracking cookies, no fingerprinting, no IDFA/GAID collection.

**Monetization Ethics:**
- Never bias AI recommendations for revenue. The AI recommends what's best for the traveler, not what pays anyone the most.
- Never sell, share, or broker user data to third parties. Period.
- Never serve display advertising that tracks users.

**Analytics / Telemetry:**
- The server emits no product analytics. Errors and structured logs go to stdout/stderr via `slog`.
- OpenTelemetry traces/metrics are opt-in and operator-configured (`OTEL_EXPORTER_OTLP_ENDPOINT`); disabled by default.

**Data Lifecycle:**
- GDPR Article 17 (right to deletion) and Article 20 (data portability) are implemented and must remain functional.
- Chat data is purged after the configured retention window (`CHAT_RETENTION_DAYS`, default 90 days after trip completion; 0 = keep until trip/account deletion); trips are archived 90 days after completion.
- Account deletion must be complete — no shadow profiles, no retained analytics, no "soft delete" that keeps data.

These principles are not aspirational. They are engineering requirements. Code that violates them must not be merged.

## Project Structure

Backend half of the unified Toqui monorepo. Lives at `/backend/` in `gallowaysoftware/toqui`. The Expo React Native frontend is at the repo root.

## Architecture

```mermaid
graph TB
    FE[Frontend - Expo React Native] -->|ConnectRPC| BE[Backend - Go :8090]
    BE --> PG[(PostgreSQL + PostGIS — all data incl. chat)]
    BE --> AI[Gemini / Claude / OpenAI-compatible API]

    subgraph Backend Services
        BE --> Auth[AuthService]
        BE --> Trip[TripService]
        BE --> Chat[ChatService]
        BE --> Book[BookingService]
        BE --> Loc[LocationService]
        BE --> Pers[PersonaService]
    end
```

There is no Firestore. Chat persistence moved to Postgres (`internal/chatstore`, tables `chat_sessions` / `chat_messages`, hourly lifecycle purge for retention).

### Key Packages

| Package                 | Purpose                                                                                   |
| ----------------------- | ----------------------------------------------------------------------------------------- |
| `cmd/server`            | Main API server entry point (routes, middleware chain, provider selection, lifecycle jobs) |
| `cmd/migrate`           | Database migration runner (golang-migrate; auto-detects `/migrations` in Docker, `db/migrations/` locally) |
| `cmd/testctl`           | Agentic-test CLI: `create-user`, `cleanup-user`, `run-persona`, `diff-runs`, `baseline-compare`, `validate-report` |
| `cmd/genguides`         | Dev-machine CLI that regenerates the curated destination guide set from the persona system. See "Destination Guides Generator" below. |
| `internal/handlers/`    | ConnectRPC service handlers (auth, trip, chat, booking, location, persona) + REST handlers + chat tools (`tool_*.go`) |
| `internal/chat/`        | Chat service — AI streaming, tool loop, persona resolution                                |
| `internal/clock/`       | A time of day with no date and no zone, which is what a planned item's `local_start_time` and `local_end_time` are |
| `internal/chatstore/`   | Postgres chat session/message persistence (replaced Firestore)                            |
| `internal/persona/`     | Persona composition — 43 locations × 23 themes of composed experts                        |
| `internal/ai/`          | AI provider abstraction (Gemini, Claude, OpenAI-compatible, fallback wrapper, response cache, token budget) |
| `internal/ai/tools/`    | Global LLM tool registry: `web_search` (Google Custom Search or SearXNG backend, or graceful stub) and `place_lookup` (Google Places, or graceful stub) — both always registered |
| `internal/lifecycle/`   | GDPR deletion, trip archival, chat purge, data export, background jobs                    |
| `internal/exportstorage/` | Export storage abstraction (GCS when `GCS_EXPORT_BUCKET` set, local filesystem otherwise) |
| `internal/auth/`        | Email+password (bcrypt) + passkeys (WebAuthn) + optional Google OAuth + JWT + auth interceptor + refresh token rotation (JTI/family) + auth cookies |
| `internal/trip/`        | Trip CRUD, status transitions, destination management, which day of the trip a time falls on and the dates a trip takes from its bookings (`days.go`) |
| `internal/booking/`     | Booking ingestion + AI parsing (paste, email text, manual) + dedup/merge; the dates its bookings give a trip (`tripdates.go`) and the plan items that stand for a booking (`plan.go`) |
| `internal/location/`    | Ephemeral location cache (30 min TTL), nearby places (Google Places)                      |
| `internal/places/`      | Map positions for itinerary items: `Geocoder` (Google, Nominatim), background `Locator`; answers cached 90 days in `place_lookups` |
| `internal/theme/`       | Trip theme tagging (AI-driven classification)                                             |
| `internal/config/`      | Three-layer config: env file → os.Getenv → GCP Secret Manager (`gcsm://` values only)     |
| `internal/db/`          | PostgreSQL connection pool + transaction helpers                                          |
| `internal/dbgen/`       | Generated sqlc query code (regenerate: `make sqlc`)                                       |
| `internal/validate/`    | ConnectRPC interceptor for buf.validate constraints                                       |
| `internal/ratelimit/`   | Per-user RPC rate limiting + per-IP HTTP rate limiting + auth lockout (AuthLimiter)       |
| `internal/csrf/`        | CSRF protection middleware (Origin/Referer validation for state-changing requests)        |
| `internal/audit/`       | Structured audit logging for security-relevant events (via slog to stdout)                |
| `internal/middleware/`  | Cookie-to-header auth bridge for web browser sessions (`cookieauth.go`); per-route write deadline (`writedeadline.go`) |
| `internal/requestid/`   | Request ID middleware — generates unique IDs, sets `X-Request-ID`                         |
| `internal/telemetry/`   | Optional OpenTelemetry init + HTTP metrics middleware (no-op without OTLP endpoint)       |
| `internal/email/`       | Resend API client — outbound transactional email (welcome, collaboration invites; skipped when `RESEND_API_KEY` unset) — plus `Parse()`, an inbound RFC 822 / MIME → plain-text extractor (multipart, quoted-printable/base64, HTML-strip) used by `IngestEmail`. |
| `internal/emailimport/` | (1) `ResolveTrip` — which trip an imported booking email attaches to (subject title-match → most-recent planning → most-recent any → unattached); (2) `Importer` — matches a raw message's `From` to an account and ingests it via the `IngestEmail` handler; shared by (3) and (4); (3) `Poller` — opt-in in-process IMAP background job (mirrors `internal/lifecycle` Jobs) that watches a forwarding mailbox. Enabled only when `IMAP_HOST`+`IMAP_USERNAME`+`IMAP_PASSWORD` are set; (4) `ResendWebhook` — opt-in `POST /webhooks/resend/inbound` for Resend's `email.received` events: verifies the Svix signature, dedupes on `svix-id`, answers 202, and a background worker fetches the email and, on a DMARC pass (by default), downloads the raw MIME and imports it. Enabled when `RESEND_API_KEY`+`RESEND_WEBHOOK_SECRET` are set. |
| `internal/integration/` | Integration test suite (build tag: `integration`)                                         |
| `tests/agentic/`        | Agentic test personas, booking artifacts, baselines, report schema                        |
| `tests/bruno/`          | Bruno HTTP client collections for manual API testing                                      |
| `proto/toqui/v1/`       | Protobuf service definitions (7 files, 6 services, 36 RPCs)                               |
| `gen/toqui/v1/`         | Generated Go proto code (regenerate: `make proto`)                                        |

Deleted in the SaaS-to-OSS transition (do not reference): `internal/payment`, `internal/subscription`, `internal/tier`, `internal/usage`, waitlist, referral, admin routes, age gate, consents, the SaaS-era `/webhooks/email/inbound` route, and Firestore. (`/webhooks/resend/inbound` is its opt-in self-host replacement.)

### Services (proto/toqui/v1/)

- **AuthService** (9 RPCs) — `EmailRegister` / `EmailLogin` (always available), optional `GoogleLogin` (gated on `GOOGLE_CLIENT_ID` + `GOOGLE_CLIENT_SECRET`) and `OIDCLogin` (generic OIDC/SSO — Authelia/Authentik/Keycloak — gated on `OIDC_ISSUER` + `OIDC_CLIENT_ID` + `OIDC_CLIENT_SECRET`), `GetAuthProviders` discovery, `RefreshToken`, `GetCurrentUser`, `DeleteAccount`, `ExportData`. Facebook and Apple OAuth were removed.
- **TripService** (10 RPCs) — Trip CRUD, `CloneTrip`, itinerary get/update, `ReorderItineraryItem`, `ListTripTemplates`
- **ChatService** (3 RPCs) — `SendMessage` (server-streaming), `GetChatHistory`, `ListChatSessions`. All three refuse a `trip_id` the caller cannot open (see Trip Access) before anything else happens: no model call, no session row. Chat is each person's own, so a session id that is another member's is `NotFound` "chat session not found"
- **BookingService** (9 RPCs) — `IngestBooking` (paste; text with no booking in it is `InvalidArgument`, `booking.ErrNotABooking`, and so is such an email), `IngestEmail` (a full/forwarded email — MIME-parsed to plain text via `internal/email`, trip resolved from the subject via `internal/emailimport`), CRUD, `GetTripCostSummary`, `LinkBookingToTrip`, `ExtractBookingField`
- **PersonaService** (4 RPCs) — List/get/resolve/set default persona
- **LocationService** (2 RPCs) — `UpdateLocation`, `GetNearby`

## Conventions

- **Logging**: Use `log/slog` for all Go logging. Structured key-value pairs, not `log.Printf` or `fmt.Printf`.
- **Imports**: Alias proto types as `toquiv1`, connect stubs as `toquiv1connect`.
- **ConnectRPC routes**: `/toqui.v1.ServiceName/MethodName`
- **Chat tables**: `chat_sessions` (scoped by user_id + trip_id; trip_id is TEXT — `_lobby` for selection mode, otherwise the trip's id as Postgres prints it, lower-case, whatever case the request used; `expire_at` drives retention) and `chat_messages` (FK to session, ordered by monotonic `seq`)
- **SQL**: Use `sqlc.arg(name)` named parameters (not positional `$N`) for COALESCE-heavy queries.

## Request Pipeline

Every ConnectRPC request passes through the interceptor chain:

```
Request → validate.Interceptor → auth.Interceptor → ratelimit.Interceptor → Handler
```

- **validate**: Enforces `buf.validate` constraints on request protos (string lengths, UUID format, lat/lng bounds). Returns `InvalidArgument` on failure.
- **auth**: Extracts JWT from `Authorization` header, validates, injects user ID into context. Returns `Unauthenticated` on failure. Public (no-auth) methods: `GoogleLogin`, `OIDCLogin`, `EmailRegister`, `EmailLogin`, `GetAuthProviders`, `RefreshToken`, `BeginPasskeyLogin`, `FinishPasskeyLogin`, `BeginPasskeySignup`, `FinishPasskeySignup`.
- **ratelimit**: Per-user token bucket (10 requests / 60 seconds). Returns `ResourceExhausted` when exceeded.

The age-verification and consent interceptors from the SaaS era are gone. There are no per-user usage caps or tiers — the only AI throttles are the per-user rate limiter and the optional global `DAILY_AI_TOKEN_BUDGET`.

## Development

```bash
make run              # Run server (TARGET_ENV=local default)
make build            # Build server binary
make test             # Run unit tests
make lint             # Run golangci-lint
make proto            # Generate Go proto code + lint
make sqlc             # Generate Go from SQL queries
make docker-up        # docker compose up -d (postgres + migrate + backend containers)
make docker-down      # Tear down
make migrate-up       # Apply migrations
make migrate-down     # Rollback one
make migrate-create   # Create new migration files
make integration-test # Integration tests (starts compose postgres itself)
make genguides        # Regenerate destination guides (needs an AI key)
make agentic-persona PERSONA=R-02 TOKEN=...   # Replay one agentic persona
make agentic-diff FROM=a.json TO=b.json       # Diff two agentic runs
make agentic-baseline RUN=run.json            # Compare run vs committed baselines
make agentic-validate FILE=report.json        # Validate one agent report
```

For local dev, run just Postgres from compose and the server on the host:

```bash
docker compose up -d postgres
make migrate-up
make run          # localhost:8090
```

TS proto bindings are generated at the monorepo root (`pnpm generate`).

### gRPC Reflection

Reflection is enabled in `local` and `staging` envs only (disabled in prod). Use `grpcurl`:

```bash
grpcurl -plaintext localhost:8090 list
grpcurl -plaintext localhost:8090 describe toqui.v1.TripService
grpcurl -plaintext -H "Authorization: Bearer <token>" \
  -d '{"id":"..."}' localhost:8090 toqui.v1.TripService/GetTrip
```

### Manual QA

For hands-on QA against the local stack (no OAuth required), use the setup script:

```bash
./scripts/qa-start.sh                          # infra checks + test user + browser localStorage snippet
./scripts/qa-start.sh --user-only              # skip backend checks
./scripts/qa-start.sh --ttl 2h --name "Jane" --email "jane@toqui-test.local"
```

Full runbook: `docs/qa-manual.md` (grpcurl examples, Bruno guide, proto field-naming quirks; written pre-OSS-strip, so ignore its references to removed features).

### Bruno Test Collections

API test collections live in `tests/bruno/` (folders: `auth/`, `trips/`, `bookings/`, `personas/`, `location/`, `chat/`, `rest/`). Import into [Bruno](https://www.usebruno.com/), set `auth_token` in the **local** environment to a token from `./scripts/qa-start.sh`.

**Known field name quirks** (wrong names cause silent `InvalidArgument` errors):

| RPC | Field to use |
|-----|-------------|
| GetTrip, UpdateTrip, DeleteTrip | `id` (NOT `trip_id`) |
| GetBooking, UpdateBooking, DeleteBooking | `id` (NOT `booking_id`) |
| GetItinerary, UpdateItinerary | `trip_id` ✓ |
| UpdateLocation, GetNearby | `location: {latitude, longitude}` (nested LatLng, NOT flat fields) |
| ResolvePersona | `trip_id`, `latitude`, `longitude`, `mode`, `themes` (NOT `location_code`) |
| ReorderItineraryItem | `trip_id`, `item_id`, `target_day`, `target_position` |
| ListTripTemplates | `pagination` (optional) |

### CI

One GitHub Actions workflow (`.github/workflows/ci.yml`) runs on push to `main`, all PRs, and `workflow_dispatch`. **There are no deploy jobs.** Jobs (all parallel, GitHub-hosted runners):

- **Frontend / Type Check**, **Frontend / Test**, **Frontend / Build** (web, ios, android matrix via `expo export`)
- **Backend / Build** (`go build ./...`)
- **Backend / Test** (`go test ./...`)
- **Backend / Lint** (golangci-lint)
- **Backend / Integration Test** — `go test -tags=integration ./internal/integration/...` against a `postgis/postgis:16-3.4` service container

### Database

PostgreSQL 16 + PostGIS. Migrations in `db/migrations/`, queries in `db/queries/`.

Chat lives in Postgres since migration `20260713120000_chat_postgres`: `chat_sessions` (with `expire_at` retention stamp and rolling `summary`) and `chat_messages` (JSONB `tool_calls` / `tool_results`, identity `seq` for stable ordering). Migration `20260524000001_drop_dead_saas_schema` dropped the dead SaaS tables (payments, subscriptions, trip_unlocks, stripe_events, referrals, daily_usage, ai_usage, user_consents, under_age_blocks, waitlist) and columns (`users.subscription_tier`, `users.apple_sub`, `users.age_verified_at`, `trips.trial_*`, `trips.is_unlocked`). Migrations are immutable history — earlier files still reference those tables; that's expected.

### Environment Configuration

Config loads in three layers via `internal/config/`:

1. **Env file**: `env/.env.{TARGET_ENV}` parsed if present, sets missing env vars (no overwrite). **`env/.env.local` does not exist** — local dev runs on real env vars + defaults; a missing env file is fine. `env/.env.staging` and `env/.env.prod` are hosted-era leftovers.
2. **os.Getenv with defaults**: sane local defaults (Postgres on localhost, port 8090).
3. **Secret Manager resolution**: values prefixed `gcsm://` are fetched from GCP Secret Manager at startup (needs `gcloud auth application-default login`). Self-hosters who use plain env vars never touch GCP.

**Startup requirements**: at least one AI provider key (`GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, or `OPENAI_API_KEY`; Vertex AI via ADC + `VERTEX_AI_PROJECT_ID` also works) — the server exits without one. In non-local envs, `JWT_SECRET` must be set (default dev secret is rejected).

| Env Var | Default | Description |
|---------|---------|-------------|
| `TARGET_ENV` | `local` | Environment name; controls env-file, JSON logging, secure cookies, pprof, reflection |
| `PORT` | `8090` | Listen port |
| `DATABASE_URL` | local Postgres DSN | PostgreSQL connection string |
| `JWT_SECRET` | dev default (local only) | JWT signing secret. Required in non-local envs |
| `AI_PROVIDER` | `gemini` | Primary provider: `gemini`, `claude`, or `openai` |
| `GEMINI_API_KEY` | (none) | Gemini Developer API key (preferred Gemini backend) |
| `VERTEX_AI_PROJECT_ID` | (none) | GCP project for Vertex AI Gemini fallback (ADC auth; falls back to `FIRESTORE_PROJECT_ID`) |
| `VERTEX_AI_LOCATION` | `us-central1` | Vertex region (overridden to `global` for Gemini 3) |
| `ANTHROPIC_API_KEY` | (none) | Claude API key |
| `OPENAI_API_KEY` | (none) | Key for OpenAI or any OpenAI-compatible endpoint |
| `OPENAI_BASE_URL` | `https://api.openai.com/v1` | Point at Ollama (`http://host:11434/v1`), OpenRouter, vLLM, LM Studio, etc. |
| `OPENAI_EXTRA_BODY` | (none) | JSON object added to every OpenAI request, e.g. `{"chat_template_kwargs":{"enable_thinking":false}}` for a local reasoning model. `max_tokens`/`temperature` here override every call's own budget (including 4-token classifier calls). May not set `model`/`messages`/`stream`/`stream_options`/`tools`/`tool_choice`/`n`; invalid JSON stops startup when `OPENAI_API_KEY` is set |
| `AI_MODEL_FAST/SMART/BEST` | see Models table | Claude model overrides |
| `AI_GEMINI_MODEL_FAST/SMART/BEST` | see Models table | Gemini model overrides |
| `OPENAI_MODEL_FAST/SMART/BEST` | `gpt-4o-mini` / `gpt-4o` / `gpt-4o` | OpenAI-compatible model overrides |
| `DAILY_AI_TOKEN_BUDGET` | `0` (unlimited) | Global daily token cap across all AI calls (in-memory) |
| `AI_DAILY_BUDGET_CENTS` | `0` | **Dead knob** — parsed into config but consumed nowhere (the `ai_usage` table it depended on was dropped) |
| `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` | (none) | Optional. When either is unset, `GoogleLogin` returns `Unimplemented` and `/auth/google/*` returns 501 — email+password only |
| `OIDC_ISSUER` / `OIDC_CLIENT_ID` / `OIDC_CLIENT_SECRET` | (none) | Optional generic OIDC/SSO (Authelia, Authentik, Keycloak). All three enable `OIDCLogin`; discovery is lazy (IdP may boot after toqui). Account keyed on the verified email |
| `OIDC_PROVIDER_NAME` | `SSO` | Display name for the SSO sign-in button |
| `OIDC_REDIRECT_URI` | (none) | Fallback redirect URI for the code exchange; clients normally send their own (validated against the same `AllowedRedirectURIs` allowlist as Google) |
| `OIDC_ALLOW_UNVERIFIED_EMAIL` | `false` | When false, `OIDCLogin` rejects an ID token that doesn't assert `email_verified:true` (an unverified email is an account-takeover vector since identity is the email). Enable only for an IdP that omits the claim but owns its email namespace |
| `GOOGLE_REDIRECT_URI` | `http://localhost:8090/auth/google/callback` | OAuth redirect URI |
| `SEARCH_PROVIDER` | (auto) | `web_search` backend: `searxng` \| `google` \| blank (auto: SearXNG if `SEARXNG_URL` set, else Google if its keys set, else stub) |
| `SEARXNG_URL` | (none) | SearXNG instance URL for `web_search` (needs its JSON format enabled) |
| `SEARXNG_TOKEN` | (none) | Sent as `Authorization: Bearer` to `SEARXNG_URL`, for an instance behind an authenticating proxy |
| `GOOGLE_CUSTOM_SEARCH_API_KEY` / `GOOGLE_CUSTOM_SEARCH_CX` | (none) | Google Custom Search backend for `web_search`; without a backend the tool is a stub returning `no_web_access` |
| `GOOGLE_PLACES_API_KEY` | (none) | Backs `nearby_places`, `place_lookup`, and (unless `GEOCODER` says otherwise) map positions; `place_lookup` is a graceful stub without it |
| `GEOCODER` | (auto) | Service that finds map positions for itinerary items: `google` \| `nominatim` \| `off` \| blank (Google if its key is set, else off) |
| `NOMINATIM_URL` / `NOMINATIM_USER_AGENT` | public OSM service / (none) | For `GEOCODER=nominatim`; the user agent is required and names the deployment to the service |
| `FRONTEND_URL` | `http://localhost:3000` | Primary CORS origin + OAuth redirect target + guide CTA URL |
| `CORS_ALLOWED_ORIGINS` | (falls back to FRONTEND_URL) | Comma-separated CORS allowlist |
| `WEBAUTHN_RP_ID` | host of `FRONTEND_URL` | Passkey relying-party id. Set to a parent domain to share passkeys across subdomains. Changing it orphans every registered passkey |
| `ALLOWED_EMAIL_DOMAINS` | (none = allow all) | Comma-separated signup domain allowlist |
| `CHAT_RETENTION_DAYS` | `90` | Chat retention window after trip completion (also purges idle `_lobby` chats). `0` = keep forever |
| `IMAP_HOST` / `IMAP_PORT` / `IMAP_USERNAME` / `IMAP_PASSWORD` | (none) / `993` / (none) / (none) | Email booking-import poller. All of host+username+password required to enable it. |
| `IMAP_MAILBOX` / `IMAP_POLL_INTERVAL` / `IMAP_TLS` | `INBOX` / `60s` / `true` | Poller mailbox, cadence, and TLS toggle (`false` only for a local plaintext test server). |
| `LLM_CACHE_ENABLED` | `true` | LLM response cache for popular destination intros |
| `LLM_CACHE_TTL` | `1h` | Response cache TTL |
| `RESEND_API_KEY` | (none) | Outbound transactional email (welcome, collab invites). Unset = emails skipped; an invite's response then carries `accept_url`, as it does when a send fails, for the inviter to pass on. Also the key the inbound webhook reads received emails with, which needs a full-access key |
| `RESEND_WEBHOOK_SECRET` | (none) | `whsec_…` signing secret of a Resend receiving webhook pointed at `/webhooks/resend/inbound`. With `RESEND_API_KEY`, enables webhook booking import; a malformed secret stops startup |
| `RESEND_REQUIRE_DMARC_PASS` | `true` | Webhook import takes only mail whose DMARC verdict is `pass`, the one check that binds `From` to the sender. `false` rejects only `dmarc=fail` and `spf=fail` without a DKIM pass, so a forged `From` on a domain with no DMARC record is imported |
| `EMAIL_FROM` | `Toqui <hello@toqui.travel>` | From address for outbound emails |
| `GCS_EXPORT_BUCKET` | (none) | GCS bucket for GDPR exports (empty = local filesystem) |
| `EXPORT_LOCAL_DIR` | `/tmp/toqui-exports` | Local export directory when GCS is not configured |
| `FIRESTORE_PROJECT_ID` | `toqui-dev` | GCP project used for Secret Manager resolution, telemetry, and Vertex AI fallback. **Firestore itself is gone** — the name survives for deploy compatibility |
| `OTEL_EXPORTER_OTLP_ENDPOINT` / `_HEADERS` / `_PROTOCOL` / `OTEL_SERVICE_NAME` | (none = telemetry disabled) | Optional OpenTelemetry OTLP exporter config (`gcsm://` supported in headers) |
| `OTEL_TRACES_SAMPLER_ARG` | (none = AlwaysSample) | Head-sampling ratio `0.0`–`1.0`, wrapped in `ParentBased` |

## Trip Access

A person on a trip is its owner, an editor or a viewer; a collaborator counts once they have accepted the invite. `trip.Service.Authorize(ctx, userID, tripID, need)` answers who may do what: it returns the trip and the caller's role, or one of three errors that `mapTripErr` (ConnectRPC) and `writeTripErr` (REST) turn into the answer:

| Caller | Error | ConnectRPC | REST |
|--------|-------|------------|------|
| cannot see the trip: a stranger, a removed collaborator, an invitee who has not accepted, or an id that does not exist | `trip.ErrTripNotFound` | `NotFound` "trip not found" | 404 `trip not found` |
| on the trip, but the action is the owner's | `trip.ErrNotOwner` | `PermissionDenied` | 403 |
| a viewer where an editor is needed | `trip.ErrNotOwnerOrEditor` | `PermissionDenied` "editor access required" | 403 |

A stranger gets the same answer for a real trip id and a random one, so a refusal never confirms that a trip exists. No refusal carries database text. A lookup that fails for any other reason is a server error, not a 404.

| Needs | Routes |
|-------|--------|
| viewer | `GetTrip`, `GetItinerary`, the three ChatService RPCs, `/bundle`, `/export/ical`, `/export/pdf`, `/api/search/itinerary` hits |
| editor | `UpdateItinerary`, `ReorderItineraryItem`, the chat's itinerary write tools, `GET /api/trips/{id}/collaborators` |
| owner | `UpdateTrip`, `DeleteTrip`, `CloneTrip`, the chat's `update_trip` tool, invite, remove a collaborator, sharing |

Every route in the table goes through `Authorize` except three. Itinerary search applies the same rule inside its query (`SearchItineraryItems`). `UpdateItinerary` makes the same two checks by hand (`GetByIDOrCollaborator`, then `CanEditTrip`) with the same codes. The app deletes its offline copy when the bundle answers 404 with the words `trip not found` (`useOfflineSync.ts`), so a failed lookup must stay a 500 there, and those words must not change on one side alone. Sharing is owner-only by its own lookup and says 404 to everyone else, members too. The BookingService RPCs that take a trip id (`IngestBooking`, `LinkBookingToTrip`) are outside the table and say `PermissionDenied` to a stranger as well as to a viewer. Everyone on a trip reads all its bookings, whatever their role: in `ListBookings` and `GetTripCostSummary`, both exports, the bundle and the chat's prompt, all through `booking.ForMember`. Those two RPCs answer someone not on the trip with none, not a refusal. A booking still belongs to the person who added it: only they can edit, delete, link or ask about it (`GetBooking`, `ExtractBookingField`, booking search), and only they get the text of its mails (`raw_source`) and the free text taken from it: another person's `details_json` keeps only the known fields, without `notes` (`sharedDetails`). Either can hold card digits and account links. `added_by_other` marks the rest. A new mail is compared only with the bookings of the person who sent it (`ListBookingsByTrip`), so two members who each import one reservation have a booking each, which everyone sees as one (**Copies of one reservation**, below).

## Trip Mode System

```mermaid
stateDiagram-v2
    [*] --> Selection: App starts / no trip selected
    Selection --> Planning: Create or select trip
    Planning --> Traveling: Start trip (status=active)
    Planning --> Selection: Close trip
    Traveling --> Selection: Complete trip
```

- **Selection mode** — No trip selected. Chat-first interface: user describes what they want, AI creates or selects trips via tools (`create_trip`, `select_trip`). The AI matches vague references ("my Greece trip") to existing trips. The context opens with today's date (see "Today's date" below), lists each existing trip with its dates (both, `starts:` or `ends:` alone, or "no dates yet"), and tells the model to pass dates the traveler has pinned to calendar days to `create_trip` and to invent none.
- **Planning mode** — Trip selected, `status=planning`. Talk to personas, build itinerary, add bookings. AI has full trip context (title, description, destination, dates, themes, existing itinerary/bookings, budget) injected as system context. The dates come with a **day table** (`tripCalendar` in `trip_calendar.go`): one line per trip day, `Day 4: Tue Mar 16 2027`, in the layout the booking lines use, so the model reads a weekday or a date off it instead of counting; the itinerary summary labels each day the same way. It is built from the trip's own dates, never the server's clock. At most 31 days are listed, then one line gives the rule and the last day. What the model is told about dates follows from what the trip has: with a start and an end on or after it, the dates are among the things it "already knows" and must not ask for again; with a start but no usable end (none, or one before the start), the first week is listed, "dates" is left out of that list, and it is told to save the end with `update_trip` when the traveler gives it, to invent none, and to ask once when the plan depends on the trip's length; with no start date there is no table, day numbers are called provisional, and the same three instructions apply to both dates. In both of those cases the instructions hold in companion mode too. Only the owner is offered `update_trip`, so only the owner's context names it: an editor's or viewer's says that only the owner can set the dates, to use dates the person states for that conversation and tell them the owner has to save them (`ownerSetsDates`), with the same do-not-invent and ask-once rules. Each booking's time is given on its own zone's wall clock with the zone named (date only for date-only bookings), and a flight's legs are listed with their ticket times; companion mode gets the same booking lines.
- **Today's date** (`todayLine`, all three modes) — the first line of the context, with its weekday, in the time zone the client sent with the message (`SendMessageRequest.time_zone`, the device's IANA zone; used for that message only, never stored or logged). The zone goes through `booking.LoadZone` like every other zone. Without a zone that loads, the date is the trip's own zone's when the trip has one, else UTC, and the line then names whose date it is and says the traveler's may differ by a day: `Today's date in UTC is …; the traveler's local date may differ by a day.` An unloadable zone is never written into the prompt.
- **What time it is** (`clockLine`) goes with the traveler's message, after the plan (`withNote`), and not in the system prompt: the minute would make the model read the whole conversation anew each time. It names the zone, and where the device is in another one than the trip it gives the trip's time as well. With it go the deadlines of what starts next (`deadlineLines`): when each notice that a booking's mail names ("free up to 24 hours before", quoted, in the common wordings of seven languages) runs out, and whether it has; 24 and 48 hours for a booking that starts within three days and has none. What is planned and not booked gets no deadline: there is nothing to cancel. Later flights and transfer trips go by their plan items. Of a booking with no hour, or whose zone is a guess, it says only what is known. The model misjudged all of this. The trip's zone is here its own or that of a booking, but not a flight, that is on now or within a day of it (`zoneOfTrip`); with neither zone there is no clock. While a trip is under way, the first call of a turn that puts something on a day before today, the earlier of the dates in the two zones (`dayUnderWay`), is held (`pastDayGate`, status `day_is_over`): "move it to Friday" went to a Friday that was over. A message that says what was done ("we had ramen", or "yesterday" for that day; `tellsOf`) may add it to its day at once. Before, during and after a trip with both dates, a call for days of other weekdays than the message says ("to Friday") is held too (`namedInstead`): the model chose a Monday where Friday was over, and called a Monday "Thursday". If the weekday is to come the status is `another_day_was_named`. A call for a day that the message gives by its number is not. A date in the message counts as a weekday does (`datesNamed`, months in seven languages; none where it says a range or "from" a date, save for a move, where that is the day it leaves), and one that is no day of the trip is held with `date_outside_trip`, unless the message also names a day of it: the model put 22 November on a day of its choice. A single new item with no day gets the one date or weekday the message names, if it is not over (`onDay`). A new item that is not for yesterday, where the message says yesterday and no other day (`speaksOfYesterday`), is held as for another day, and so is one with no day where the message names a date that is over. A single one with no `start_time`, where the message says one time of day (`timeNamed`; "2h" is how long a thing takes), is held with `a_time_was_named`. Each of these three reasons holds the calls of one step a turn (`holdsOnce`), since a plan is saved day by day. The gate does nothing more once `update_trip` has changed the dates in the turn, as it knows the old ones (`tripChange`). Once the model has made such a call again, the weekday is not checked for the rest of the turn. The same tool for the same days goes through in a later step, for noting down what was done; other days that are over are held as well (`heldDays`). After such a hold the loop does not press for the items to be saved, until something is changed; a reply that says they were is asked once to make the call again or to say that the day is over. A call that also has items for days ahead has the status `some_days_are_over`: it is to be made again without those that are over, or as it was if they note what was done. A trip with no end date has no day under way. Once the last day is over both on the trip's clock and where the traveler is, or everywhere where neither is known, the note says that the trip is over and that nothing on its plan is to come (`overLine`).
- **What it may state as fact** (`checkedFacts` in `persona/persona.go`, planning and companion). Addresses, phone numbers, opening hours, distances in town and step-free access come from a booking, the plan or a tool result, or the reply says that they could not be checked: asked twice about one restaurant, the model gave two addresses and two phone numbers. The failure texts of `web_search` and `place_lookup` say the same. `phoneNote` (`chat/phones.go`) closes a reply with the phone numbers in it that nothing the model was given has; not where a photo is attached, which it may have read one off.
- **Companion mode** — The Companion screen, about the trip it was opened from or else the one under way (`companionTrip` in the app), chosen anew each time the screen is come to. It is one conversation with the trip's own chat, so the screen reads the history again then. Location-aware responses: the app sends the position as `user_location`, never in the message's text, which is stored. The plan is changed only when the traveler asks (`companionStatus`), and write tools are gated by an intent classifier (see CompanionGate). With no trip the context says that none is open and nothing can be changed (`noTripContext`).

## Bookings on the Plan

A booking on a trip is stood for on its plan by one item, and a flight by a further item for each later journey of its legs (`booking.FlightJourneys`: a new one starts more than 24 hours after a landing, or, where the arrival is not known, more than 48 after a departure; of a date with no time of day only the least gap is known, and that counts), and a transfer by one for each further trip (`booking.TransferTrips`; see below). A flight booking that names no flight yet, a receipt that came before its itinerary, has no item. The booking service makes and keeps them (`booking/plan.go`), in one transaction with the trip's dates and under a lock on the trip (`trip.Service.FollowBookings`, `LockTrip`): an import (`IngestBooking`, `IngestEmail`, the email poller and webhook) that creates a booking creates its items; a merge into an existing booking or an edit (`UpdateBooking`) updates the items it had on that trip, makes one for each journey or trip it gained (if whoever wrote it may still edit the trip; if not, it is not made later either), removes those of journeys it lost, and never remakes one the traveler deleted; `DeleteBooking` removes them. An edit and a delete write the booking in that same transaction. An import or a merge has written it already, and what follows is best-effort: a failure is logged, and leaves a new booking off the plan and the trip's dates as they were. The booking is read again under the lock (`syncPlanItems`), so of two corrections at once its item takes the later written. `LinkBookingToTrip` is the same as an import onto the trip the booking joins and a delete from the one it leaves: the gated update first, then, best-effort and one trip at a time, its items off the old plan and onto the new and each trip's dates following.

- **Times.** A booking's `start_time` is read with its own offset or in its `timezone`. An offset the parser wrote that its named zone has only at another time of year is dropped first, from starts, ends and legs alike (`dropOffSeasonOffsets`): the parser gave a flight a week after the clocks change the winter offset, an hour out. A flight whose top-level start cannot be read takes its first leg's departure, in that leg's `departure_timezone` (which becomes the booking's zone) or else the booking's, and so does one whose start repeats that departure, since the parser may give it the arrival's zone; and one whose top-level end cannot be read takes the arrival of the outbound's last leg as `JourneyArrival` reads it, only within `maxFlight` (48 hours) of a start that is known (`timesFromLegs`). A flight that lists no legs has its end read in its details' `arrival_timezone`, within the same limit (`endOfNonStop`), and its last date is the one on that clock (`TripDates`). An arrival that makes one flight over the date line longer than 28 hours goes back a day (`rightDay`): it can land on the date it left, before the hour it left, and the parser reads that as the next day. It does so only where the clocks differ by more than 12 hours eastward and the corrected landing is before the hour it left, as a long journey given as one flight can also take over 28 hours. Legs listed out of order give neither. An item gets a flight's end only within the same 48 hours, and a start more than 48 hours after the first leg departs is a later leg's, so the item takes the first leg's (`bookingStart`). A booking whose start has no offset and for which the parser gives no zone that exists is read in the one it ends in, else the trip's, else UTC, so that it keeps the hour and date its mail says, if not the instant (`zoned`), and `zone_guessed` is stored with it. The zone of a notice or a cancellation, but not of a flight, that names no place is a guess too (`saysPlace`, by the parser's `timezone_place`, which has to be in the mail and not be the name of the hotel or the restaurant, or by an address or an end of the ride; a transfer then has the trip's zone, not marked as a guess): the parser took it from the language, and a dinner in Kyoto moved to 19:15 was stored as 19:15 in London. A guess gives way (`onClockOf`): a mail with no zone is read on the clock of the booking it is about, and a booking with a guessed zone takes the first one a mail says, also an older mail, with its hours staying what they are and its instants moving. A mail about one train of a journey does not give the journey its zone, nor does news of a journey one of its trains. A booking whose time came with an offset and no zone has no clock to read on, so a mail with no zone does not change its start. Mails are compared with a booking in a guessed zone by the hour (`inHoursOf`), the conflict checks leave it out, and the chat is told that the zone is not known. For a flight or a transfer no zone anywhere means no time, and the booking is stored without one. The end of a train, ferry, bus, cruise or car rental is read in the parser's `end_timezone`, and is not stored where that is missing or puts it, given with no offset, before the start; a car brought back to where it was picked up needs none (`endTimezone`). That zone is kept in the details as `arrival_timezone`, where a flight has it: the booking's last date is counted in it, and a later mail that gives an end and no zone is read in it, unless it is of a car now brought back (`endZoneOf`). A train, bus or ferry that a mail moves without a new arrival loses the one it had, and so does any booking whose end would come before its new start (`endsNoMore`). A tour, an activity or a restaurant table that is moved with no word of its end takes as long as before (`endsLater`), unless its start or end is midnight, which may be a date with no time, or the new start is within a tour of several days. A flight's date with no time of day is not midnight: it goes in the first leg and `start_time` stays empty (`dateWithoutTime`), so the item is on its day with no time, until a mail or the traveler gives one. For any other type it is still stored as midnight in its zone, but a later mail with that date and no time does not take away a time the booking has (`keepKnownTimes`), and in a booking with a guessed zone an older mail that has the hour fills it in (`fillsIn`).
- **Prices.** The parser copies the price as the mail has it (`price`) and `priced` makes `price_cents` of it: hundredths, or whole units of a currency that has none (`UnitsOf`: yen, won and others). Asked for cents, the model made 1,200,000 yen of 12,000. An itinerary item's `estimated_cost_cents` is hundredths in every currency. A later mail changes the price only if it is of the whole booking (`price_is`, `pricesAll`). A lower one in a notice needs to be called the total there, beside other dates or the price there was. Amounts are checked against the mail (`pricedAsIn`): 2814.4 for "2.814.400" is a thousand times that, and the first of several rides does not keep the sum of them all where the mail has a price for each.
- **A mail that leaves out the year.** The parser is told today's date and the trip's, and still picks a year gone by. On a trip with both dates a time already past moves a year on if that is within the trip (`correctLastYear`), or, where the dates came from its bookings and the mail prints no year, within `trip.MaxFollowedDays` of it. On one with neither, a time more than 60 days before the mail was sent, or more than half a year before today where the mail does not say, moves a year on, unless the mail prints the year of its start or end, in two digits or four, outside the lines that say when it was sent (`yearAhead`, `printsYear`). A booking on no trip is treated the same. On a trip with only one of its dates the year stays as the parser read it. A flight's legs and a transfer's trips follow; a transfer's are read (`mailedTrips`) before any year is moved, since its own time and its list are matched by date.
- **A booking's own dates.** The trip's dates (`booking.TripDates`) and the day of each item (`planItems`) are read from the same times: a flight's legs as printed on the ticket, so a return counts and a leg with an offset and no zone is on the day printed; a transfer's trips as each is picked up; any other booking's start and end in its own zone, then the trip's, then UTC (`trip.Clock`), an end before the start left out. A journey's item goes by its first departure. Where that gives the booking's first item no date (legs out of order, or a first departure that cannot be read), it goes on the first date `TripDates` gives the booking if the booking has a start time, and has no date if not (`startDate`). The date an item is placed by is stored on it (`itinerary_items.booking_date`, with `booking_part` saying which part of the booking it is), so placing it again needs only the trip's start; it is read when the booking is written, and a later change of the trip's zone does not read it again. An item whose booking gives it no date sits in "Unscheduled" (day 0) until the traveler moves it. On a trip with both dates, `correctLastYear` moves on a year any leg read more than half a year before its flight's start, since the legs are what is read.
- **A booked item's day** is its `booking_date` counted from the trip's start date: at import, when a merge or an edit changes that date (not otherwise, so an item the traveler moved by hand stays through a re-import that changes nothing), and whenever the start date changes, whoever changes it (`RedayBookedItems`). A date before the start, and any date on a trip with no start, is day 1.
- **Positions.** A booking write, and a person's change of the start, places only the booked items that are new to a day (`placeArrivals`): the plan is read under the lock before the change and compared after it, and one that was not there, or is on another day than the plan's own shift takes it to, goes after the last item of that day that starts no later than it does, or first. Its position says nothing: many old booked items are at 0. One whose start or zone changed on its day moves only as far as the clock needs. Every other item keeps the order the app showed, also on a day something left. Booked items that move to an otherwise empty day together keep their order. Each day is then numbered 1..n, as a plan edit leaves the days it touches; a write after which every item is there, on its day and at its start, writes no position. On a day with flights on two clocks, a booked item on another day than its date (moved by hand), or a booked item with no zone, the limits under **Item times** hold.
- **The plan** is every item on a day that stands for no booking, and a booked one whose booking gives it no date that the traveler has put on a day (but see items from before `booking_date`, below). `UpdateItinerary`, which the app does not call, replaces every item with ones that carry no booking: what stood for a booking is a planned item from then on, and the booking is given no item again.
- **Trip dates from bookings.** A trip's dates follow its bookings (`trip.DatesFollowBookings`) while its status is `planning` or `active` and it has neither date or `trips.dates_from_bookings` says the ones it has came from bookings. A `completed` or `archived` trip never does. Each time a booking on such a trip is imported, merged, edited, deleted or linked, and each time a collaborator is removed or accepts an invitation, the dates are set again from the bookings that count: from the first date any of them starts on to the last any ends on (`followedDates`). That reads nothing of the dates the trip has and nothing of today but the bound below, so the same bookings give the same dates in whatever order they came, with the trip ahead, under way or behind. The bookings are the facts; the plan is fitted to them.
  - **Which bookings count.** One with a start date (`startDate`) no more than two years after today, written by someone who can edit the trip now: its owner, or a collaborator who accepted an invitation as an editor (`ListBookingTimesOfTrip`). Past or to come makes no difference. One further out counts for nothing until the day brings it within two years, and from the next booking written after that.
  - **None counts: no dates.** The trip goes back to having neither date (`clearDates`) and still follows. The plan keeps the day numbers it has, shifted or not, and a booked item that does not count is on day 1, as on any trip with no start. So deleting the booking that dated a trip takes its dates back.
  - **More than 60 days: nothing moves.** If the bookings that count span more than 60 days (`trip.MaxFollowedDays`, a judgement: longer is likelier two trips, or a misread year, than one), the trip's dates are left exactly as they are, undated if it was undated. So a date misread into the recent past, the day a ticket was bought for one, pulls the start back until that booking is deleted, and one misread further off stops the dates following until it is.
  - **The plan keeps its calendar dates where it can** (`datesWithPlan`). On a trip with a start the plan has dates. The trip's dates widen to cover them, and when that moves the start every planned item's day number shifts by as many days (`ShiftPlanDays`), where the widened dates still run no more than 60 days. The start then goes no later than the first planned day, so no shift takes an item below day 1, and deleting the booking that caused a shift shifts the plan back. `ShiftPlanDays` does not clamp; it reports the lowest day it reached and `followDates` fails the transaction if that is below 1.
  - **Where it cannot, the plan gives way.** If covering the plan's dates would run past 60 days, the plan keeps its day numbers and is counted from the new start, as the plan of a trip getting its first dates is. Either way the end reaches the last planned day where that is within 60 days of the start. So a first booking read into the wrong year and then corrected, or a stray that is deleted, does not hold the trip where the plan was first put.
  - **What the order of arrival still decides: where the plan sits.** The plan has day numbers and no dates of its own. One made before the trip had dates is counted from the first booking that dates the trip, and one that gave way is counted from the booking it gave way to; either way it keeps those dates while they sit within 60 days of the bookings. After that booking is corrected or deleted, or its owner removed, the trip can start earlier or end later than its bookings do, by where the plan was put. Moving the plan or setting the dates by hand is the remedy. Only a booking write or a change of members sets the dates again: moving, adding or deleting a planned item does not, so it reaches the dates at the next of those. `editPlan` leaves them alone on purpose: it puts nothing past the last day, so setting them again there could only shorten the trip, and clearing the first or last day to plan it anew, which the chat does in two calls, would renumber the days or take that day away before the new items came.
  - **A person's dates end it.** `UpdateTrip` and the chat's `update_trip` both save through `trip.Service.Update`, whose query (`UpdateTrip`) clears the marker when either date changes, and nothing a booking does changes that trip's dates again. A date sent back unchanged is not a change, so a client may send both with every save; the app's settings form sends them only once the person has edited one, because the copy of the trip it opened with can be older than dates bookings have since set. A trip created with dates, by the app or by the chat's `create_trip`, and one with only one date, were never the bookings' to set. Neither RPC can clear a date today.
  - **Who moves them.** Any booking written on the trip has the dates set again, whoever wrote it; whose bookings they are set from is the rule above. So an editor's import moves dates that only the owner can set by hand.
- **A collaborator who is removed takes their bookings along** (`booking.Service.ChangeMembers`, from `HandleRemoveCollaborator`). In the removal's own transaction, under the trip's lock, each of that person's bookings on the trip is left theirs and on no trip (`UnlinkLeaverBookings`), the items that stood for them go (`DeleteLeaverBookingItems`), and the trip's dates follow; if any of it fails, so does the removal. Accepting an invitation runs under the same lock with the dates following, and attaches nothing again: what they took with them they import or link again. So nobody who cannot edit a trip gets a booking onto it or keeps one there through the API, save one whose import or link was being written at the moment of the removal: the check that lets it in does not take the lock. `ListBookingTimesOfTrip` still counts only owners' and editors' bookings, and `ListBookingItems` and `DeleteBookingItems` give or touch only items on the booking's own trip, for that and for what the API does not make: a role changed in the database (no endpoint changes one), an editor who deletes their account (their bookings go; the items stay as planned ones), and bookings left on a trip by collaborators removed before removal worked this way. Such a booking stays on the trip, counted for nothing, and keeps its item, which a write of the booking by its owner still updates or removes.
- **Copies of one reservation** (`booking/copies.go`). Two people on a trip who import the same reservation each keep a booking, as each has their own mail, maybe their own seat, and a booking left if the other's goes. `bookings.same_as` names the one that is shown for it, and `outdated` says that the one shown has had news this one has not. `settleCopies` sets both after every booking write or member change, under the trip's lock (`onTrip`).
  - **What becomes a copy** (`sameReservation`). Another person's booking of the same type (a vacation rental is a hotel, a tour an activity) with the same confirmation code that says the same times, and has the same cancelled (**What is cancelled**, below). For a stay the same dates are enough; for a flight the flights must match too; the name must match for type `other` and, but for flights and stays, where either has no hour, so two tours at one hour under an agency's code are shown as one. With no code on either side, name and start must be the same and the prices not differ, so two tickets that two people each bought without a code are shown as one. A code on one side alone is never a match, and a person's own bookings are never copies of each other. The booking written last becomes the copy.
  - **A later change** (`copiesOf`). What counts is a change to the times, the flights, the code or whether it is cancelled (`says`): a name, address or price that a mail words anew stays with the booking the mail went into. A mail that changes the one shown makes its copies `outdated`. A mail that changes a copy which said the same until then makes that copy the one shown, and the rest `outdated`. A new code changes only the booking it is given to. That is judged by what the booking said before the mail, not by `mail_issued_at`: the last mail may have been about another flight of the trip. There are two exceptions, both for a booking just made from one mail: it has every flight of the other, by number and with its hour, and was issued later (`reissues`), or it is the same flights under the same code but for more of them being cancelled (`cancelsCopy`): that one is then shown, unless the cancellation is certainly older than the other's last mail. An itinerary issued after a cancellation takes it back only in the booking of the person who imports it: where another's is shown, that one stays cancelled, unless they had imported the cancellation as well. Where no code says that two people's flight tickets are one, a cancellation of one sets them apart. Anything else that differs is shown beside the other, since hiding a real booking is worse than showing one twice: a booking that a person made another by its times, code or type, or by its name or price where those tell it, and the one shown, if they edited it at all, when a mail then changes a copy of it (a copy they edited is still made `outdated` by a mail that changes the one shown), a code given to one of two that had none, two people who each forward another change, a first import that is a cancellation (but a flight's with a code, above) or a change to anything but all the flights, or is older than the booking there, a receipt beside its flight.
  - **What a reader gets** (`oncePerReservation`): their own copy, unless it is `outdated`, or else the one shown. A price only another copy has is lent to it.
  - **The plan and the dates** (`settleItems`). A reservation has one booking's plan items: those that were there before the booking just written, whoever's, go to the one shown, with what the traveler did to them. A copy does not count for the trip's dates if the person whose booking is shown can edit the trip. When the booking shown is deleted, edited apart or leaves with its person, the copies are shown and get items: as one if the booking is gone, an `outdated` one behind one that is not, and otherwise as one if they agree.
  - **An account deleted** takes its bookings without `onTrip`. `same_as` has no foreign key, so copies that named one of them are still shown as one, and one of them gets plan items at the trip's next booking write or member change. The deleted booking's items stay as items of no booking.
  - Duplicates from before `same_as` are settled at the trip's next booking write or member change; no migration does it.
- **A person moving the start** (`trip.Service.Update`) moves the trip: booked items go to the day their date now gives, and the plan keeps its day numbers and so moves with it.
- **A later mail about a flight** (`findFlight` in `booking/service.go`, `mergeFlight` in `booking/merge.go`) is compared journey by journey with the caller's flights on the trip that have its confirmation code or, if no booking there has it, with those that leave within a week of it and pass `sameBrand` or, for a notice whose provider is only an airline's code from its own numbers, have a flight of that airline on that date (`sameAirline`). Of several bookings it goes to the one it is the same as, then one it repeats and adds to, then the nearest in date (`closeTo`). There are three outcomes, and the first that holds is taken:
  - **It updates the journeys it is about.** A journey of the mail is a booked one when it has the same flight numbers or the same end airports (both beat one), and of several the nearest in departure date. A city with no code is the airport that the other side, mail or booking, writes with that city and a code, if there is only one (`withKnownCodes`); both ends must match. The mail's legs take the place of that journey's, a connection rebooked to a non-stop included, and every other journey stays. Flights that repeat part of a connection, number and date, take the place of that part only, and a journey with the booked one's flights and more around them takes its place. One flight that fits no journey so is told by its number ("1234" is "AC1234" where only one of the two names the airline), on the same date if it gives one, or, where one of the two has no number, by its departure to the minute, or by its date if one of the two has no more. In a `notice` with the booking's code, or one that names the old flight in `cancelled_flights`, a flight with another number takes the place of the booked one of a connection that goes between the same airports on the same date (`takesPlaceOf`). An old flight that a notice names and that no new one takes the place of stays, unmarked. Without either it may be the boarding pass of a flight nobody has booked here, and is a booking of its own. A mail that has every booked journey may add more. What a mail leaves out of a flight stays as booked, its arrival only if it leaves when it did, and so does an airport spelled another way, unless the mail is the first to give its code (`clearerAirport`). A date with no time of day fills in when a flight leaves and never moves one whose date is known (`dropOtherDate`): it is as often the day of a receipt.
  - **It replaces the booking**: under the same code, if that is the code's only booking that names a flight, with no fewer journeys than are booked, an airport code for every end of every leg, none of them in common, and a start with a time of day.
  - **It cannot be told**, a tie included, and is stored as a booking of its own beside the other, which is left as it is, for the traveler to delete the wrong one. `bookings.apart_key`, a hash of the flights it names, lets the unique index hold two bookings under one code and still only one of each mail.

  **A mail about a flight that was replaced** would put it back, so two kinds of mail that name a flight change none that is booked under their code, and are no booking beside it (`fillsOnly`): a `cancellation`, whatever it names, and a mail with no time of day whose numbers are of no booked flight, where a booking under the code has a date. They fill in like a mail that names no flight, but for what is about one flight, and set no issue date. A cancellation that gives another flight is to be parsed as a `notice`; where it is not, the old flight stays, marked cancelled. A dated flight on a route that is not booked is still a booking of its own (`onBooked`), and where the code has no dated flight each such mail is one, or the second of two receipts before the itinerary would be lost. In any mail, a booked flight gets another number only with a time of day.

  A mail that names no flight (`namesFlight`: it has no number and no leg with a time of day, and neither both ends nor one of them with a start at a time of day), such as a receipt, a bag fee, a cancellation or "Your trip to Cancun begins on 13 March", never moves anything. Where the code has a flight booking it goes to the first of them and fills in only what that has nothing of: provider, guests, price and details (`FillBooking`), as a mail of another type does that has no name, time or place; a cancellation deletes nothing. Where it has none, or the mail has no code, the mail is stored with no start or end, since the date it gives is as likely the day it was bought, counts for no trip dates and has no item; the first mail to name a flight under its code fills it, and is taken whole, unless the traveler has changed the booking.

  A list of one flight that leaves out its number or an airport is read as the flight the rest of the mail or booking names (`flightAsLegs`), and the first of a list with no time leaves when the mail or booking starts, unless another may leave no later (`lendStart`). So a new start beside a list with no times moves the first flight and the booking together. Where a connection would then leave before it, it is the third outcome. A leg with no number, airport or time is dropped when the mail is parsed (`dropEmptyLegs`), and a mail that names no flight adds no legs to a booking already there.

  Legs stay in departure order, and an update after which a booked journey would no longer start a journey of its own (`FlightJourneys`) is the third outcome, since that journey's item would go. Items follow their journeys when the order changes (`planBefore`), and an item that still has the title its flight gave it gets the new flight's. The booking's own start, end, zone and places are its first journey's; a price is taken only from a mail that has every journey.

  **What a flight is called.** Whatever its mails are called, a flight booking is called by its flights (`flightTitle`): "Flight Ottawa → Cancun and back (AC100, AC101)" where it ends where it began, with every stop where it comes back through a third place ("Flight Ottawa → Cancun → Mexico City → Ottawa (…)"), and else by its first journey. Each item has its own journey's title (`JourneyTitle`). An airport given as "Ottawa (YOW)" is written "Ottawa". The parsed title is used only for a flight with neither both airports nor a number. A title stored before this stays until a mail next changes the booking, and an item that has one is not taken for one the traveler named. The confirmation code is taken out of the parsed title of any type (`withoutCode`), since everyone who can see the plan reads it. One of letters or digits alone goes only where a word or bracket marks it as a code or it is the whole title, so "Hotel Noma" keeps its name. A booking whose mail leaves no title is called by its hotel, provider or type (`unnamed`). The parser also says whether a mail is an itinerary (`mail_kind`). A mail that is none does not change the provider (`keepProvider`), or the airline unless it names a flight of another airline (`sameCarrier`): the parser may guess either from a flight number. For a booking that is no flight only a `notice` leaves title and provider alone; the title of a `cancellation` is taken, as nothing else in a booking says that it is cancelled.

  **How often, and in what order.** Mails change a booking until a person edits it: `UpdateBooking` sets `edited_by_person`, and `MergeBooking` refuses such a booking (a mail that names no flight still fills what it has nothing of). Naming an item is no edit of its booking. The texts of the mails taken are kept together in `raw_source`, each once, the last one taken first and one issued before those last (`withMail`, `Mails`), but not that of a mail that only fills; the chat is shown the price and the start of a booking's mails (`bookingMails`), of 16,000 characters an even share for each booking. A `notice` or a cancellation raises the price a booking has but never lowers it or changes its currency: the amount may be that of a seat, or a refund. Rows changed before that column existed are marked too, as nothing says whether a mail or a person changed them. `mail_issued_at` is when the latest mail that the booking was made from or that changed a flight of it (number, airport, departure or arrival; for any other booking, that gave a start or cancelled it) was issued, by the `Date` or `Sent` line in its text (`issued_at`, which the parser reads). A flight booking made from a cancellation, or from a mail with no departure time, has none (`asBooked`), so an itinerary issued before that mail still replaces it. The header's `Date` is not passed on: mails are found by the traveler's own address, so it is nearly always the forward's. One more than a day ahead is dropped, and so is today's date with no time of day or at exactly midnight, as the parser is told the date; a mail sent today at another time keeps it, or the itinerary forwarded after a change would undo the change. A mail certainly older than that only adds what the booking has nothing of, journeys included. If either is not known, the order they come in decides. A merge goes only into the booking as it was compared (`updated_at = seen`); one changed since, like a code taken since, is looked at again, five times at most (`store`). `was_updated` is true only if the booking says something else afterwards (`changed`), so the app calls one whose mail had no news left as it is.

  **What is cancelled** (`booking/cancelled.go`). A cancellation changes nothing that is booked, so what it says is kept beside it: `cancelled_flights` lists the booked flights that a mail cancelled, by number (or route), date and the latest the mail can have been issued. For a booking that names no flight yet it has the numbers the mail gives, or `all`, which becomes the flights when a mail brings them: those of that first mail, and not of a further one. The parser says which in its own `cancelled_flights`, by number or `["all"]`, as such a mail often lists the flights that still go; where it says nothing, only a mail about one flight cancels it. A connection given as one flight is all of it, and a number on two dates is neither without a date, but for one flight that goes on past midnight (`flightsAt`). A flight that takes the place of one listed, or the same number on another date, is not cancelled. A mail issued before the latest that changed the booking's flights cancels nothing (one that only repeats them does not count, so an old cancellation forwarded after it does cancel), and an itinerary issued after the cancellation that still has the flight takes it back, as does one that gives a booking the code it did not have, unless it is certainly older; otherwise, without issue dates neither is known, and it stays cancelled. Anything but a flight has only its title, which the parser starts with "Cancelled: ". This is news, not a rewording, so it also reaches a booking a person edited (`SetBookingCancelled`), except a transfer of several trips.

  It is shown by the title: `ShownTitle` puts "Cancelled: " ahead of a flight's stored title, or "Part cancelled: " where some of its flights still go, for everything read through `ForMember` and in every booking the API returns. The plan item of each journey has its own, a title the traveler gave it included; when it goes again only a mark that stood for the news is taken off (`remarked`). A booking cancelled as a whole (`Cancelled`) is left out of the trip's cost, the conflict checks and what counts as having accommodation, whether or not the money came back, which no field says. It keeps its place on the plan and in the trip's dates: a trip is rebooked more often than given up.

  Known limits. A mail with no issue date is taken as the latest, so an itinerary or a change sent again without one takes back a change made after it. There is one issue date for a booking, so an older change to one journey, or its cancellation, that comes after a newer change to another is not taken. A time with no offset is read as UTC, so two mails within hours of each other may be put in the wrong order. A change that gives a date and no time is not taken. A booking cancelled as a whole under a code that several flight bookings share is marked on one of them, and so is a cancellation without a code of a flight that two bookings have. On a first mail, or for a flight with no date, the day of purchase is still taken for the flight's until a mail has its time. There is no table of airports: where neither side writes a city with its code, only the flight's number or time tells that it is a booked one. A mail with no time of day that is about a further flight, under a code that has a dated one, adds none unless it gives both a date and a route that is not booked, and a new number given with no departure time is not taken. The first mail about a flight may be a cancellation, and is then booked like any other. Of three flights a day between two cities, a change to one takes the place of all three, which are one journey; and a second itinerary on the same route with other flights takes the first one's place, under the same code or, where neither has one, within a week. Mails about two flights that come before the itinerary are two bookings; it is merged into one, and the other stays. A flight mail read as `other` when it is sent again is a second booking, since the first is not called what the mail is.
- **A transfer of more than one trip** (`booking/transfers.go`), an airport pickup and the way back on one voucher, keeps them in its details' `trips`, in the order they leave, each with its pickup, drop-off, time, flight and driver. The booking's own start and places, and the details' top-level fields, are the first trip's. A transfer of one trip has no `trips`, only the top-level fields, and starts at its `pickup_time` where the mail gives no start. Each trip of several has a plan item titled by its places ("Transfer Cancun Airport T4 → Hacienda Tres Ceibas"), counts for the trip's dates and is listed in the chat's context. A trip with a date and no time is on its day with no time, as a flight is. All of a booking's trips are read in its one zone. A transfer stored before this, with a `pickup_time` and no start, changes only when a mail about it comes in.
  - **A later mail** (`mergeTransfer`). A trip too many is a nuisance, one too few a missed ride, so where it is not clear that a mail is about a booked trip both are kept. Each trip of a mail changes the booked one it is the same ride as (`sameRide`, `tripsAbout`), one to one; every other booked trip stays, and every other mailed one is added if it says enough to be a ride (`isRide`) or the mail lists more trips than are booked. The same ride has the same flight, or goes the same way with the same pickup or drop-off. If the other end is another place, only an airport shared is enough, or the same minute: a new hotel is the same ride from the airport, and a day trip is not the ride from the hotel to the airport. A trip with neither a flight nor a place in common is the same only where no place differs, and it is in the same minute or has no other flight and the same date, or no date. Of several, one with nothing different goes first, then one on the date, then the one with the most in common, then the nearest in time; one that could be about several, as one that gives only a driver, changes none. "Hotel lobby" and "main gate" are no places to compare by (`placeKind`), and the first does not take the place of a name. Another date takes the known time along, which was that of the old day; the same date with no time leaves it.
  - A mail that does not have every booked trip leaves the price and the title. A cancellation adds no trip and only fills in; its title is taken if it is about every trip or names none. A mail issued before one taken changes no booked trip and only fills in what that has nothing of, but its trips that are no booked ride are added. Any other mail with a time for every booked trip sets the zone, a `notice` only if it also brings a further trip or a place the booking did not have (`otherPlace`): for one that names no town the parser guesses. Otherwise a mail's times are read on the booking's clock. With no code in common, a mail is about the transfer of the same brand that has the nearest trip it is the same ride as, within a week (`closestTransfer`; with another place or flight only on the same date), or is a booking of its own.
  - Known limits. A trip too many is for the traveler to delete with its item: one that changed its date and gives neither place nor flight, one whose places are written too differently, or, where a mail changed the pickup, the old one from an older voucher. A second ride from or to the same airport under one code, given in a mail without the first, is taken for that one changed. A zone guessed for a notice stays if the voucher that comes in after it was issued before it. A one-way transfer with a date and no time is stored as at midnight, like any other booking. A cancelled trip stays on the plan, and the booking does not say which it is. Trains, buses and ferries there and back are still one item, for the way out: their details have no list of trips.
- **Bookings of several types under one code**, as an agency's or a package's are, are each a booking of their own, with its own items: a mail finds only bookings of its own type (`FindBookingByConfirmationCode`, `findFlight`), and `apart_key` lets them share the code (`firstKey`). Of one type too a code can have several, where they name different things (**Another booking, or the same**, below); two transfers under one are one with both trips, and of type `other` two are one only by the same name or the same start to the minute (`sameOther`). A mail sent again and read as another type is recognised (`sameByAnotherType`) by the same start and name if one of the types is `other`, and by the same start for `hotel` and `vacation_rental`, or `tour` and `activity`; otherwise it is a second booking. News read as the other of such a pair (`typedAs`) takes the type of the booking with its name, unless the codes differ or one of its own type fits.
- **Several bookings in one mail** (`also_booked` in the parser's answer, `booking/several.go`). A package's flight, hotel and transfer, or two trains on one ticket, are each imported as if they came alone (`ingestOne`), the mail's kind and issue date being those of all. The first is the answer's `booking`, the others are in `also_ingested`.
  - **What is one** (`each`, `beside`). An entry that nothing tells from an earlier one, neither a code, nor what it names, nor its day or hour, is left out. Flights and transfers under one code, or with none, become one booking with the legs or trips of all, and the sum of their prices. One train of a journey that is listed too is left out. Where the parser gives an order as a whole and then each train of it, the whole is dropped (`firstOfSummary`) and its price goes to the first train, unless each has its own. Trains of one mail share its code; anything else has a code only where the mail gives one for it. Left out and logged (`further`): an entry that cannot be read, one of no known type without a title and a date or code, and a further flight with no code, number or airport.
  - **What the mail has just made** (`siblings`) is never what another entry of it is about, although one text is behind both.
  - **The mail again** (`shareOut`). Before any entry is stored each is paired with the booking of this text it is most like, then the nearest in time, and keeps off the others' (`besides`), but for a journey that several of its trains are of. Flights are not paired, as they are compared by their legs. A mail that is behind several bookings of a type only fills in what they lack, and no price (`behindSeveral`): one may have been moved since, and its neighbour is no news of it.
  - If one of them cannot be stored the others are, and the import fails. Importing the mail again adds what is missing. An undated thing that the parser calls something else the second time, a list of hotels it once gives as one booking and once as several, and anything on no trip are there twice.
- **Another booking, or the same** (`booking/another.go`), for anything but a flight, a transfer or `other`. A mail is compared with the bookings of its type that have its code or, if none is it, with those within a week, booked with the same company and not under another code (`FindBookingFuzzy`, `sameBrand`). Losing a booking is worse than showing one twice, so a confirmation (`itinerary`) needs more to be one that is booked than news of it does.
  - **What they name** (`relationTo`). The restaurant, hotel, tour, ship or pickup place, without the words that say nothing ("hotel", "dinner"): all words of one in the other is the same thing, none in common another. Some in common (`someAlike`, "Trattoria Mario" and "Trattoria Sostanza") is another thing for a confirmation, unless it is a stay with the same code and the same dates, and neither the numbers in the names nor the addresses differ (`otherPlace`). News of it is about the one booked within four hours of it, or on its days for a stay, a rental or a cruise. Where one has no name the titles are compared, and count for less: a reminder may have its subject there.
  - **Rides** (`rideTo`) go by their numbers and both ends, without "Hbf" and the like. The way back, on or to there is another ride, and two stations of one town are told apart by all of their words. A number of three digits is a train's own, so a station spelled otherwise does not matter; a shorter one is of a line. One train of several listed, or one that news says runs within the journey's time, is `partOf` it. News of an unnumbered ride with one end the same is about that ride where it is the only one under the code and leaves within four hours of it.
  - **When** (`fits`, `sameByTheClock`). The same minute settles what the names leave open, and under a code what they contradict, but for stays and for a cancellation. A confirmation for another day is a booking of its own, unless it is a stay, rental or cruise with nights in common with the one booked (`overlaps`), or has its code, name and (for a ride) number; and also then where both mails were issued on one day (UTC). News of the same name moves or cancels a booking on any day; without a name and a date, and with several it could be of, a notice changes none (`oneOfSeveral`) and a cancellation is shown as a booking of its own.
  - **The very mail again** (`isOf`, by its text) is of the booking it made or changed, whatever that has become, and changes nothing if a later mail did (`olderThan`).
  - **What a merge may change** (`mergeInto`). News or a ticket of one train of a journey only fills in what the journey lacks; its cancellation marks the journey "Part cancelled: ". A notice of another number on the same route (`otherRide`) takes its place, without its seat. A `notice` or a cancellation adds to a booking's details, but for the dates in them when the start moves.
  - A second booking under a code has `apartKey` for its `apart_key`, or a longer one where a booking that has become another keeps that (`freeKey`).
  - Known limits. Shown twice: a thing that two mails call by other names, but for a tour or a ride at the same minute under one code; a ticket exchanged for another day by a new confirmation; a confirmation that comes again in other words after the booking was moved; a hotel that an agency replaced under its code, or whose dates and name both changed; a mail so long that its stored text is cut. Shown once: one name on two dates under one code where the mails were issued on two days or do not say when, lunch and dinner at one place on one day without a code, and two hotels with a word in common under one code for the same dates, where the mails give no addresses. A cancellation of a journey whose trains are booked apart marks one of them, and a journey whose trains are cancelled one by one stays "Part cancelled". News of another train that leaves later from a station the ticket does not name is taken for one of a journey where the ticket has no arrival time, and does not move it.
- **Items from before `booking_date`** (migration `20261223000001`). A mail merged into a booking used to change the booking and not its items, so where the two disagree either can be right, and the migration changes no value already stored. It gives an item `booking_part` 0 and its `booking_date` only where item and booking have the same start and the item is already on the day that gives, and never a flight's later journey. Any other linked item has neither: it is not placed by its booking and is no part of the plan, keeps the calendar date it is shown on when the start moves (`KeepUnplacedItems`; day 1 if that is before the start; its day number if the trip had no start, or the start moves more than 60 days), and goes when its booking is deleted. The next write of its booking gives it its part (`booking/match.go`, `matchItems`): by the route in its title, its start, its title, its date, or as the one item left for the one part left. From then on it follows its booking like any other. One that matches nothing stays as it is, and while it may stand for a part, no item is made for that booking.
- **What it cost** (`bookingCosts` in `handlers/chat.go`, `booking.CostsOf`). The chat is given the sum of all bookings by currency and type, the most expensive one, and what the reader booked of it: adding the prices up itself, the model got the total wrong six times of six. A plan or bookings that cannot be read fail the message (`Unavailable`), as the chat would say that nothing is booked.
- **Coverage.** `no_return_transport` is not reported when the trip has two flight bookings or one whose legs end at the airport they began at (`booking.IsRoundTrip`, by `sameAirport`), or when its one flight is the last thing booked and something else starts on an earlier day (`isWayHome`). The import's `missing_return_flight` goes by the same. A flight booking that names no flight yet counts for nothing in it, nor in the conflicts an import reports.

## Persona System

Toqui (the global orchestrator) hands off to composed experts. Each expert is dynamically built from a location profile + theme profile(s). Persona identities (names, descriptions, greetings) are AI-generated and cached for consistency.

**43 locations**: 4 core in `internal/persona/profiles.go` (IT, JP, FR, GB), 39 extended in `profiles_extended.go`.

**23 themes**: 3 core (food, history, distilleries), 20 extended (adventure, wellness, wine, architecture, nightlife, shopping, family, photography, nature, romance, budget, luxury, art, music, craft-beer, diving, hiking, accessibility, sustainability, road-trip).

User preferences (dietary, budget, pace — `user_preferences` table, `/api/preferences`) are appended to the system context in all modes.

## Chat Tool System

The AI in chat has access to tools injected by the handler layer (`internal/handlers/chat.go` `SendMessage`). Tools are mode-specific and use callbacks to emit stream events to the frontend.

### Available Chat Tools

| Tool                     | Modes     | What it does                                                                                                | Stream Event      |
| ------------------------ | --------- | ----------------------------------------------------------------------------------------------------------- | ----------------- |
| `create_trip`            | selection | Creates a new trip when the user describes travel plans. Optional `start_date` / `end_date` (YYYY-MM-DD), for dates the traveler pinned to calendar days, relative ones included; a month, season or length alone gets none. `start_date` is the arrival day and `end_date` the last day there, so "5 days from March 3" ends March 7 and "I land tonight at 10pm and have 2 days" ends two days after today. Bad dates are refused with nothing created (`invalid_start_date`, `invalid_end_date`, `end_before_start`, and `trip_too_long` past ten years; `parseTripDateArgs`, the rule `update_trip` shares). The result carries `trip_days`, the day table, because the selection prompt was built before the trip existed, and when dates were saved its message has the model tell the traveler which, so a miscounted date gets corrected | `TripCreated`     |
| `select_trip`            | selection | Matches vague references to existing trips; the result carries the trip's dates and `trip_days`             | `TripSelected`    |
| `create_itinerary_items` | all modes | Adds structured day-by-day items; each item's `location_name` is stored and handed to `places.Locator` for a map position. In selection mode, uses a deferred trip-ID resolver so an expert can persist items in the same turn as `create_trip`. An item that comes without a `day_number` is put on a day by the tool and flagged in its result (`day_chosen_by_tool`, `day_chosen_by_tool_count`): beside items that have a day, the day of the one before it; when no item has one, today on an active dated trip (read in the trip's time zone, UTC without one), otherwise the first day with nothing planned, or the emptiest day of a dated trip that has none. A call of two or more such items that one day already holds in full goes to that day, as does a single item the tool saved earlier in the same turn, so the duplicate check reports the repeat present instead of saving it again. A run of more than 8 such items (those ahead of the first dated item counted with those after it) is still rejected whole (`missing_day_number`, nothing saved), since that is a multi-day plan the tool cannot lay out. Items that come without `order_in_day` are numbered, and once the items are saved the days they joined are settled (see **New items take their place** below). Optional `start_time` and `end_time`: see **Item times** below. | `ItineraryUpdate` |
| `delete_itinerary_items` | planning, companion | Removes items of the chat's own trip named by ref (`items`), or clears whole days (`days`). Titles are not accepted. A cleared day keeps its booked items and whatever the same turn put on it; both come back in `left_in_place` and go only when named by ref. See **Plan edits** below | —                 |
| `move_itinerary_items`   | planning, companion | Moves items named by ref (`items`), or everything on a run of days (`from_day`, `day_count`), to `to_day`, in order. `existing` says what becomes of what that day already holds: `keep` (the default for named items), `swap` or `remove`; whole days moved onto days that hold something need it. A whole-day move leaves booked items where they are. See **Plan edits** below | —                 |
| `edit_itinerary_items`   | planning, companion | Changes items named by ref in place, only the fields sent: time, title, description, place, type, cost. See **Item edits** and **Item times** below | —                 |
| `update_trip`            | planning, companion | Updates trip title/description/destination countries/dates. A new start date moves booked plan items, and a changed date stops the trip's dates following its bookings (see "Bookings on the Plan"). **Owner-only**. When it sets a date the result carries `trip_days`, the new day table, and its message tells the model that this table replaces the "Trip days" list and the itinerary's day labels in its instructions for the rest of the turn: the system prompt is built once per turn, so the old table is still in front of the model | `TripUpdated`     |
| `suggest_expert`         | all modes | Hands off to a composed expert persona. Ungated (the free-tier handoff cap died with tiers). Mid-turn handoff: a channel swaps the system prompt so the expert answers in the same turn. | `PersonaSwitch`   |
| `nearby_places`          | companion | Finds nearby places using the user's cached location (Google Places)                                        | —                 |
| `get_weather`            | planning, companion | Current weather + forecast via Open-Meteo (no key required)                                        | —                 |
| `currency_convert`       | planning, companion | Live exchange rates via frankfurter.app (no key required)                                          | —                 |
| `web_search`             | all modes (global registry) | Web search via SearXNG or Google Custom Search (`SEARCH_PROVIDER`). Always registered: without a backend it's a stub returning a success-shaped `no_web_access` result so the AI falls back to parametric knowledge instead of retrying. | — |
| `place_lookup`           | all modes (global registry) | Place details (address, rating, hours, coords) via Google Places. Always registered; a graceful `no_place_data` stub when `GOOGLE_PLACES_API_KEY` is unset. | — |

**Itinerary days** (`itineraryToProto`, `buildBundleItinerary`): days are not rows. `ItineraryDay.date` is the trip's start date plus `day_number` − 1 (the rule `lib/tripDays.ts` applies), and day 0 (unscheduled) then has none. Only a trip without a start date returns the date `UpdateItinerary` stored with the day's items, for any day including day 0. `itineraryToProto` takes the trip row, so `GetItinerary`, `UpdateItinerary`'s response and the chat stream's update (`ChatHandler.ItineraryUpdate`, which reads the trip again because `update_trip` may have moved it that turn) cannot leave the start date out. `ItineraryDay.id` is derived from the trip id and the day number (`itineraryDayID`), so it is the same on every read and survives a change of dates.

**Ownership gating** (`BuildPlanningAndCompanionTools`, #263): itinerary write tools are given to the trip owner or a collaborator with editor role; `update_trip` is owner-only. `delete_itinerary_items`, `move_itinerary_items` and `edit_itinerary_items` change the plan through `trip.Service` (`RemoveItineraryItems`, `MoveItineraryItems`, `MoveItineraryDays`, `EditItineraryItems`), which checks owner-or-editor itself in the transaction that makes the change. Where a tool needs the plan before that, to resolve refs or to answer with it, it reads it through `GetItineraryForOwnerOrEditor`, which makes the same check. So an editor's chat can move what their app can, and a member removed or made a viewer mid-turn is refused (`forbidden`) and shown none of the plan, whether or not the ref they sent names an item.

**Plan edits** (`internal/trip/plan_edit.go`, `internal/handlers/plan_refs.go`, `tool_delete_itinerary.go`, `tool_move_itinerary.go`, `tool_edit_itinerary.go`): how the chat changes what is already on the plan.

- **Refs.** The itinerary listing in an owner's or editor's prompt (`planListing`) puts a ref in square brackets in front of every item: the first 8 hex digits of its id, more only where two items of the trip share those (`planRefs`). The tools take refs and day numbers and never titles. An entry is the ref, with or without its brackets, and after it nothing or that item's own title, whole or as the listing cuts it (`[3a20af00] Hike`). With anything else after the ref (`"[3a20af00], [88c9dee7]"`, `"[3a20af00] Hike, Villa"`, the listing's own ` (booked)`, a time or a cost) it resolves to nothing, and the answer asks for the refs alone as a list (`resolvePlanRef`): the rest may name another item, and a move of the first with `existing: "remove"` could delete that one. A ref is looked up among the chat's own trip's items (`resolvePlanRefs`): one that names nothing comes back in `not_found` as "no such item" with the ref, one that names two items is refused with both candidates, and the rest of the call is still made. The exception is a move with `existing: "remove"`, which is refused whole when any ref fails. When nothing resolves the result is an error with the whole plan in `plan_now` to take refs from. A viewer's listing has no refs.
- **The listing is current.** It is read from the database every turn and headed with one sentence saying so (`planCurrent`): it overrides what earlier replies and tool results in the conversation say, which is how an edit made in the app reaches a long chat. Days with nothing planned are listed as such, up to the trip's last day when that is known (`emptyUpTo` in `planListing`; `planWholeNow` does the same with `through_day`, in a whole-plan tool answer): asked to cut down a day that was only missing from the list, the model removed items from another. It shows the first 60 items (`maxContextItems`). A whole-day move or clear acts on every item of the day, listed or not, and its result names each one.
- **The plan is shown beside the message** (`withPlanNote`, `internal/chat/plan.go`). In a chat that already has messages, and in any chat for a message that reads as a question, the same listing is added to the end of the traveler's message in the request to the model: in a long chat the model went by its own older replies, which stand nearer than the system prompt. It comes from `SendMessageParams.CurrentPlan`, which reads the database and checks access each time. It says that what earlier replies call planned and the list does not have was removed since. The note is never stored, and `mostRecentUserContent` cuts it off, so the loop's detectors see only what the traveler wrote.
- **Earlier results are not the plan** (`earlierToolResult`). A stored result of an `itinerary` tool is sent to a later turn without its `plan_now`, and with a message saying that the plan may have changed since. Both held for the turn the call was made in. A call that changed nothing (`changedNothing`: held, `not_needed`, refused, failed) keeps what its own message said, so that it does not read as one carried out. The stored record is not changed.
- **A question is held, not refused** (`chat.HoldFor`, `planQuestionGate`). When a message is worded as a question about the plan, or about what is near a place (`ReadsAsQuestion`), or says outright that it is after ideas ("just ideas for now", "don't add anything yet") and asks for no change anywhere (`wantsOnlyIdeas`: "Plan days 1-3 but don't add anything on day 4" is a request), the turn's first plan call changes nothing: it answers `held_for_question` with the whole plan and asks the model to make the same call again if the traveler asked for or agreed to the change, and otherwise to answer. For a question it says that people ask for changes that way ("do you mind...") and not to ask them to confirm; for ideas, that the message seems to ask for ideas, and to make the call again if it does ask for the change. The calls sent together with that first one are held as well, since the model had not read the answer (`chat.ModelCall` numbers the model's calls in a turn); every later call runs as usual, in companion mode through the companion gate. The first is a list of English words, the second has the plainest forms of a few other languages too, and both are often wrong ("great! and what's on day 6?", "is it ok to clear day 3?"), so nothing may be refused on it, and nothing in code stops a model that repeats its call for a mere question. A turn with a held call goes on whatever the stop reason and has a step more than `maxToolLoopIterations` for each step with a held call, up to `maxHeldSteps`; the call is left out of `closingNote`, and a turn that held one and changed nothing on the plan, by the tools' own counts, nor on the trip (`update_trip`), has "Nothing on your plan was changed in this reply." put at the end of its reply. That line is also the whole reply when the model answers a held call with nothing, twice.
- **New items take their place** (`Service.SeatNewItems`, `internal/trip/plan_new_items.go`). After `create_itinerary_items` has inserted its items, one plan edit settles their days: an item with a time goes where that falls among the day's timed items (`planDraft.settle`), then each item without one goes to the position it was sent for, moving what was there down, and the day is numbered 1..n. A booking's item still at position 0 stays first. If that edit fails the items stay as inserted, and the failure is logged.
- **One transaction per change** (`Service.editPlan`): lock the trip row (`LockTrip`, `FOR NO KEY UPDATE`, the one lock that bookings, a change of members and a person's change of the start take too), check that the caller is the owner or an accepted editor, read the trip's items, apply the change in memory (`planDraft`), put every day it touched in the order the app shows (`trip.InClockOrder`) and renumber it 1..n, write (`PlaceItineraryItems`, `RemoveItineraryItems`, `EditItineraryItem`), read the items back, commit. What a change reports (`PlanEdit`) is the rows read back, and for removed items the rows as they were before it. A write that reaches fewer rows than planned rolls back (`ErrPlanChangedUnderneath`). Two plan edits to one trip take turns on the lock. `UpdateItinerary` and item creation do not take it: against one of those a plan edit can lose a row (rolled back as above) or deadlock, in which case Postgres ends one of the two transactions; when it is the plan edit, that is `ErrPlanChangedUnderneath` too (`planWriteErr`).
- **Arguments.** The plan tools read a day as `6`, `6.0` or `"6"`, and one value where a list is asked for (`plan_args.go`); `create_itinerary_items` reads `day_number` and `order_in_day` the same way. What cannot be read is refused with `invalid_arguments` and a sentence saying what could not be read and that nothing was changed, never Go's decoding error.
- **Moves.** A named item that is booked for the day it is on is not taken off it at once: the first call of a turn for that item changes nothing and answers `it_is_booked` (`offTheirBookedDay`), since a move does not change the booking, and a call made after that goes through. After such a hold the loop asks for no items to be saved, and an empty reply is not told to make the call again. Named items land on `to_day` in the order given, after what the day holds or from `position`, which counts in the order the app shows; an item with a time goes no further than the clock lets it (see **Item times**). `after` or `before`, the ref of one item on the plan, puts them directly next to it on its day instead (`MoveItineraryItemsBeside`), and is where the prompt sends "put X after Y". At most one of the three. Refused whole with nothing moved: a ref that names nothing or a `to_day` that is not that item's day (`invalid_place`), an item that is itself moving (`beside_itself`), and an unscheduled one (`no_day`). `create_itinerary_items` takes the same two per item (`tool_create_beside.go`): the item gets that item's day, and is put next to it after it is saved. `from_day` moves everything on a day, `day_count` a run of days. With `items`, a `from_day` sent as well is ignored and the result says so (the model often sends the day the item is on). The move of one whole day changes nothing the first time in a turn, and answers `one_item_was_named`, where the message has the title of something on that day (or, for a swap, on either), or calls a booked ride there by its kind, and the day holds more that would go with it (`heldForTheItemNamed`): asked to swap two items, the model swapped their days. `existing` left out means "keep" for named items. For `from_day` it is asked for (`DisplacedAsk`, `DaysHeldError`, `existing_needed`): when the days moved onto hold unbooked items that are not moving on themselves, nothing moves and the answer names the three values, because a model asked to flip two cities left it out and piled one on the other. Onto empty days, or days with only booked items, it is not needed. `existing: "swap"` sends what the destination days held back to the days the run left, in the same call; when the two runs overlap the run moves and the days it passes over close up behind it (`SwappedDays`: `from_day` 4, `to_day` 1, `day_count` 5 puts Days 4-8 on 1-5 and Days 1-3 on 6-8). `existing: "remove"` deletes what the destination held. Where the two runs of a swap meet there can be the train between two cities, which stays there, or the ride home from a day trip, an arrival or a flight home, which go with their day; nothing stored tells them apart (`linksAt`, `internal/trip/journeys.go`). The code decides where it can: asked for a `journey_between` with every swap, the model sent it, dropped `day_count` and swapped day by day, wrong in 4 of 6 flips. A swap of single days moves whole days. With `day_count` 2 or more, one unbooked journey alone (`IsJourney`, last on the earlier run or first on the later) stays where they meet, unless its day holds another unbooked journey (a ride that evening, or the way out of a day trip) or its title speaks of coming or going (`comesOrGoes`). Those cases and several journeys there are asked about: nothing moves, and `journey_needed` (`JourneyNeededError`) names them and gives the call to repeat in full; `existing_needed` asks it in the same answer. The answer comes in `journey_between`, refs or `["none"]`, which neither the prompt nor the tool's description mentions otherwise: unasked it is ignored, and a wrong one is asked about again. Nothing is asked or kept when either run holds nothing unbooked besides journeys, since then the journey is what the swap is for. The journeys kept take each other's places in reverse, in the swap's own transaction, and one with a time then goes by the clock. A swap is undone by one with `from_day` and `to_day` exchanged and the same `day_count`, and the same answer if it asks; between parts of equal length that is the same call. Not undone: an unbooked item that stood in front of a booked one comes back behind it; a kept journey that went behind a timed item goes with that day on the way back; and a ride that comes to lie alone where the parts meet, such as a metro on the last evening of a plan with no train, is kept there on the way back. The result opens with the journeys kept (`PlanEdit.Between`, `keptBetween`): they are on Day N, their right place, not to be moved, deleted or added again, and one `edit_itinerary_items` call is to turn their words round, from the last thing planned in the first part to the first in the second (`fromTo`). It says of one kept unasked that a ride inside one city, or into or out of the trip, belongs with the rest of its day, and where that is (`PlanEdit.LinkDay`): told to move a train if it was not that journey, the model moved it in 2 of 4 flips. The journeys that opened or closed the plan and went with their days are named, with the advice to ask the traveler about them (`PlanEdit.TripEnds`), and the rest in one line (`otherJourneys`). A swap or a removal whose `from_day` run holds nothing that can move is refused whole (`nothing_on_from_day`, `NothingToMoveError`): carried out it would only empty the destination; when all that run holds is booked, the answer names those items. An item already where it was sent is reported in `unchanged`, not `moved`.
- **Days.** On a trip with both dates, nothing is put on a day past the last one: a move there is refused with the range ("days 1 to 8", `DayOutOfRangeError`, `trip.LastDay`), and so is a swap whose way back would end there (`SentBack`). A day past the end can still hold items, because shortening a trip leaves them where they are, so the days a whole-day move takes from and the `days` of a delete are refused only when they are past the end and hold nothing (`checkSource`), whatever `existing` is. A delete refused for one such day removes nothing at all, not even from the valid days named beside it. A day below 1 is refused the same way. A trip without both dates has no upper bound. `create_itinerary_items` applies the same bound: an item with a `day_number` past the last day is not created and comes back in `outside_trip_items` (`day_outside_trip` when the call created nothing).
- **Booked items** (`booking_id` set). A whole-day move, a day clear and `existing: "remove"` leave them where they are and list them in `left_in_place` with `booked: true`. One named by ref is moved or removed like any other item; an edit cannot change what it has from its booking (see **Item edits**).
- **What the turn put there.** The plan tools of one turn share a `planTurn`: the items the turn created or moved to another day. A `days` clear later in the same turn spares them (`left_in_place`, `put_there_this_turn: true`), because "put X on day 7 and drop what was there" reaches the tools in either order. Naming one by ref removes it.
- **The re-prompt after a move, a delete or an edit.** The loop re-prompts for `create_itinerary_items` when a planning reply describes a plan and no item was saved in the turn. After one of those that changed the plan or found the items already so (`planEdited` in `internal/chat/service.go`), the reply rightly describes the days it touched, and that re-prompt had the model save copies of the items it had just moved. So from then on only a reply that claims to have added or saved something (`impliesItemsAdded`) is re-prompted, in words that say what was moved or changed is already on the plan; the wording that says what the itinerary holds or that it was updated ("your itinerary now has", "now on your itinerary", "updated your itinerary"), the traveler's own request and the classifier no longer count. A call that was refused, or acted on an empty day, changes nothing about the detector.
- **Results.** Each call answers with what it did (`moved` with from, to and position, `removed`, `unchanged`, `left_in_place`, `not_found`, `changed` with, per field an edit changed, `from` and `to`, or `added` for text added to a description, and the counts `moved_count`, `removed_count` and `changed_count`, which the loop's closing note adds up) and `plan_now`: every day the call touched as it is stored afterwards, items in order with their refs. Items with no day are day 0, marked `unscheduled`, and are listed when the call touched one. The message says `plan_now` replaces the prompt's listing for those days for the rest of the turn (`planNowTouched`, the counterpart of `tripDaysSupersede`). `create_itinerary_items` carries `plan_now` too, and names each item it added by `ref`. In the listing, in `plan_now` and in what the plan edit tools list, a title is cut to 80 characters and put on one line (`planTitle`). No result carries database text (`planEditProblem`).
- **`ReorderItineraryItem`** (the app has no control that calls it) is `Service.MoveItineraryItem`, the same edit for one item, with the same rule for one that has a time: the items after it shift, both days are renumbered, the item has to be on the request's trip (`NotFound` "itinerary item not found"), and a `target_day` past the end of a dated trip is `InvalidArgument`. An unset `target_position` means first and one past the end of the day means last. `target_day` 0 is unscheduled: the item is stored on day 0 and no other unscheduled row is written, since those are not a sequence (some have no day number at all). A write that lost a row to another writer is `Aborted`; the client sends the request again.

None of them emits a stream event: `ItineraryUpdate` is sent only when a turn created items. The app refetches the plan when it sees a tool result from any of the four plan tools (`lib/hooks/useChat.ts`).

**Item times** (`internal/trip/times.go`, `internal/clock`): when a planned item is.

- **A clock time, not an instant.** `itinerary_items.local_start_time` and `local_end_time` are nullable `time` columns: what a clock at the place shows, with no date and no zone. So they work on a trip with no dates and stay as they are when the item or the trip moves; nothing converts them except the calendar export. An end before the start is past midnight. An end needs a start and may not equal it (`Times.Check`).
- **Bookings keep `start_time` / `end_time`.** An item with a `booking_id` has instants from its booking and no local times. The chat refuses to change them (see **Item edits**). An item left with instants by a booking since deleted is a planned item: giving it times clears the instants. A new start alone keeps the length they had; where a clock cannot show it (a day or more) the end goes, and `changes` says so.
- **Arguments** (`clockArg`): `15:00` as the schema asks, and `9:30`, `3pm` or `3:30 p.m.`; `none` takes a time away; an empty one counts as left out. Anything else refuses the whole call with a sentence naming the item. In `edit_itinerary_items` a new start alone takes an existing end along, and `start_time: "none"` takes the end too. A time sent to `create_itinerary_items` for an item that is already there is not saved, and the result says so (`times_not_set`).
- **When to give one.** The schema and `planEditingContext` say only when the traveler gave a time or the item has a real fixed one.
- **Order** (`planDraft.settle`). An item given a time, a created one with a time, and a timed one that arrives from another day with no position go to the nearest place in the day after every timed item that starts earlier and before every one that starts later. Nothing else changes places, and an item already in such a place stays. Two booked items go by their instants, else the clock decides (`compareStarts`), a booked one before a planned one at the same time. An instant with no zone is read in UTC there (`startClock`); the app reads it on the viewer's clock, which the server does not know. The timed items of one move go in the order of the clock among themselves, whatever order they were named in. A position, `after`, `before`, a reorder within a day and `ReorderItineraryItem` are obeyed as far as the clock allows. One that the clock does not allow leaves an item of that day where it was, so nothing around it changes, and puts one from another day at the nearest place it may have; the result says where it is and that its time would have to change (`PlanEdit.ByClock`, `byClockNote`). The app's timeline (`lib/tripDays.ts`) puts a day's timed items in clock order among the places they hold and leaves untimed ones where they are stored; `trip.InClockOrder` is that rule on the server, and `internal/trip/testdata/day_order.json` holds cases both are tested on. The chat's listing, `plan_now` and the `position` of a moved item use it, and every plan edit and create stores the days it touches in it, so the shared page, the bundle and the PDF, which read the stored order, agree. A day last written by a booking or a change of the start that nothing joined or left (`placeArrivals`), or by `UpdateItinerary`, is put in that order by its next plan edit. Created items are placed in a second transaction, after they are saved; if that fails they stay where they were sent.
- **Who shows them.** The chat's listing and tool results (`planItemLabel`: `(15:00 to 16:30)`, and `(booked, 14:10)` for a booked item whose own zone is known), `ItineraryItem.local_start_time` / `local_end_time` on every RPC that returns items, the bundle, itinerary search, the shared page (planned items only), the calendar and both PDFs. `CloneTrip` copies them. In `UpdateItinerary` an item with neither field keeps the times of the item with its id, because a client from before the fields sends neither; an empty `local_start_time` clears them.

**Item edits** (`internal/trip/item_edit.go`, `tool_edit_itinerary.go`): `edit_itinerary_items` is the one way the chat changes an item other than its day and order, and the prompt sends every such change there: a model that deleted and re-created an item lost it when the second half was refused.

- **Only what is sent.** The item keeps its id, day and every field its entry does not name. A field left out, `null` or blank is kept; `"none"` takes away a time, the description, the place or the cost (a title and a type can only be replaced). `description` replaces the whole text, which the model is not shown before; `add_to_description` puts text after it, unless the same text is already there as whole lines. A title and a place name are at most 512 characters and a description sent 5000; a NUL character is refused with a sentence, here and in `create_itinerary_items`. A field the tool does not know refuses the call.
- **Booked items.** Title, description, type, place and times come from the booking: an entry that names one of them is refused whole, stays in `left_in_place`, and the message says why (`booked_items` when nothing else was named). The cost and `add_to_description` are allowed, since a booking writes neither. Added text is echoed without what stood before it, which holds the confirmation code.
- **Place.** `EditItineraryItem` drops `location` and `location_checked_at` when `location_name` changes, and the tool then asks `places.Locator` for the trip. `Store.Place` writes an answer only while the item still has the name that was looked up, so a lookup under way for the old place is dropped.

A viewer gets none of the write tools, and their system prompt names none of them. One flag carries that, `chat.SendMessageParams.ReadOnly`, set by the handler from the caller's role: `Persona.SystemPrompt(mode, readOnly)` leaves out the planning rules marked `needsEdit` and renumbers the rest, drops conflict detection and the companion editing block, and starts from the expert prompt composed without its `create_itinerary_items` paragraph; `buildTripContext` swaps the itinerary-tool paragraph for a VIEW-ONLY ACCESS one (`viewOnlyContext`): they can read the plan but not change it, only the owner or an editor can, and the assistant is to say so in a sentence. A new prompt rule that names a write tool has to be marked `needsEdit`; `TestSystemPrompt_ForAViewerNamesNoToolThatChangesTheTrip` fails otherwise. The prompt an owner or editor gets is pinned by hash in `TestSystemPrompt_ForOwnersAndEditorsIsPinned`: a change to it is deliberate, verified against the model, and comes with the new hash. The planning-mode re-prompt for a missing `create_itinerary_items` call (`processEventsWithToolLoop`) runs only when that tool was offered and no create call has settled in the turn (`itinerarySettled`), and not for a message that is one plain question about what is on the plan (`onlyAsksWhatIsPlanned`: not one that opens with an acceptance such as "great!", and not "where's the itinerary for days 6-8?" or "why is day 5 empty?"); nor for one that asks for ideas only (`wantsOnlyIdeas`), save that a reply claiming to have added or saved something is still sent back (`claimsASave`), after a plain question only when it speaks of no old save ("earlier", "already") and shares no word with a title on the plan (`claimsANewSave`); after a held call it asks whether a save was wanted instead of demanding one; after a plan edit it is narrower (see **Plan edits**). Nothing strips tool-call markup a model writes as text.

**CompanionGate** (`internal/handlers/tool_companion_gate.go`): in companion mode, `create_itinerary_items`, `delete_itinerary_items`, `move_itinerary_items` and `edit_itinerary_items` are wrapped by an LLM-classifier gate that only allows execution when the user's most recent message *explicitly* requests an itinerary modification: adding, removing, moving, swapping, reordering or changing an item. A message that plainly asks for one skips the classifier (`hasExplicitModifyIntent`; for moves, a verb with a numbered day, as in "swap day 2 and day 7" or "move the hike to day 7", or "reorder" or "rearrange" with "day", "plan", "schedule" or "itinerary"). A request to move things that opens as a question ("should I swap day 2 and day 7?") or comes with a negation ("don't move the hike to day 7") goes to the classifier (`asksToRearrange`); the older rules for adding and removing make no such exception. A request to change an item's time or details always goes to the classifier. This prevents "recommend a lunch spot" being interpreted as "add a lunch spot to the itinerary." The classifier also sees the end of the reply that the message answers (`chat.Answered`), so that "actually no, Friday" is a change. There is one verdict for a turn (`gateVerdict`), also where none came: asked again for every call, a refused model tried other days until one got through. Fail-closed: an error or no answer within `gateTimeout` blocks the call, with a result (`not_checked`) that says so and not that the traveler only asked.

### Adding a New Chat Tool

Follow the pattern in `internal/handlers/tool_create_itinerary.go`:

1. **Create** `internal/handlers/tool_<name>.go` implementing `tools.Tool`:
   - `Definition() ai.ToolDefinition` — name, description, JSON Schema parameters
   - `Execute(ctx, args) (json.RawMessage, error)` — business logic + callback
2. **Wire** the tool in `internal/handlers/chat.go` `SendMessage()`:
   - Create a mutex-protected callback to collect results
   - Instantiate the tool with service dependencies + callback
   - Append to `params.ExtraTools`
3. **Emit** the stream event in the `tool_result` handler block in `chat.go`
4. **Write tests**: unit tests in `internal/handlers/tool_<name>_test.go`, integration test in `internal/integration/`, and an agentic persona in `tests/agentic/personas/` if the tool introduces new behavior
5. **Update** the system prompt in the relevant mode (e.g. `buildTripContext()` for planning)
6. **Update** this CLAUDE.md doc

### Tool Call → Result → Continue Loop

The chat service implements an agentic tool loop (`processEventsWithToolLoop` in `internal/chat/service.go`). When the AI makes a tool call:

1. Tool is executed immediately; `tool_call` / `tool_result` events stream to the frontend
2. If the stop reason is `"tool_use"`, results are sent back to the AI
3. The AI continues generating with the tool results
4. Loops up to `maxToolLoopIterations` (**7**) until a final response (`"end_turn"`)

This lets side-effect tools (like `create_trip`, `create_itinerary_items`) get confirmed in the AI's reply. All three providers parse streaming events to extract stop reasons and serialize tool call/result blocks for continuation (Claude: `message_delta`; Gemini: `finishReason`; OpenAI: fragmented tool-call deltas stitched by `index`).

**The reply.** A turn's reply is the text of every model stream the loop accepted, in order, each as its own paragraph. A head of a stream that repeats the end of an earlier passage of the turn (Gemini does this after a tool call) is dropped, when the repeat is at least 20 characters long and is followed by a space, a line break or the end of the stream: "Done." twice is the model's own, "Day 1" is not the start of "Day 10", and a stream that carries straight on from the match ("…for you now" before ", and the weather as well.") is another sentence, kept whole, since cutting it would leave half of one. A draft the loop rejected and re-prompted (the fabricated-itinerary and fabricated-handoff retries) is not part of the reply, though its deltas have already been streamed. The same text (`replyText`) is stored as the turn's one assistant message, sent as `message_complete.full_content` and returned by the loop, so a reloaded conversation reads like the live one. The tool-call and tool-result records stored between iterations carry no text; `GetChatHistory` filters them out.

**Time limits** (`streamQuietLimit`, `streamCeiling`, `TurnCeiling` in `internal/chat/service.go`):

- A stream is abandoned when the provider has sent nothing at all for **3 minutes**, counted from when the request is sent: a provider that never answers is abandoned like one that stops mid-stream. An adapter's retries happen inside `ChatStream`, so they share that one allowance; the provider's answer restarts the count, as does every line after it. Every line a provider sends counts, not only the ones that become text: the adapters report SSE lines as `ai.EventActivity` (through `SSEReader.OnLine`), which covers a tool call's argument fragments, keep-alive comments and pings. The chat loop restarts its quiet timer on it and passes nothing on to the client; other consumers ignore it. The limit is this long because some OpenAI-compatible servers send a tool call as a single chunk and nothing while the model writes it, which no adapter can see through; a 22-item `create_itinerary_items` call took about 80 s on a busy local model.
- A stream still going **5 minutes** after its request was sent is stopped whatever it is sending. The providers' HTTP clients allow a request the same five minutes, so a longer ceiling would not be honoured. Theirs can fire first: it runs from each attempt's own start and does not stop while a tool runs, where the loop's runs from the first attempt and does. The loop then sees a provider error, and the reply closes with "The AI model stopped responding" in place of "This reply ran out of time"; nothing else differs.
- Time a tool takes to run counts against neither limit. A client disconnect cancels at once. An abandoned stream's request to the provider is cancelled.
- The whole turn ends **15 minutes** after the message arrived (`TurnCeiling`). `Service.SendMessage` makes one context with that deadline before anything else (`turnContext`) and everything the turn does runs on it, except storing what it produced (`storeForTurn`, below): the budget check, the session and history reads, the model calls made before the reply starts (conversation summary, a new persona), every stream, every tool, the planning-mode classifier and the closing call. Seven streams at their own ceiling would otherwise hold a connection for over half an hour. A stream or tool still running then is cancelled; a tool that ignores its context is not, and the loop waits for it to return.
- A turn that reaches that ceiling with its question stored is always answered: "This reply ran out of time before I could finish." and what the tools did, stored and sent, even when nothing was said and even when the time ran out before the reply began. The question is stored before the turn's first model call so that there is a conversation to answer in; when the question itself could not be stored in time, the RPC fails. A turn that had already used its 7 steps and runs out of time in the closing call keeps the step-limit sentence as the lead of its note.

**A turn that said or did anything always ends with a reply.** When the loop reaches `maxToolLoopIterations`, it makes one more model call with no tools offered, asking for a short account of what was changed and what is left; that text closes the reply. That call is given the plan as stored at that moment (`capSummaryPlan`), and after its text the loop adds the titles the turn removed that are not on the plan now (`goneNote`), which does not depend on what the model wrote. If the call fails or says nothing, and whenever a stream fails, is abandoned for a time limit or comes back empty, the reply so far is kept and closed with a plain note (`closingNote`): which tools ran and how many items their results say were added, removed or moved (`newly_created_count`, `removed_count` and `moved_count`, the plan tools' own fields; a move that replaced what a day held counts under both), or, when none ran, that nothing was changed. Only a failure with nothing said and no tool run, short of the turn ceiling, is a single `error` event with no reply stored. A reply the loop had to close this way is never put in the response cache.

**What a turn produced is stored whoever is still there.** `storeForTurn` writes the reply (through `storeReply`, the one place a reply is written, cached replies included) and, between iterations, each tool call with its results. It writes on a context cut loose from both the client and the turn's deadline, with 5 seconds of its own per write, so a client that leaves as the turn ends, and a turn that is out of time, still find the reply in history, and a store that hangs holds the turn for those seconds and no longer. A client that has gone is noticed at the top of each iteration and when a stream fails: no further model call is made, and what was said and done is stored with the note "The connection closed before I could finish."

**A tool call is stored with its results or not at all.** The two records go to `chatstore.Store.AddMessages` in one call, which is one transaction. A client that leaves while a tool runs can be noticed before that write is reached; then neither record is stored, and the reply's note is what says what the tool did.

**The model is sent whole tool pairs only.** A strict provider refuses a conversation that holds a tool call without its result or a result without its call, and goes on refusing it on every later turn while the record stays in the window. Stored history can hold one: in rows written before the two were stored together, and where the window of recent messages (`recentMessageWindow`) begins between them. `SendMessage` passes the rebuilt history through `ai.PairedToolMessages`: a call counts as answered only by a result in the message right after it; of several calls in one message, the answered ones are kept with their results and the others dropped; a result with no call is dropped; a message left with nothing in it is dropped. The stored rows are not changed.

**The chat stream is kept open for the length of a turn** by two things outside the loop:

- **Heartbeat.** From the moment `ChatHandler.SendMessage` has validated the request until it returns, a `Heartbeat` event is sent whenever the stream has carried nothing for **15 seconds** (`chatHeartbeatInterval`, `internal/handlers/chat_heartbeat.go`), so a proxy with a 60 s idle timeout (nginx's default) never sees an idle connection while the model writes a long tool call or a tool runs. A connect stream takes one send at a time: the handler's sends and the heartbeat's all go through `heartbeatStream.Send`, which holds one lock. The turn itself runs in `ChatHandler.runTurn`, which is given that stream and has nothing else to send on. The heartbeat is the handler's alone; nothing in the chat loop sees it, so it cannot keep a silent model's stream alive. Clients ignore the event; the app only restarts its own 90 s silence limit on it (`lib/hooks/useChat.ts`).
- **Write deadline.** The server's `WriteTimeout` (300 s) would cut a response off at five minutes. `handleChat` in `cmd/server/main.go` registers `ChatService/SendMessage` behind `middleware.WriteDeadline`, which gives that one RPC `chatWriteTimeout` (`TurnCeiling` plus a minute) through `http.ResponseController`. That only reaches the connection if every middleware that wraps the `http.ResponseWriter` gives its wrapper an `Unwrap` method; `TestChatStream_OutlivesTheServersWriteTimeout` runs the real chain on HTTP/1.1 and h2c to hold that.

## AI Provider Architecture

Provider selection in `cmd/server/main.go`, driven by `AI_PROVIDER` + which keys exist:

- **`gemini` (default)**: Gemini primary, Claude fallback. Gemini uses the Developer API when `GEMINI_API_KEY` is set, else Vertex AI via ADC (global endpoint — required for Gemini 3). Gemini 3 thought-signature circulation is handled by the provider.
- **`claude`**: Claude primary, Gemini fallback.
- **`openai`**: OpenAI-compatible primary (Gemini, then Claude, as fallback). `OPENAI_BASE_URL` is the key knob for self-hosters — OpenRouter, Ollama, vLLM, LM Studio, Together AI. Pure stdlib, no SDK.
- **Auto-fallthrough**: with no `AI_PROVIDER` set and only `OPENAI_API_KEY` configured, OpenAI is used (the common self-host case).
- **No provider at all** → startup fails.

| Model Tier | Claude              | Gemini                          | OpenAI default |
| ---------- | ------------------- | ------------------------------- | -------------- |
| fast       | `claude-haiku-4-5`  | `gemini-3.1-flash-lite-preview` | `gpt-4o-mini`  |
| smart      | `claude-sonnet-4-6` | `gemini-3-flash-preview`        | `gpt-4o`       |
| best       | `claude-sonnet-4-6` | `gemini-3.1-pro-preview`        | `gpt-4o`       |

**Cost controls that still exist**: `DAILY_AI_TOKEN_BUDGET` (in-memory global cap → `ResourceExhausted` on the chat RPC), LLM response cache (`LLM_CACHE_*`), Claude prompt caching (`cache_control: ephemeral` on system prompt + tools), model-tier routing, per-user rate limiting. Per-request token usage is logged via slog (`ai request completed provider=... input_tokens=... tool_loop_iterations=...`) and optionally exported as an OTel metric. There is no per-user cost accounting anymore (`ai_usage` / `daily_usage` tables dropped).

## Pre-Commit Requirements

### Never Push Directly to Main — Use PRs

**MANDATORY**: All changes go through pull requests. Never push commits directly to `main`.

**Workflow:**
1. **Create a feature branch**: `git checkout -b feat/description` (or `fix/`, `chore/`, `docs/`)
2. **Run all checks locally before pushing**:
   ```bash
   go build ./... && go vet ./... && golangci-lint run ./... && go test ./...
   gofmt -w <edited files>
   ```
3. **Push the branch and open a PR**
4. **Wait for CI to pass on the PR** — build, test, lint, and integration test must all be green
5. **Run adversarial review** on the PR branch (spawn a review agent against the diff)
6. **Merge via squash**: `gh pr merge --squash`
7. **After merge, verify CI passes on `main`** — if it breaks, fix immediately with another PR

### Keep CI Green — This Is Critical

**MANDATORY**: CI must stay green at all times on `main`. If a merge breaks CI, fix it immediately with a new PR before doing anything else. CI is build/lint/test/integration-test only — there are no deploy jobs.

- **AI/prompt changes**: Run agentic tests or use `grpcurl` to verify AI behavior before merging changes to system prompts, tool definitions, or persona profiles. See "Agentic Testing" below.

### Documentation Updates

**MANDATORY**: Before opening a PR, update this CLAUDE.md, the root CLAUDE.md, and README files affected by the change (architecture, new packages, env vars, security patterns).

### Adversarial Review

**MANDATORY**: Before merging any PR, spawn a parallel adversarial review agent to audit all changes.

1. After implementation and tests pass on the PR branch, spawn a review agent:

   > You are an adversarial code reviewer. Your job is to find bugs, security issues, logic errors, and missing edge cases. Review all changes in these files: [list files]. For each issue found, classify as BLOCKING (must fix before commit) or WARNING (note but can ship). Be thorough and skeptical.

2. Fix all BLOCKING issues, push, and re-run the review.
3. Only merge after zero BLOCKING issues.

**What to review**: all changed files, test coverage of edge cases, security (input validation, ownership checks, injection), logic (off-by-one, races, nil derefs), API contracts vs proto definitions, error handling.

## Feature Implementation Checklist

Every new feature must include:

1. **Implementation**
2. **Unit tests** — same package (`*_test.go`)
3. **Integration tests** — `internal/integration/` (build tag `integration`), real Postgres
4. **Agentic test persona** — if the feature introduces new user-facing behavior
5. **Adversarial review**
6. **Documentation** — update CLAUDE.md
7. **One PR, squash-merged to `main`**

### Testing Approach

- **Unit tests**: No DB required. Test JSON parsing, validation, error paths. Use `persona.NewComposer(nil)` for template-based persona tests.
- **Integration tests**: Real Postgres via `docker compose up -d postgres`. Build tag `integration`. Use `TestEnv.CleanDB()` for isolation.
- **Agentic tests**: Claude agents test the running backend via grpcurl/buf curl. See below.

## Agentic Testing

Black-box testing where Claude agents adopt traveler personas and interact with a running backend. Each agent tests the full trip lifecycle (selection → planning → bookings → companion → sharing → completion) and evaluates both correctness and real-world usefulness. Framework: `.claude/skills/agentic-test/SKILL.md` (under `backend/.claude/`); assets in `tests/agentic/` (personas, artifacts, baselines, `report-schema.json`).

### Running

```bash
# 1. Start infrastructure
docker compose up -d postgres
make migrate-up
make run &              # :8090 — wait for curl -s localhost:8090/healthz → {"status":"ok"}

# 2. In Claude Code, run the agentic test suite (orchestrator creates users
#    via cmd/testctl and launches persona agents in batches of 2)
```

**Rate limit guidance**: launch only **2 agents at a time** — each triggers multiple AI calls against the shared key; more causes 429s that degrade test quality. R-07 uses no AI and can ride along in any batch.

### Test User Management (`cmd/testctl`)

```bash
./scripts/qa-start.sh                                   # preferred wrapper
go run ./cmd/testctl create-user --name "Alice" --email "alice@toqui-test.local" --ttl 8h
# → {"user_id": "uuid", "token": "eyJ..."}
go run ./cmd/testctl cleanup-user --user-id "uuid"
```

Other subcommands: `run-persona` (single-persona replay — see `make agentic-persona`), `diff-runs`, `baseline-compare` (exits non-zero on regression), `validate-report`.

**Critical**: `testctl` generates access tokens only (no refresh token). Do **not** set `toqui_refresh_token` in localStorage — any value causes `refreshTokens()` to fail and wipe all auth state.

### Persona Catalog (34 personas: 8 regression + 26 edge/gap)

**Regression suite (R-\*)**: R-02 family (Costa Rica), R-03 returning multi-trip user, R-05 craft-beer + hiking (CZ + Iceland), R-06 booking-heavy (Barcelona), R-07 UpdateTrip COALESCE (structural, no AI), R-11 food blogger (Mexico City), R-16 history professor (Greece + Turkey), R-20 luxury (Maldives + Dubai).

**Edge & gap coverage (N-\*)**: N-01 companion power user, N-02 chat history integrity, N-03 REST endpoint exerciser, N-04 booking field extraction, N-05 sharing lifecycle, N-06 budget enforcement, N-07 dietary stress test, N-08 adversarial edge cases, N-09 rapid-fire conversation, N-10 last-minute traveler, N-11 lifecycle CRUD stress, N-12 cultural sensitivity, N-13 companion info-query guardrail, N-14 status machine enforcement, N-15 UpdateItinerary round-trip, N-16 fabrication detection, N-17 GDPR data rights, N-18 collaboration lifecycle, N-19 location-aware companion, N-20 free-tier limits (legacy name; limits are gone — persona verifies absence), N-21 trip context regression canary, N-22 launch readiness, N-23 unicode/international, N-24 error recovery, N-25 family pasting already-made bookings into an undated trip, N-26 re-planner (what the chat says it changed against what is stored).

Add new personas as `tests/agentic/personas/NN-name.md` following the existing format (Background, Your Trip, What to Test, Booking Artifacts, Special Attention).

### Booking Artifacts (`tests/agentic/artifacts/`)

Fake confirmation texts for ingestion testing: flight (Delta JFK→BCN), hotel (Hotel Arts Barcelona), activity (Sagrada Familia tour), car rental (Hertz BCN→LIS), hostel chain (Vietnam), ryokan (Kyoto), food tour (Oaxaca), ferry (BC Ferries), bus (FlixBus), vacation rental.

### Report Format

Each agent returns structured JSON: bugs (P0/P1/P2), UX issues, AI behavior issues, tool failures, and 1–5 usefulness scores. Schema: `tests/agentic/report-schema.json`.

## Deployment

Self-host deployment docs live in [`/DEPLOYMENT.md`](../DEPLOYMENT.md) at the repo root (docker-compose single host, Fly.io, Render). The GCP staging/prod infrastructure from the hosted-SaaS era is being wound down — do not add deploy automation or GCP-specific runbooks here.

### Docker Image

The Dockerfile produces a distroless image with two binaries:

- `/server` — main API server (entrypoint)
- `/migrate` — migration runner (reads `DATABASE_URL`; auto-detects `/migrations` in Docker, `db/migrations/` locally)

`docker-compose.yml` in this directory runs `postgres` (postgis:16-3.4), a one-shot `migrate` container, and `backend`.

## Auth Flow

**Email + password and passkeys are the built-in logins; Google OAuth and OIDC are optional and env-gated.** Facebook and Apple sign-in were removed.

**Dual-mode transport**: native apps use `Authorization: Bearer` directly; web browsers use HttpOnly cookies bridged into the Bearer flow by `internal/middleware/cookieauth.go` — all handlers and interceptors see `Authorization: Bearer` regardless of client type.

### Email + password (always available)

- `AuthService/EmailRegister` — `{email, password (>=12 chars), name}`. bcrypt cost 12. Duplicate email → `AlreadyExists`; domain-allowlist failure → `PermissionDenied`.
- `AuthService/EmailLogin` — All failure modes (unknown email, OAuth-only user, wrong password) collapse to `Unauthenticated` "invalid email or password" to prevent enumeration; a dummy bcrypt comparison keeps timing equivalent. Per-IP lockout applies (see Auth Lockout).
- `AuthService/GetAuthProviders` (public) — frontends call before render; returns `{email_password: true, google_oauth: <env-gated>, oidc: {enabled, issuer, client_id, name}, passkeys: <derived>}`. The frontend runs OIDC discovery + PKCE against `issuer`/`client_id` and labels the button `name`.

### Passkeys (on whenever the web app has an https domain)

WebAuthn via `go-webauthn` (`internal/auth/passkey.go`, handlers in `internal/handlers/auth_passkey.go`). The relying-party id is `WEBAUTHN_RP_ID`, else the host of `FRONTEND_URL`; the allowed origins are the CORS allowlist entries under that id. When none qualifies (an IP address, plain http off localhost) startup logs `passkeys disabled`, the `Begin…`/`Finish…` RPCs return `Unimplemented` and `GetAuthProviders.passkeys` is false (`ListPasskeys` and `DeletePasskey` keep working, so passkeys registered earlier can still be removed).

Every ceremony is `Begin…` (returns `options_json` for `navigator.credentials` and a `ceremony_id`) then `Finish…` (carries the browser's answer as JSON). The challenge lives in `webauthn_challenges` for 5 minutes and the finish call deletes the row as it reads it, so an answer cannot be replayed. Passkeys are always discoverable and user-verifying: one is the whole sign-in.

- `BeginPasskeyLogin` / `FinishPasskeyLogin` (public) — no email; the passkey's user handle (the 16 bytes of `users.id`) names the account. Every failure past request validation is `Unauthenticated` "passkey sign-in failed" and counts toward the per-IP lockout. A sign count that goes backwards is refused.
- `BeginPasskeySignup` / `FinishPasskeySignup` (public) — `{email, name}` creates an account with no password. Domain allowlist applies; a registered email is `AlreadyExists`, as in `EmailRegister`. The user row is inserted only once the passkey verifies.
- `BeginPasskeyRegistration` / `FinishPasskeyRegistration` (authenticated) — add a passkey to the signed-in account, at most 10; existing ones are sent as `excludeCredentials`.
- `ListPasskeys` / `DeletePasskey` (authenticated) — deleting the last passkey is `FailedPrecondition` unless the account has a password, or a Google identity on a server with Google enabled, since there is no email recovery. A configured OIDC provider does not count: nothing records whether it would assert that account's email.

`webauthn_credentials.credential` is the library's credential record as JSON (public key, flags, sign count). Extension outputs the server did not ask for are ignored rather than rejected, because password managers volunteer them. Native apps have no passkey UI yet: the client only offers it where `window.PublicKeyCredential` exists.

### Google OAuth (optional)

- `AuthService/GoogleLogin` — native code-for-token exchange (PKCE). Returns `Unimplemented` when `GOOGLE_CLIENT_ID`/`GOOGLE_CLIENT_SECRET` unset.
- `AuthService/OIDCLogin` — generic OIDC. Client runs authorization-code + PKCE against the configured issuer, hands the code here; backend exchanges + verifies the ID token (`internal/auth/oidc.go`, go-oidc discovery + signature + issuer/audience check), then finds-or-creates the user by email (`UpsertUserByEmail`) and issues toqui tokens. Identity is the email, so a matching login links to a pre-existing email+password or Google account — for that reason the ID token **must** assert `email_verified:true` by default (rejected otherwise; `OIDC_ALLOW_UNVERIFIED_EMAIL` relaxes it). Domain allowlist applies. `Unimplemented` when OIDC unset.
- `GET /auth/google/login` / `GET /auth/google/callback` — web redirect flow; both return 501 when Google OAuth is not configured. Callback sets the `toqui_oauth_result` cookie (base64url-encoded — Go strips `"` from cookie values per RFC 6265) and redirects to the frontend `/auth/callback`. A welcome email is sent on first OAuth signup when Resend is configured.

### Shared cookie/HTTP routes

- `POST /auth/exchange` — reads OAuth cookie, returns `{user, expires_at}`, sets `toqui_access`/`toqui_refresh` HttpOnly cookies
- `POST /auth/refresh` — cookie-based rotation (JTI/family), sets new cookies
- `AuthService/RefreshToken` — native-app variant
- `POST /auth/logout` — revokes the refresh token's family, clears cookies, 204

**Auth cookies** (`internal/auth/cookies.go`): `toqui_access` (HttpOnly, Secure, SameSite=Lax, Path=/, 1h) and `toqui_refresh` (Path=/auth, 30 days). **Self-host caveat**: when `TARGET_ENV != local`, `main.go` hard-codes the cookie domain to `.toqui.travel` (`auth.SetAuthCookieDomain`) — a hosted-era leftover that breaks cookie auth on other domains; native Bearer flow is unaffected.

`users.facebook_id` remains in the schema as immutable migration history but is unused.

## HTTP Routes (outside ConnectRPC)

### Health
- `GET /livez` — liveness (always 200)
- `GET /readyz`, `GET /ready` — readiness (DB ping, 503 until reachable)
- `GET /healthz` — health with DB ping
- `GET /health` — detailed component statuses + uptime

### Auth
- `GET /auth/google/login`, `GET /auth/google/callback` (501 without Google env), `POST /auth/exchange`, `POST /auth/refresh`, `POST /auth/logout`

### Public (no auth)
- `GET /api/guides`, `GET /api/guides/{slug}` — destination guides
- `GET /api/destinations/search` — destination autocomplete
- `GET /shared/{token}` — public shared-trip view; 404 once the owner stops sharing, and `no-store` so that no proxy's copy outlives that. It answers with what the shared page reads (`lib/sharedTrip.ts`) and nothing else: the trip's `title`, `description`, `destination_country`, `start_date` and `end_date`, and each plan item's `title`, `type` and `description` by `day_number`, with `local_start_time` and `local_end_time` for a planned item; a booked item's time is left out. No bookings, status, budget or ids; a field is added only when the page starts showing it (`TestSharedView_SendsOnlyWhatThePageReads` pins the list). The item of a transfer booking, or one of type `transfer`, is sent as "Transfer" with no description (`redactTransfers`), as a pickup or drop-off can be a home address. Every text it sends passes through `confirmationRedactor` (`shared_redact.go`) first, which blanks the confirmation codes of the trip's bookings (four letters and digits or more, in any case, with or without spaces and dashes) and drops the booking import's "(confirmation: …" note. It is a text search with stated limits (see the file), not a guarantee about free text
- `GET /.well-known/apple-app-site-association`, `GET /.well-known/assetlinks.json` — deep linking

### Authenticated REST
- `POST /api/feedback` — user feedback
- `GET|PUT /api/preferences` — user preferences (fed into chat context)
- `GET /api/search/itinerary`, `GET /api/search/bookings` — cross-trip search. Itinerary search covers every trip the asker can read, their own and those shared with them, and a hit is the item as `GetItinerary` shows it (`itinerarySearchHit`: ids, day, order, type, title, description, times, timezone, cost), not the row: no linked booking, no raw metadata; booking search covers the asker's own bookings only
- `GET /api/export/{...}` — GDPR data export download
- `GET /api/trips/share?trip_id=`, `POST /api/trips/share`, `POST /api/trips/unshare` — trip sharing, for the trip's owner only (anyone else gets 404, as for a trip that does not exist). GET answers `{shared, share_token}`; POST share makes the link, or returns the one the trip already has, so asking twice never breaks a link in use (and then changes nothing: no `updated_at` bump, no audit event); POST unshare clears the token (on a trip with none it likewise changes nothing and still answers 200), and sharing again makes a new one
- `POST /api/trips/accept-invite`, `POST /api/trips/{id}/invite`, `GET /api/trips/{id}/collaborators`, `DELETE /api/trips/{id}/collaborators/{email}` — collaboration (invite emails via Resend when configured). Invite and remove are the owner's, the list is for the owner and editors; refusals follow Trip Access (404 to someone who cannot see the trip, 403 to a member). Remove takes the invited email, URL-encoded, in any letter case, which also covers an invite not yet accepted (`normalizeInviteEmail` folds it the way the invite did before storing it); it answers 204 when it removed someone and 404 `collaborator not found` when the address matched nobody. Removing someone takes their bookings off the trip, and both removing and accepting set the trip's dates again, in the same transaction (see "Bookings on the Plan"); either answers 503 if it is not done in 3 seconds, as when the trip's lock is held elsewhere, and is then to be tried again; if the 3 seconds ran out in the commit itself it may have been done, and trying again then answers 404 (no such collaborator) or 409 (already accepted). A user id or collaborator row id in that place matches nobody
- `GET /api/trips/{id}/export/pdf` — itinerary export, for anyone who can read the trip. It carries the plan as `GetItinerary` shows it and every member's bookings
- `GET /api/trips/{id}/export/ical` — the trip as an iCalendar file, for anyone who can read the trip (`export_ical.go`): one VEVENT per itinerary item, plus one per booking on the trip that no exported item stands for. The rules:
  - **Only what has a date of its own is exported.** A start time gives a timed event (instants in UTC); a day number on a trip with a start date gives an all-day event on that day (`VALUE=DATE`, ending the next day), or a timed one where the planned item has a time. That time is read in the trip's zone (`trips.timezone`) and written as an instant; a trip with no known zone gets floating times (`20271018T150000`, no `Z` and no `TZID`), which a calendar shows at that clock time in whatever zone it is read. A trip has one zone, so on a trip across zones a planned time in the other one comes out shifted. A time the clocks skip that night is read by the offset before the change. Everything else is left out: unscheduled items, bookings with no start time, and anything untimed on a trip with no start date. An item made from a booking of someone no longer on the trip is exported from the item alone: that booking is not read. Nothing is put on the day of the export or, for want of a day, on the trip's first day
  - **A booking is exported itself, if it has a start time, when no exported item stands for it** (`standsForBooking`). A booking's own event is its first journey. For a booking with one journey, or whose legs do not split into journeys, any exported item made from it stands for it, so an item whose time was changed is never joined by a second copy. For a flight booking with a later journey, only an item that falls before that journey departs does: a timed item by its start (against the departure's instant, or, when the leg has no zone, by its date in the booking's zone, or UTC if it has none, against the date on the ticket), an all-day item by its date against the date on the ticket. A timed item that starts no later than the booking's own start always does: the booking's event, which starts then, would be the same journey twice. So a round trip whose outbound item is unscheduled is exported as the booking's event beside the return's item, and one whose return item is unscheduled as the outbound's item alone: nothing stands for a return that has no dated item
  - **A timed event ends at its real end or has none.** For anything but a flight the end is the item's own end time (for a booking event, the booking's), unless that is not after the start. When no end is known the event has `DTSTART` and no `DTEND`, which RFC 5545 reads as ending when it starts; no length is invented, for any type
  - **A flight's end is decided in one place, `booking.FlightEnd`**, for an item typed `flight` (in any case) or made from a flight booking, and for a flight booking's own event. It is the end stored with the item or booking, or else the arrival of the journey that departs at the event's start, read from the booking's legs, so that a round trip's outbound and return each end at their own arrival. Neither is believed more than 48 hours after the start (`maxFlight`: the longest itineraries with their connections fit under two days, and anything longer is a return that was not split off or a wrong year); nor when the legs are listed out of order; nor when the journey lands at the airport it left, since `FlightJourneys` reads a return within 24 hours of landing as a connection. A stored end is also not believed when another journey of the booking departs after the event's start and at or before that end, or when a later journey's departure has no instant to compare: a round trip's stored end is its last arrival home. When the event's start matches no journey, every journey counts as another, and the legs give no arrival
  - **Airports are compared by code only where the text sets one apart** (`sameAirport`, `booking/airports.go`): each text is reduced to a key, the code it sets apart or else the whole text, trimmed and upper-cased, and equal non-blank keys are one airport (`Ottawa (YOW)`, `YOW - Ottawa`, `YOW` and `yow`). A code is set apart as three capitals that are the one code in brackets, or set off from the name by a dash with a space on each side (`Ottawa – YOW`); brackets win over a dash, and a code at both ends of a dash is not read. Nothing else is read as a code: a lone word of three capitals is as often a country or an airline (`Toronto, CAN`, `KLM Amsterdam`). `places.airportCode`, which the map lookup uses, reads such a word as a code and is not used here
  - **A leg's arrival becomes an instant by the rule a start time follows** (`parseBookingTime`): an offset or `Z` on the stored time is taken as written (`dropOffSeasonOffsets` has been over it at the import), and only a time without one is read in a zone. That zone is the leg's `arrival_timezone` if the stored details have one (the parser is asked for it since 2026-12, so older bookings mostly lack it), or else the zone another leg of the same booking departs that airport in, when those legs agree
  - **Which flights have an end today**: (1) one whose item or booking has a stored end, which the import stores for a flight when the arrival has an offset or a zone to read it in (`timesFromLegs`); (2) a journey whose last arrival airport another leg of the booking departs from, which in practice is each way of a round trip; (3) a journey whose last arrival time is written with an offset; (4) a journey whose last leg carries `arrival_timezone`. **Which do not**: one whose mail gave no arrival time or whose arrival zone is not known, a one-way flight or one with connections imported before the parser was asked for that zone (importing its confirmation again gives it one), and out and back within a day. They are exported with a start and no end
  - **Limits**, all of which fail to an event with no end unless noted: an itinerary that really takes more than 48 hours; a real itinerary whose first arrival is unreadable and whose legs cross the date line, which reads as out of order; an item moved to before its flight's departure, whose start then matches no journey and whose stored end has that departure inside it; an item moved at all when its flight's first leg has neither zone nor offset, since that departure has no instant and counts as leaving; an end typed onto an outbound whose return leg has no zone, for the same reason. Not caught: out and back within a day that returns to a different airport (JFK out, LGA back), or with home spelled two ways the comparison does not join (`Charlottetown YYG` out, `YYG` back), cannot be told from a connection, so a stored end or an arrival with an offset is taken as the first flight's; three capitals in brackets or beside a dash that are a country and not an airport (`Toronto (CAN)` out, `Vancouver (CAN)` back) join two airports, so an open jaw's return can have its arrival read in the wrong zone; a leg zone given as a fixed-offset name such as `EST`, which `LoadZone` accepts, puts a summer arrival an hour off; a local arrival the parser marked `Z` is read as UTC, as a start would be
  - **Which journey an item belongs to is told only by where it falls**, so on a booking with a later journey two moves go wrong. An item of the first journey moved later than the booking's start and to or past the next journey's departure (for an all-day item, or when that departure has no instant, onto or after the date on its ticket) no longer stands for the booking, and the file has the item and the booking's event both; with no zone on the booking that date is UTC's, so an evening departure in the Americas moved later than the booking's start can already count as the next day. An item of the later journey moved to before it does stand for the booking, so if the first journey's own item is left out, the first journey has no event
  - **Every event has a SUMMARY.** An untitled item takes its booking's title, then its provider, then its type (`Car rental`); an untitled booking its provider, then its type. With none of those (the catch-all types `other` and `booking` name nothing) it is left out
  - Every event has a `DTSTAMP` (the time of the export) and a `UID` made from the item's or booking's id, the same on every export. A booking's event and its item's event have different UIDs, so a calendar that imported the booking's event keeps it when a later export has the item's instead
  - Confirmation codes are in the file: in the description of an item made from a booking, and in a booking event's `DESCRIPTION`. The item's description is the plan's own text, so it can hold the code of a booking whose person has left
  - The app's Export Calendar button downloads this route (`lib/export/calendar-export.ts`) and reads the body as text, so long lines are folded between characters, never inside one (`writeICSLine`)
- `GET /api/trips/{id}/bundle` — offline companion bundle (trip + itinerary + every member's bookings + the asker's recent chat + matching guides; `If-Modified-Since`/304 + `bundle_version`; `no-store`, since one address answers each person differently)

### Debug (local only)
- `GET /debug/pprof/*` — disabled outside `TARGET_ENV=local`

### Webhooks
- `POST /webhooks/resend/inbound` — Resend `email.received` events for booking import (`internal/emailimport`); registered only when `RESEND_API_KEY`+`RESEND_WEBHOOK_SECRET` are set. Svix-signed; answers 202 and imports in the background.

The waitlist, referral, usage, checkout, subscription and admin routes no longer exist.

### Destination Guides Generator (`cmd/genguides`)

Dev-machine CLI that regenerates the curated destination guide set from the persona system. `GuidesHandler` embeds `internal/handlers/guides_data.gen.json` via `//go:embed` and serves it; the hand-written `staticGuides()` survives as a fallback when the embed is missing/malformed (logs `guides loaded source=static` vs `source=generated`). Guide prompts (`internal/persona/guideprompt.go`) enforce: no specific business names, no visa/health/safety claims, neighborhoods and categories only. Run `make genguides` with `ANTHROPIC_API_KEY` or `GEMINI_API_KEY` set; never runs in CI. CTAText/CTAURL are derived at load time from the destination, persona, and `FRONTEND_URL`.

## Security Hardening

### Middleware Chain

```
Request → [otelhttp*] → recovery → requestID → requestLogging → securityHeaders → CORS → cookieAuth → ipRateLimit → telemetry → CSRF → mux
```

\* `otelhttp` wraps the outside only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set.

A middleware that wraps the `http.ResponseWriter` must give its wrapper an `Unwrap() http.ResponseWriter` method. The chat stream's write deadline is set through `http.ResponseController`, which reaches the connection only through `Unwrap`; without it the stream is cut at the server's `WriteTimeout`.

- **Recovery**: panic recovery with structured error logging
- **Request ID**: unique request IDs, `X-Request-ID` response header
- **Request logging**: method, path, status, duration via slog (skips health probes). The path is `telemetry.RecordedPath`, which writes `/shared/:token` for a share link: the token is the link's whole secret. It tests the cleaned path, because the mux redirects `//shared/x` and `/a/../shared/x` to the link. Every other line that names a request's path uses it too (panic recovery, the IP and auth limiters, CSRF refusals), as does the metrics' `http.route` label, and otelhttp does not trace those requests (`telemetry.Traced`), since a span records the path. Never log `r.URL.Path` itself, and a new route that carries a secret in its path is added to `RecordedPath`
- **Security headers**: `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`, `Permissions-Policy`, `Content-Security-Policy: default-src 'none'`, HSTS on HTTPS
- **CORS**: strict allowlist (`CORS_ALLOWED_ORIGINS`, falling back to `FRONTEND_URL`), echoes matched origin with `Access-Control-Allow-Credentials: true`
- **Cookie auth**: bridges `toqui_access` cookie → `Authorization: Bearer`; passthrough if the header is already present
- **IP rate limit**: 120 req/min sustained, burst 20, all routes; runs after cookieAuth so authenticated requests can be keyed by identity instead of spoofable `X-Forwarded-For`
- **CSRF**: Origin/Referer validation on POST/PUT/DELETE/PATCH against the CORS allowlist; rejections logged via slog. The `/webhooks/` prefix is exempt; its one route, `/webhooks/resend/inbound`, checks a Svix signature instead. Non-browser clients (no Origin/Referer) pass through.
- **Request body limits**: REST POST handlers use `http.MaxBytesReader` (1MB)

### JWT Token Types

- **Access tokens**: no `type` claim, 1-hour expiry.
- **Refresh tokens**: `type: "refresh"` claim, 30-day expiry, only accepted by `ValidateRefreshToken()`.
- `ValidateToken()` explicitly rejects `type == "refresh"` to prevent token-type confusion.
- Non-local environments fail startup if `JWT_SECRET` is the dev default.

### Refresh Token Rotation

DB-backed with JTI and family tracking (`refresh_tokens` table):

1. **Login** creates a new token family; JTI + family stored.
2. **Refresh** validates JTI, revokes the used token and stamps `rotated_at`, issues a new one in the same family. The RPC and `POST /auth/refresh` share `rotateRefreshToken` (`internal/handlers/refresh_rotation.go`).
3. **Reuse window**: a token rotated less than `refreshReuseWindow` (30 s) ago and presented again gets the family's live token again (same JTI, signed again), audited as `auth.token_reuse_in_window`. A page reloaded mid-refresh never stores the answer, and two tabs can refresh at once. Using the window does not extend it. A token two rotations old is answered too while it is inside its own window: without Web Locks a tab's request can be overtaken by two renewals of another's. **At most one token of a family is ever live**: a second one would let a thief and the owner each renew their own unnoticed. Do not end the live token and issue another instead: a tab may store the ended one last, and its next refresh would revoke the family.
4. **Reuse detection**: presenting any other revoked token revokes the entire family (breach response).
5. **Only rotation opens a window.** Ending a token any other way must leave `rotated_at` NULL and close its siblings' windows, so use `RevokeRefreshTokenFamily`, which does both, never a single-token revoke. `POST /auth/logout` revokes the family. Tokens revoked before migration `20261224120000` have no `rotated_at` and no window.
6. **Locking**: whatever adds to or revokes a family takes `LockRefreshTokenFamily` first, then the row lock, so a revoked family cannot gain a live token. `RevokeRefreshTokenFamily` does not take it for you.
7. **Which errors end a session**: only a refused token is `Unauthenticated` (`errRefreshRefused`), because the app signs the person out on it; a database fault is `Internal`.
8. **Cleanup**: hourly lifecycle job runs `DeleteExpiredRefreshTokens` and `DeleteExpiredWebauthnChallenges`.

### Auth Lockout

Per-IP failure tracking via `AuthLimiter` (`internal/ratelimit/`): 5 failed attempts within 15 minutes → IP blocked 15 minutes. Applied to `EmailLogin`/`EmailRegister`, the public passkey RPCs (only `FinishPasskeyLogin` records failures), `POST /auth/exchange`, and refresh. Success clears the counter.

### Audit Logging

Structured events via `internal/audit/` (slog to stdout). Events actually emitted:

- `auth.login`, `auth.login_denied.domain`, `auth.token_refresh`, `auth.token_refresh_denied`, `auth.token_reuse_detected`, `auth.token_reuse_in_window`, `auth.logout`, `auth.account_delete`, `auth.data_export`, `auth.passkey_login_denied`, `auth.passkey_add`, `auth.passkey_remove`
- `trip.share`, `trip.unshare`, `trip.invite`, `trip.invite_accept`, `trip.collaborator_remove`
- `booking.merge` — booking mutated via the dedup/merge path (attrs: `via` = confirmation_code | fuzzy_match | race_recovery)

`audit.go` still defines constants for dead events (payment.\*, admin.\*, referral.\*, capacity/under-age denials, webhook auth, csrf) that nothing emits anymore — prune them when convenient.

### Security Checklist for New Handlers

1. **Ownership checks**: verify `userID` from auth context before returning or mutating data. For anything keyed on a trip, call `trip.Service.Authorize` with the role the action needs and pass its error to `mapTripErr` or `writeTripErr` (see Trip Access)
2. **Body limits**: REST POST handlers use `http.MaxBytesReader`
3. **Domain allowlist**: new signup paths must check the `ALLOWED_EMAIL_DOMAINS` gate
4. **Token type**: `ValidateToken()` for access, `ValidateRefreshToken()` for refresh
5. **CSRF exempt**: new webhook-style endpoints need their prefix in the exempt list in `main.go` and their own signature scheme
6. **Audit logging**: security-relevant events (auth, data access, sharing) must use `audit.Log()`

## Data Lifecycle

Background jobs (`internal/lifecycle/jobs.go`, started from `main.go`, stopped on graceful shutdown):

- **Hourly**: delete expired refresh tokens and passkey challenges + purge chat sessions past `expire_at` (messages cascade). Both also run once at startup.
- **Daily** (random 0–60 min offset to avoid thundering herd): archive trips past `archive_after`, purging their chat first.
- **Hourly**: retry failed account deletions.

Policies:

- **Location data**: ephemeral in-memory cache (30 min TTL), never persisted.
- **Chat retention**: completing a trip stamps `expire_at = now + CHAT_RETENTION_DAYS` (default 90; 0 disables retention) trip-wide — collaborator sessions included (`SetChatTTLAsync`). The hourly retention pass then (1) stamps any unstamped sessions of completed/archived trips (safety net for post-completion chats), (2) purges expired sessions, (3) drops `_lobby` sessions idle past the window.
- **Trip archival**: the trip handler calls `CompleteTrip` on completion (stamps `completed_at` + `archive_after = now + 90 days`, idempotent); the daily job marks eligible trips archived. Archival does not touch chat — retention owns that.
- **User deletion** (GDPR Art. 17): `DeleteAccount` RPC → async purge with retry job; Postgres CASCADE covers trips, itinerary, bookings, chat.
- **Data export** (GDPR Art. 20): `ExportData` RPC → archive in GCS (`GCS_EXPORT_BUCKET`) or local dir, downloadable via `GET /api/export/` with a 7-day expiry.
