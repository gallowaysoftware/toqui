# Toqui

AI-powered travel companion. React Native (Expo) cross-platform app targeting web, iOS, and Android from a single codebase. Uses ConnectRPC, TypeScript, and Expo Router.

## Core Principles

### User Privacy — Non-Negotiable

Toqui exists to help travelers, not to exploit them. These rules are absolute and override any business or feature consideration:

**Data Collection:**
- Collect only what's needed to deliver the feature. If in doubt, don't collect it.
- Travel data is inherently sensitive — destinations can reveal religion, health conditions, sexuality, and political activity. Treat ALL travel data as potentially sensitive under GDPR Article 9.
- Never log, track, or store destination names, chat content, specific travel dates, hotel/flight names, or booking details in analytics. Track counts and categories, never content.
- Pseudonymize user IDs in any analytics or logging pipeline.

**Compliance:**
- Comply with EU GDPR as the baseline for ALL users, regardless of their location. Do not maintain separate privacy standards by region.
- Comply with Canadian PIPEDA. As a Canadian company, PIPEDA applies to all commercial activities.
- Apple App Tracking Transparency: use only first-party analytics. Never track users across apps or websites.
- Cookie-less analytics only. No tracking cookies, no fingerprinting, no IDFA/GAID collection.

**Monetization Ethics:**
- Affiliate revenue is acceptable and must be transparently disclosed (see toqui.travel/affiliate-disclosure).
- Never bias AI recommendations for revenue. The AI recommends what's best for the traveler, not what pays us the most.
- Never sell, share, or broker user data to third parties. Period.
- Never serve display advertising that tracks users.
- Sponsored/promoted placements, if ever introduced, must be clearly labeled and must not degrade recommendation quality.

**Analytics:**
- Session replay must mask all text inputs, chat content, and itinerary details.
- Analytics events track behavior patterns (user created a trip), never content (user planned a trip to Mecca).
- Self-hosted or EU-hosted analytics only. Google Analytics is explicitly prohibited (ruled non-compliant by multiple EU DPAs).
- Users must be informed about analytics in the privacy policy with a clear opt-out mechanism for EU users.

**Data Lifecycle:**
- GDPR Article 17 (right to deletion) and Article 20 (data portability) are implemented and must remain functional.
- Trip data is archived after 90 days of completion and eventually purged.
- Account deletion must be complete — no shadow profiles, no retained analytics, no "soft delete" that keeps data.

These principles are not aspirational. They are engineering requirements. Code that violates them must not be merged.

## Project Structure

Monorepo with two top-level apps:

- **`/` (Expo React Native app)** — web + iOS + Android frontend. Most of this CLAUDE.md.
- **`/backend/` (Go API)** — ConnectRPC service. See [`backend/CLAUDE.md`](backend/CLAUDE.md) for backend-specific architecture and dev commands.

The third repo in the project, **toqui-site**, is the transition page at `toqui.travel` (separate Astro site, separate Cloudflare Pages deploy).

### Directory Layout

```
app/                          Expo Router pages (file-based routing)
  (tabs)/                     Tab navigator (Trips, Companion, Settings)
    _layout.tsx               Tab bar configuration
    index.tsx                 Trips list (home screen)
    companion.tsx             Travel companion chat
    settings.tsx              User settings
  trips/
    new.tsx                   New trip: one form (name, optional dates, notes) that opens the trip's chat; a template is made into a trip on arrival
    invite.tsx                Accept an invitation to a trip
    [tripId]/
      _layout.tsx             Trip detail stack navigator
      index.tsx               Trip page: header, route, then the plan, bookings or map by tab; side cards from 1200px; Share for the owner
      chat.tsx                AI chat for trip planning
      bookings.tsx            A trip's bookings: add one from its confirmation or pictures of it, open or delete one
      booking/[bookingId].tsx One booking: its times, code, address and details, its email; correct or delete it
      members.tsx             People on the trip: the list (owner and editors only), and for the owner inviting and removing
      settings.tsx            Trip settings: details, the public link and deletion for the owner, a link to the people; read-only for others
  auth/
    callback.tsx              Google OAuth callback handler
    email-login.tsx           Sign-in screen: passkey, or email + password
    email-register.tsx        Registration screen: passkey-only account, or email + password
  shared/[token].tsx          Public view of a shared trip: its dates and plan day by day, read-only, no app navigation
  onboarding.tsx              Onboarding flow
  privacy.tsx                 Privacy policy
  terms.tsx                   Terms of service
  _layout.tsx                 Root layout (providers)
components/                   Shared UI components
  DatePicker.tsx              Date picker component
  ErrorBoundary.tsx           React error boundary with console logging
  LocationPermission.tsx      Location permission request flow
  OfflineBanner.tsx           Network status banner (offline/reconnecting)
  auth/
    AIDisclaimerGate.tsx      One-time AI disclaimer acknowledgement modal
    AuthShell.tsx             Frame of the sign-in, create-account, first-run and server-setup screens (dark name panel beside the form on wide screens), plus its error box, divider and switch line
    SessionReturn.tsx         Takes a signed-out person from a page that needs a sign-in to `/`, and back afterwards
    OIDCSignInButton.tsx      "Sign in with {provider}" SSO button (mounted only when OIDC enabled)
  bookings/
    BookingEditForm.tsx       Corrects a booking; sends only what was changed, as later mails leave that alone
    bookingKind.ts            The name and icon for a kind of booking
    AddBookingForm.tsx        Paste a confirmation, or add pictures of one, for the server to read; says what was added, merged, left as it was or clashes
  chat/
    ChatInput.tsx             Message input with send button and typing state
    FollowUpSuggestions.tsx   AI-generated follow-up question chips
    MessageBubble.tsx         One message: the traveller's in a bubble, the assistant's as text on the page
    PersonaIntroCard.tsx      Persona introduction card on switch
    SharePromptCard.tsx       Prompt to share trip with collaborators
    SuggestionChips.tsx       Quick suggestion chips in chat
    TypingIndicator.tsx       Dots while the assistant works, with what it is doing in plain words
    scrollToLatest.ts         Brings the newest message into view, by the scroll view's measure and not the list's estimate
  collaborators/
    InviteForm.tsx            Invite someone by email as editor or viewer; shows the link to pass on when no email went out
    MemberAvatar.tsx          Initials on a colour picked from the email
  feedback/
    FeedbackModal.tsx         User feedback submission modal
  itinerary/
    ItineraryTimeline.tsx     Day-by-day itinerary timeline component
    itemIcon.ts               The icon for an itinerary item's free-text type
  map/
    ItineraryMap.tsx          The plan's located items on a map; picks the renderer by platform and loads it lazily
    ItineraryMapNative.native.tsx  iOS and Android renderer (MapLibre)
    ItineraryMapNative.web.tsx     Web renderer (Leaflet over OpenStreetMap tiles)
  settings/
    PasskeysSection.tsx       Settings card: the account's passkeys, add and remove (nothing when the server has passkeys off)
    SettingsSection.tsx       One card of the settings screen (heading, description, controls), and its link row
    ThemePicker.tsx           Light, dark or system, as a radio group
  share/
    ShareNudgeBanner.tsx      Contextual nudge to share trip
  shell/
    HeaderBack.tsx            Back button for a stack header that still has somewhere to go when the screen was opened by its address
    SideRail.tsx              Navigation rail shown in place of the bottom tabs on wide screens
  trips/
    AskCard.tsx               Trip page, beside the plan: questions worth asking next and the way into the chat
    BookingList.tsx           A trip's bookings in the order they happen: kind, day, time and confirmation code; a row can open its booking and have a control
    DayTimeline.tsx           Trip page and shared page: the plan day by day, with one slot per run of open days
    NextTripCard.tsx          Trips home: the trip under way or next up, with route, bookings and open days
    RouteCard.tsx             Trip page: the stops in a row, with nights at each and the flight between
    RouteArt.tsx              The route drawn as hops between stops (wide screens)
    RouteStrip.tsx            A trip's airports in order: YYG → MEX → CUN
    StartTripCard.tsx         "Where to next?": one line that opens the new-trip form filled in
    TemplateBrowser.tsx       Browse and select trip templates
    TripCard.tsx              Trips home: one of the other trips
    TripSharingSection.tsx    Trip settings, owner only: whether the trip has a public link, the link, and making or stopping it after a confirmation
    tripDatesLabel.ts         A trip's dates as one line, for both cards
  ui/
    BrandMark.tsx             The mark and the name, as the rail and the signed-out screens show them
    Button.tsx                The app's button: primary (accent), inverse (ink), outline, or danger (what cannot be undone)
    Chip.tsx                  A one-tap suggestion: quieter than a button, several to a row
    ChoiceGroup.tsx           One of a few options, as a radio group (theme, invite role)
    Field.tsx                 A labelled text input; the label is the input's accessible name
    IconButton.tsx            A 44px icon-only button; its label is what a screen reader says
    Eyebrow.tsx               Small mono capitals above a title
    MaybeLink.tsx             A row that opens something, or a plain one without `onOpen`
    Notice.tsx                The outcome of an action (success, error, warning); its message is a live region
    Pill.tsx                  Status label
    SectionTabs.tsx           Tabs that swap what one part of a screen shows
    Text.tsx                  Text and TextInput that resolve a font weight to the right font file
  TimeField.tsx               A time of day: the browser's own control on the web, typed on a phone
  weather/
    WeatherCard.tsx           Current weather for trip destination (Open-Meteo)
lib/                          Shared utilities
  auth.tsx                    Auth provider (SecureStore/localStorage + Bearer tokens)
  transport.tsx               ConnectRPC transport with Bearer auth interceptor
  i18n.tsx                    i18next configuration
  theme.tsx                   Light/dark/system theme with ThemeColors interface
  design.ts                   Font families, spacing, radii, the wide-screen breakpoint, content width and reading width
  fonts.ts                    useAppFonts() — loads the three typefaces; holds first paint on native only
  tripDates.ts                Trip calendar dates: length, phase (ahead, under way, past), ordering, display
  pictures.ts                 Pictures of a ticket to send: picked, pasted or dropped. Only the web makes them smaller, which also takes out where they were taken
  bookingFacts.ts             What a booking's page says of it: its times' names, its flights, its details by kind
  money.ts                    Prices as stored (whole yen, cents of the rest), shown and read back as typed
  itineraryTime.ts            itemClock() and formatItemTime() — when an item is: a planned one's clock times as given, a booked one's start on the clock of its place
  tripDays.ts                 tripDays() and dayBlocks() — every day of a trip, planned or not, and runs of open days
  sharedTrip.ts               The public answer for a shared trip, fetched and turned into the trip page's shapes
  tripRoute.ts                routeStops() and routeTimeline() — the airports a trip's flights stop at, connections left out, with times and nights
  tripStats.ts                tripStats() — confirmed bookings, open days and head count for a trip
  google-auth.ts              useGoogleAuth() hook — expo-auth-session PKCE wrapper
  oidc-auth.ts                useOIDCAuth() hook — generic OIDC/SSO (Authelia et al.) via issuer discovery
  passkeys.ts                 Browser half of the WebAuthn ceremonies (web only)
  authFetch.ts                Bearer-auth fetch wrapper for REST endpoints (checkout, referral)
  toolNames.ts                toolLetters() — a tool's name by its letters alone, since the server passes on the model's spelling
  chatSession.ts              The stored id of each chat session, kept per person and trip so a remount resumes it
  sessionReturn.ts            The page to go to after signing in; also the list of pages that need a sign-in
  config.ts                   Runtime config (EXPO_PUBLIC_* env vars)
  hooks/
    useTrips.ts               Trip CRUD via ConnectRPC TripService
    useChat.ts                SSE streaming chat — tool activity, persona switches
    useBookings.ts            Booking CRUD via ConnectRPC BookingService
    useItinerary.ts           Itinerary fetch via ConnectRPC TripService
    useFeedback.ts            Submit user feedback via REST
    useDestinationGuide.ts    Fetch destination guides via REST
    useLocation.ts            Device location permission + tracking
    useWeather.ts             Current weather for trip destination (Open-Meteo)
    useCollaborators.ts       Trip collaborator management
    useTripSharing.ts         A trip's public link: read it, make it, stop it; useShareTrip() is what every Share button calls
    useCalendarExport.ts      The trip page's Export Calendar action: start it, whether it is under way, why no file was saved
    useOnboarding.ts          Onboarding flow state
    useNetworkStatus.ts       Online/offline detection, reconnection handling
    useIsWide.ts              True from the wide breakpoint up, or from a breakpoint given
    useShowRail.ts            Whether the side rail, not the bottom tabs, is the navigation
    useAuthProviders.ts       Fetch server's enabled auth providers (email+password always; passkeys, Google and OIDC/SSO as configured)
  data/
    tripTemplates.ts          Trip template data for onboarding
  offline/
    offlineStorage.ts         Saved trip copies: AsyncStorage on the phone, localStorage on web; clear() removes them all
    useOfflineSync.ts         Fetches a trip's bundle while online and saves it with who saved it, in one write
    useOfflineTrip.ts         A trip's saved copy for the person signed in (none if someone else saved it), and whether the device is offline
    savedTrip.ts              readSavedTrip(): the one reader of a saved copy. Turns the server's bundle (snake_case) into the app's trip, plan, bookings and messages, and reads another person's copy as none
    savedBookings.ts          The bookings part of that reader (kind as a word, details as JSON, no price)
  export/
    pdf-export.ts             HTML itinerary → PDF (expo-print native, window.print web)
    calendar-export.ts        Downloads the server's ICS export, and whether a plan has anything dated to export
    account-export.ts         Downloads the account's data export (GET /api/export/, refreshing the sign-in once on a 401)
    saveTextFile.ts           Hands a text file to the user: blob download on web, cache file + share sheet in the apps
src/gen/                      Generated protobuf TypeScript bindings (committed)
  toqui/v1/                   Service + message types
  buf/validate/               Validation types
messages/                     i18n translation files
  en.json                     English translations
assets/                       App icons and splash screen
docs/
  strategy/                   Product strategy and planning docs
fastlane/                     iOS build automation (Fastlane config)
metro.config.js               Metro bundler config (custom resolvers, patches)
patches/                      patch-package patches (Xcode 16.4 compat, etc.)
plugins/                      Expo config plugins (custom native module tweaks)
tests/                        Test utilities and shared test helpers
store-metadata.md             App Store / Play Store listing metadata
IOS_SUBMISSION_GUIDE.md       Step-by-step iOS App Store submission guide
```

## Development

```bash
pnpm install              # Install dependencies
pnpm start                # Expo dev server (all platforms)
pnpm web                  # Web only
pnpm ios                  # iOS simulator
pnpm android              # Android emulator
pnpm build:web            # Production web bundle
pnpm build:ios            # Production iOS bundle
pnpm build:android        # Production Android bundle
pnpm build:ios:dev        # EAS Build iOS (development profile)
pnpm build:ios:preview    # EAS Build iOS (preview profile)
pnpm build:ios:prod       # EAS Build iOS (production profile)
pnpm build:android:dev    # EAS Build Android (development profile)
pnpm build:android:preview # EAS Build Android (preview profile)
pnpm build:android:prod   # EAS Build Android (production profile)
pnpm submit:ios           # EAS Submit iOS
pnpm submit:android       # EAS Submit Android
pnpm typecheck            # TypeScript type checking
pnpm generate             # Regenerate proto bindings from ./backend/proto
pnpm lint                 # ESLint (typescript-eslint type-checked)
pnpm test                 # Unit tests (Vitest)
```

### Local Backend

The app connects to the backend API via `EXPO_PUBLIC_API_URL` (default: `http://localhost:8090`).

To run the backend locally (from the repo root):
```bash
cd backend
docker compose up -d postgres   # Start Postgres
make migrate-up                 # Run migrations
CORS_ALLOWED_ORIGINS="http://localhost:3000,http://localhost:8081" make run
```

## Environment Variables

| Variable | Description |
|----------|-------------|
| `EXPO_PUBLIC_API_URL` | Backend API URL (default: `http://localhost:8090`). The web container also puts its origin in the CSP `connect-src`, and refuses to start unless it begins with a lowercase `http(s)://host[:port]` (hostname or IPv4; no IPv6 literal) |
| `EXPO_PUBLIC_GOOGLE_CLIENT_ID` | Google OAuth client ID for `expo-auth-session` |

In production web, a runtime `config.json` is generated by the Docker container entrypoint from environment variables, allowing config injection without rebuilding the static bundle.

## Deployment

See [DEPLOYMENT.md](DEPLOYMENT.md) at the repo root. Three patterns are documented: docker-compose on a single host, Fly.io, and Render.

### iOS / Android
`pnpm build:ios` and `pnpm build:android` produce native bundles via EAS Build. Self-hosters who want to ship to the App Store / Play Store provision their own EAS account.

## Tech Stack

| Concern | Technology |
|---------|-----------|
| Framework | Expo SDK 55, Expo Router v55 (file-based routing) |
| Language | TypeScript, React 19, React Native 0.83 |
| API | ConnectRPC (`@connectrpc/connect-web`) with Bearer token auth |
| Auth | `expo-secure-store` (native) / `localStorage` (web) for JWT tokens |
| State | React Context (auth, transport), TanStack Query |
| i18n | `i18next` + `react-i18next` |
| Icons | `lucide-react-native` |
| Proto codegen | `@bufbuild/protoc-gen-es` (platform-agnostic TypeScript) |

## Auth Flow (Bearer Token)

Toqui ships as self-hostable OSS with **email + password and passkeys as the built-in logins** and **Google OAuth plus generic OIDC/SSO as optional, env-gated extras**. Passkeys are web-only and appear when the server reports `passkeys === true` (the web app has an https domain) and the browser has WebAuthn; a passkey signs in with no email typed, and sign-up can create an account with no password. Facebook and Apple sign-in have been removed; their backend RPCs no longer exist. Operators decide whether Google is enabled by setting `GOOGLE_CLIENT_ID` + `GOOGLE_CLIENT_SECRET`, and whether OIDC/SSO (Authelia, Authentik, Keycloak, ...) is enabled by setting `OIDC_ISSUER` + `OIDC_CLIENT_ID` + `OIDC_CLIENT_SECRET`, on the backend.

The signed-out home screen (`app/(tabs)/index.tsx`) calls `useAuthProviders()` once on mount to learn which providers the server has enabled. The Google sign-in button is only rendered when `googleOauth === true`, and the OIDC/SSO button only when `oidc.enabled === true`; the email options are always shown. Google and OIDC are independent — an operator can run either, both, or neither.

**Email + password (always available):**

1. User taps "Sign in with email" or "Create account" on `app/(tabs)/index.tsx` and lands on `app/auth/email-login.tsx` or `app/auth/email-register.tsx`.
2. Screen calls `useAuth().loginWithEmail(email, password)` or `registerWithEmail(email, password, name)`.
3. AuthProvider builds an unauthenticated transport and invokes `AuthService.EmailLogin` / `EmailRegister`.
4. Backend returns `{ access_token, refresh_token, user }` in the response body.
5. Tokens are persisted to `expo-secure-store` (native) or `localStorage` (web); the user is redirected to `/(tabs)`.

The screens map ConnectRPC error codes to user-facing messages: `Unauthenticated` on login → "Invalid email or password"; `AlreadyExists` on register → "Email already registered"; `InvalidArgument` on register → "Email must be valid; password must be at least 12 characters". The backend's `bcrypt` + proto validation is the single source of truth for password rules — there is no frontend strength meter.

**Google OAuth (optional, env-gated):**

1. User authenticates via Google OAuth (`expo-auth-session`).
2. App sends the auth code to `AuthService.GoogleLogin`.
3. Backend returns `{ access_token, refresh_token, user }`.
4. Same persistence + redirect path as the email flow.

**OIDC / SSO (optional, env-gated):**

Generic OpenID Connect for self-hosters who front toqui with their own IdP (Authelia is the documented default; Authentik/Keycloak work identically). Enabled on the backend by `OIDC_ISSUER` + `OIDC_CLIENT_ID` + `OIDC_CLIENT_SECRET`.

1. `useAuthProviders()` returns `oidc { enabled, issuer, clientId, name }`; the `<OIDCSignInButton>` ("Sign in with {name}") is rendered only when `oidc.enabled` — and, being a self-contained component, it only mounts the discovery hook when SSO is on.
2. `useOIDCAuth()` (`lib/oidc-auth.ts`) runs OIDC discovery against `issuer` and an authorization-code + PKCE request with `clientId`. Web uses a full-page redirect with **no PKCE** (confidential-client backend holds the secret, and the redirect drops the in-memory verifier — same as Google); native keeps the PKCE verifier in the popup.
3. App sends the code to `AuthService.OIDCLogin` (`loginWithOIDC` in `lib/auth.tsx`; the generated client method is `oIDCLogin`). On web, `app/auth/callback.tsx` reads a `toqui_oidc_pending` sessionStorage marker to route the returning code to `OIDCLogin` rather than `GoogleLogin` (both share the `/auth/callback` URI).
4. Backend returns `{ access_token, refresh_token, user }`. Same persistence + redirect path as the other flows.

**Shared (all flows):**

- `TransportProvider` interceptor attaches `Authorization: Bearer <token>` to every ConnectRPC request.
- On 401, interceptor calls `AuthService.RefreshToken`, stores new tokens, retries. Only the server refusing the refresh token (`Unauthenticated`) ends the session; a network failure or a server fault leaves it as it was. If the server rotated the token and only its answer was lost (a reload mid-renewal), the next attempt presents a spent token, which the server still answers for 30 seconds, with the same new token. `refreshTokens()` shares one request among callers that ask at the same moment, and on web takes a Web Lock so that tabs renew one at a time and a tab that waited usually uses the token another stored; it can still read the old one, as localStorage may lag between tabs, and then the server answers it with the same new token (skipped over plain http, where the API is absent, and after a 10 second wait). A tab that did not wait keeps a token another stored while its own answer was on the way. It drops an answer that arrives after a sign-out or another sign-in; one asked for while a sign-in or sign-out is still writing to the device waits for it, and they wait for a renewal's tokens still being stored.
- Logout clears stored tokens, the TanStack Query cache and every saved offline trip copy. So does every other way the person signed in can change: a refused refresh, a sign-in or a refresh that comes back as someone else, and on web a sign-out or sign-in in another tab (a `storage` listener in `AuthProvider`). Per-person data read through TanStack Query needs no user in its key for that reason.
- `SessionReturn` (root layout) sends someone signed out to `/` to sign in, and on to the page afterwards. It acts when a session ends without this tab asking for it (a refused refresh, or a sign-out in another tab: `useAuth().endedUserId`, which also makes `/` say so), and whenever a `/trips/` page is opened signed out. The page is kept for the person whose session ended, or for anyone if nobody was signed in, and not at all after someone signs out here themselves. `lib/sessionReturn.ts` lists the pages that need a sign-in and follows a stored path only if it is one of them: add new signed-in routes there. Invitations are not among them; they have a signed-out view.
- State a screen keeps for itself is not covered by that: a tab screen stays mounted through a sign-out. `useChat` drops its conversation when the person signed in changes or signs out; anything else holding one person's data in component state must do the same.
- `TransportProvider` updates the token its interceptor reads in a layout effect, so it is current before any screen's effect starts a request.
- The offline bundle's JSON is pinned by `backend/internal/handlers/testdata/bundle.json`: the Go test checks the server still writes it, and `lib/offline/__tests__/savedTrip.test.ts` checks the app still reads it. Change the bundle with `go test ./internal/handlers -run Bundle -update`, then bring `savedTrip.ts` along.
- Password reset and email verification are deliberately out of scope for the OSS auth surface — operators manage their own user database directly when needed.

**No cookies are used.** The backend's `cookieAuth` middleware is bypassed — the auth interceptor reads the Bearer header directly.

## Conventions

- **Routing**: Expo Router file-based routing in `app/` directory
- **State management**: React Context for auth/transport, TanStack Query for server state
- **Proto types**: Import from `@gen/toqui/v1/*_pb` (committed, regenerate with `pnpm generate`)
- **Components**: Functional components with TypeScript, React Native primitives
- **Styling**: `StyleSheet.create`, with colours from `useTheme()` and the rest from `lib/design.ts`. New code adds no colour literals other than `transparent` and the fixed fill of the logo mark; the ones already in screens go as each screen is reworked.
- **Text**: import `Text` and `TextInput` from `@/components/ui/Text`, never from `react-native`. Each font weight is a separate file (Inter for body, Space Grotesk for headings via `fonts.display`, IBM Plex Mono for times and codes via `fonts.mono`), and the wrapper turns a `fontWeight` or an italic `fontStyle` into the matching family. The platform `Text` falls back to the system font. One italic is loaded, so text asking for bold and italic gets one of them, never both.
- **Buttons**: use `Button` from `@/components/ui/Button`; its text colour follows its fill, so it reads in both themes.
- **Sharing a trip**: a link is public the moment it exists, so nothing makes one without asking first. Every Share control calls `useShareTrip()` and is shown to the trip's owner only (the server refuses everyone else); the link is stopped from the trip's settings, also after a confirmation. Do not call `POST /api/trips/share` from a screen. The token in the link's address is its whole secret, so `nginx.conf` keeps a share link out of the web container's logs whether it serves the request or refuses it as malformed (a line nginx cannot parse is matched as text, so a deliberately misspelled one such as `/%73hared/x%` can still be logged), keeps no referer in its access log, and every page is served with `Referrer-Policy: strict-origin` (`security-headers.conf`): a path is never sent as a referer, while the map's tile server still gets the origin it requires.
- **Form fields**: use `Field` from `@/components/ui/Field` for a labelled input. A field whose Enter key submits must refuse it while the request is out, as its button does (`onSubmitEditing={busy ? undefined : submit}`): a disabled button does not stop the key.
- **Layout**: `useShowRail()` decides the navigation: from `WIDE_BREAKPOINT` up, a signed-in user outside the sign-in, onboarding, server-setup and shared pages gets `SideRail`, and the bottom tabs hide whenever it shows. From the same width `app/_layout.tsx` caps the content at `CONTENT_MAX_WIDTH`, except on the screens framed by `AuthShell` (sign-in, create account, onboarding, server setup), which reach the window's edges. Use `useIsWide()` for anything else that changes at that width.

## Provider Stack

Providers wrap the entire app in `app/_layout.tsx`:

```
ThemeProvider → I18nProvider → QueryClientProvider → AuthProvider → TransportProvider → AIDisclaimerGate → {children}
```

- **ThemeProvider** — Light/dark/system theme management with persistence (`lib/theme.tsx`). Provides `ThemeColors` interface to all components.
- **I18nProvider** — i18next initialization with English translations
- **QueryClientProvider** — TanStack Query client for server state caching and mutations
- **AuthProvider** — JWT token management, SecureStore/localStorage persistence
- **TransportProvider** — ConnectRPC transport with Bearer auth interceptor + auto-refresh on 401.
- **AIDisclaimerGate** — One-time blocking modal on first sign-in per device that surfaces the "AI may be wrong, especially on visa/health/safety; verify before booking" disclaimer (toqui#197). Acceptance is stored per-user in `expo-secure-store` (native) or `localStorage` (web) under `toqui_ai_disclaimer_acked_v1_<userId>`.

## Hooks

All hooks live in `lib/hooks/`. Transport pattern: ConnectRPC hooks use `useTransport()` for proto RPCs; REST hooks use `authFetch` from `lib/authFetch.ts`.

| Hook | Transport | Purpose |
|------|-----------|---------|
| `useTrips` | ConnectRPC | Trip CRUD (list, create, update, delete) via TripService. An update writes the saved trip to the cache at once: trip settings shows a date the person has not edited from it, and sends the dates only once the person has edited one (then both, as shown), since a date a save changes is the person's and the server stops setting that trip's dates from its bookings |
| `useChat` | ConnectRPC (SSE) | Streaming chat — handles tool events, persona switches. Sends the device's IANA time zone with each message (`deviceTimeZone`), which the server uses only to tell the assistant the traveler's date. Refreshes the trip, its plan and the trip list when the chat changes the trip (`update_trip`, `tripUpdated`) |
| `useBookings` | ConnectRPC | Bookings via BookingService: list, get one, add from pasted text and pictures, correct, delete. Adding, correcting and deleting also refresh the trip, the trip list and the plan: the server sets a trip's dates from its bookings and puts each on the plan |
| `useItinerary` | ConnectRPC | Fetch trip itinerary via TripService |
| `useLocation` | expo-location | Device location permission + tracking (companion mode) |
| `useWeather` | REST (Open-Meteo) | Current weather for trip destination coordinates |
| `useCollaborators` | REST (`authFetch`) | Trip collaborator management (invite, remove, list, accept); a refused list or invite is an `HttpError` carrying the status. Removing also refreshes the trip, the trip list, the plan and the bookings, since the removed person's bookings and their items leave the trip |
| `useTripSharing` | REST (`authFetch`) | Whether a trip has a public link (`GET /api/trips/share?trip_id=`, owner only), with `useStartSharing` and `useStopSharing`. `useShareTrip` is the Share button's action: it reads the state afresh, asks before making a link, then opens the share sheet (or copies the link where there is none) |
| `useCalendarExport` | REST (`authFetch`) | Downloads a trip's calendar from `GET /api/trips/{id}/export/ical` and saves it; reports an event-less calendar or a failed download so the page can say so |
| `useOnboarding` | Local state | Onboarding flow state (age gate, template selection, first trip) |
| `useNetworkStatus` | expo-network | Online/offline detection, reconnection handling |
| `useFeedback` | REST | Submit user feedback (`POST /api/feedback`) |
| `useDestinationGuide` | REST | Fetch destination guides (`GET /api/guides`) |
| `useIsWide` | Local state | True from `WIDE_BREAKPOINT` up, or from the breakpoint passed in |
| `useShowRail` | Local state | Whether the side rail, not the bottom tabs, is the navigation |
| `useAuthProviders` | ConnectRPC | Fetch server's enabled auth providers (`AuthService.GetAuthProviders`) — `emailPassword` always true; `googleOauth` and `oidc { enabled, issuer, clientId, name }` env-gated. Cached for the session (`staleTime: Infinity`). |

## Security

### Auth Token Storage

- **Native (iOS/Android):** Tokens in `expo-secure-store` (Keychain/Keystore)
- **Web:** Tokens in `localStorage` (persists across sessions; refresh token has 30-day server-side expiry)
- No tokens in URL params or query strings
- Auto-refresh before expiry via `AuthService.RefreshToken` RPC

## Export Utilities

`lib/export/` provides the trip's two export formats and the account's data export, with platform-specific implementations:

| Export | Native | Web |
|--------|--------|-----|
| PDF (`pdf-export.ts`) | `expo-print` → system PDF dialog, `expo-sharing` | `window.print()` with print stylesheet |
| Calendar ICS (`calendar-export.ts`; the file is the server's `/api/trips/{id}/export/ical`, so it needs a connection) | `saveTextFile`: `expo-file-system` (`File`, `Paths`) + `expo-sharing` | `saveTextFile`: Blob download |
| Account data (`account-export.ts`) | same | same |

The PDF is generated on the device from the trip itinerary; the calendar and the account data are downloaded from the server. The first two are reached from the trip page (the calendar only while online), the third from the settings tab. Write files with `saveTextFile`: `writeAsStringAsync` imported from `expo-file-system` itself throws in this SDK (it survives only under `expo-file-system/legacy`).

## iOS Build

Native iOS builds use `expo prebuild` + Xcode:

- **Xcode 16.4 compatibility**: Patches in `patches/` fix build issues with newer Xcode toolchains
- **Fastlane**: `fastlane/` contains match signing config and build lanes
- **Expo prebuild flow**: `npx expo prebuild --platform ios` generates the `ios/` directory, then build with Xcode or `xcodebuild`
- **Config plugins**: `plugins/` directory contains custom Expo config plugins for native module tweaks
- See `IOS_SUBMISSION_GUIDE.md` for the full App Store submission checklist

## Pre-Commit Requirements

### Never Push Directly to Main — Use PRs

**MANDATORY**: All changes go through pull requests. Never push commits directly to `main`. This protects CI, enables review, and prevents broken deploys.

**Workflow:**
1. **Create a feature branch**: `git checkout -b feat/description` (or `fix/`, `chore/`, `docs/`)
2. **Run all checks locally before pushing**:
   ```bash
   pnpm typecheck && pnpm test
   ```
3. **Push the branch and open a PR**:
   ```bash
   git push -u origin feat/description
   gh pr create --title "feat: description" --body "## Summary\n..."
   ```
4. **Wait for CI to pass on the PR** — typecheck, tests, and builds must all be green
5. **Run adversarial review** on the PR branch (spawn a review agent against the diff)
6. **Merge via squash**: `gh pr merge --squash`
7. **After merge, verify CI passes on `main`** — if it breaks, fix immediately with another PR

### Keep CI Green — This Is Critical

**MANDATORY**: CI must stay green at all times on `main`. If a merge breaks CI, fix it immediately with a new PR before doing anything else.

Common failure causes in this repo:
- Adding new icons/exports used in components without updating the `vi.mock("lucide-react-native", ...)` in `components/chat/__tests__/ChatInput.test.tsx`
- Adding new hooks (`useAuth`, etc.) to components that have tests rendering them without the provider — mock the hook instead
- Test assertions that check message counts or button roles when the UI structure has changed (e.g., adding a new button)
- TypeScript: `PressableStateCallbackType` only has `pressed` — not `focused` or `hovered`

### QA Testing for AI/Chat Changes

When modifying chat-related components, hooks, or AI behavior, test against the live backend before merging:

1. Start the backend locally: `cd backend && make run`
2. Test AI flows with `buf curl` or `grpcurl` against `localhost:8090` to verify tool calls, persona switches, and itinerary creation work correctly
3. Verify the frontend renders tool results (itinerary updates, persona switches, recommendations) properly

### Adversarial Review

**MANDATORY**: Before merging any PR, spawn a parallel adversarial review agent to audit all changes in the PR.

## Related Docs

- [`backend/CLAUDE.md`](backend/CLAUDE.md) — Go API architecture, env config, sqlc/proto codegen, AI provider abstraction.
- [`backend/README.md`](backend/README.md) — backend dev quickstart.
