# Self-hosting Toqui

Toqui is a single-tenant app: one operator, one (or a small group of)
user(s) sharing the same backend AI key. There's no multi-tenant
isolation, no per-user billing, and no admin panel — by design.

This guide covers three deploy patterns. Pick whichever fits your setup.

- [Pattern 1: docker-compose on a single host](#pattern-1-docker-compose-on-a-single-host) — easiest, runs everything in one place
- [Pattern 2: Fly.io](#pattern-2-flyio) — managed Postgres + auto-TLS, ~$5–15/mo
- [Pattern 3: Render](#pattern-3-render) — similar to Fly with a different price/feature mix

All three need the same env vars (see [`.env.example`](.env.example)).
At minimum you need:

- `JWT_SECRET` — generate with `openssl rand -hex 32`
- One AI provider key: `GEMINI_API_KEY` (the default primary),
  `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` (with optional `OPENAI_BASE_URL`
  to point at OpenRouter/Ollama/llama-swap/LM Studio/etc. — set
  `AI_PROVIDER=openai` and the `OPENAI_MODEL_FAST/SMART/BEST` tier names
  too), or Vertex AI credentials.

If the backend is reachable from the internet, also set
`ALLOWED_EMAIL_DOMAINS` — registration is otherwise open to anyone,
and every account chats on your AI key.

The web frontend needs `EXPO_PUBLIC_API_URL`: the backend's URL as a
browser reaches it. The frontend container also writes that URL's origin
into its Content-Security-Policy. The browser blocks API calls to any other
origin, and the container refuses to start unless the value begins with
a lowercase `http(s)://host[:port]` (a hostname or IPv4 address; IPv6
literals are not accepted).

Google OAuth is **optional**. Without `GOOGLE_CLIENT_ID` +
`GOOGLE_CLIENT_SECRET`, the frontend hides the Google button and users
sign in with email + password, or with a passkey when the app is served
from an https domain or localhost.

---

## Pattern 1: docker-compose on a single host

The repo ships with a top-level `docker-compose.yml` that runs the
backend, the Expo web frontend, and Postgres.

```bash
git clone https://github.com/gallowaysoftware/toqui
cd toqui
cp .env.example .env
$EDITOR .env        # set JWT_SECRET + one AI provider key
docker compose up -d --build
```

That's it. Frontend on `http://localhost:3000`, backend on
`http://localhost:8090`.

### What's running

| Service | Image | Notes |
|---|---|---|
| `frontend` | built from `./Dockerfile` (multi-stage; Expo web → nginx) | port 3000 |
| `backend` | built from `./backend/Dockerfile` (distroless static Go) | port 8090 |
| `postgres` | `postgis/postgis:16-3.4` | ALL data (trips, bookings, chat) in named volume `postgres_data` |
| `migrate` | one-shot run of `./backend/cmd/migrate` | applies SQL migrations on startup |

### TLS

For internet-facing deploys, put Caddy or Traefik in front of the
frontend container and let it manage Let's Encrypt certs. Don't
expose Postgres or the backend directly.

That proxy sees every request path, and the path of a shared trip
(`/shared/<token>`) is the link's whole secret: both containers keep the
links people open out of their own logs, so keep them out of the
proxy's access log too.

---

## Pattern 2: Fly.io

Fly works well because:
- Fly Postgres is managed (regular backups, no operational toil)
- Fly Machines give you auto-TLS + global edge for cheap
- Two Machines (backend + frontend) cost ~$5–15/mo at low traffic

```bash
fly launch --no-deploy --name your-toqui-backend --image . \
  --dockerfile backend/Dockerfile
fly postgres create --name your-toqui-db
fly postgres attach your-toqui-db --app your-toqui-backend

# Set required secrets on the backend:
fly secrets set --app your-toqui-backend \
  JWT_SECRET="$(openssl rand -hex 32)" \
  ANTHROPIC_API_KEY="sk-ant-..."

fly deploy --app your-toqui-backend
```

Frontend is a separate app:

```bash
fly launch --no-deploy --name your-toqui-frontend --dockerfile Dockerfile
fly secrets set --app your-toqui-frontend \
  EXPO_PUBLIC_API_URL="https://your-toqui-backend.fly.dev"
fly deploy --app your-toqui-frontend
```

---

## Pattern 3: Render

```
Backend: New > Web Service > "Build & deploy from a Git repository"
  - Root directory: backend/
  - Dockerfile path: ./Dockerfile
  - Add managed PostgreSQL, copy DATABASE_URL into env vars
  - Set JWT_SECRET + one AI key

Frontend: New > Web Service > same repo
  - Root directory: (leave empty)
  - Dockerfile path: ./Dockerfile
  - Set EXPO_PUBLIC_API_URL to the backend service URL
```

---

## Migrations

Migrations live in `backend/db/migrations/` and run via a separate
binary in the same image: `backend/cmd/migrate`.

The docker-compose flow runs `migrate up` once at startup
(`migrate` service depends on `postgres`, `backend` depends on
`migrate` completing). For Fly / Render, you can either:

- Run `fly ssh console --app your-toqui-backend -C "/migrate -direction up"`
  once after each deploy (the binary reads `DATABASE_URL` from the app
  environment and auto-detects `/migrations` inside the image), or
- Add a release command that runs the migrate binary.

---

## Updating

When the upstream repo ships a new version:

```bash
git pull
docker compose up -d --build
```

`docker compose up` rebuilds images and rolls services. Migrations run
automatically via the `migrate` one-shot service.

> **Upgrading from a pre-Postgres-chat version:** chat history used to
> live in Firestore (the bundled emulator kept it in memory only). There
> is no automated migration — chat now starts fresh in Postgres. Trips,
> bookings, and itineraries are unaffected.

---

## Optional: email booking import

Let users forward booking confirmations to a mailbox and have Toqui import
them automatically. Point the backend at a **dedicated** IMAP mailbox — the
poller processes every message in it, matches each to the Toqui account
whose email is the sender (`From:`), and ingests it as a booking (same
AI parse + itinerary auto-link as the in-app paste flow).

Set these on the backend (see [`.env.example`](.env.example)); the poller
is enabled only when host, username, and password are all present:

```
IMAP_HOST=imap.example.com
IMAP_PORT=993
IMAP_USERNAME=bookings@example.com
IMAP_PASSWORD=...
IMAP_MAILBOX=INBOX          # default INBOX
IMAP_POLL_INTERVAL=60s      # default 60s
IMAP_TLS=true               # default true
```

Notes:
- **Matching is by the `From` address**, which — when a user forwards a
  confirmation — is the user's own address (mail clients set `From` to the
  forwarder; the original airline/hotel email is quoted in the body, which
  is what gets parsed). So the user simply forwards from the email account
  they signed up with. A message whose `From` has no Toqui account is
  skipped (and marked read so it isn't retried).
- **Trust boundary:** the `From` header is not authenticated (no SPF/DKIM
  check), so anyone able to deliver mail to this mailbox with a forged
  `From` could get content ingested into that user's account. For a
  single-operator self-host where you control the mailbox this is fine;
  on a shared instance, treat the mailbox address as a semi-secret and/or
  restrict who can deliver to it at the mail-server layer.
- Messages are marked `\Seen` after processing, so only unread messages are
  ever picked up. Use a mailbox reserved for this.
- **Delivery is at-least-once.** A message is marked read only after it's
  processed; if that mark fails (rare IMAP hiccup) the message is
  reprocessed. Duplicate confirmations attached to a trip are deduped by
  confirmation code, so re-processing a normal booking email is a no-op.
- A message that keeps failing (e.g. your AI provider is down or the email
  isn't parseable) is retried a few times, then marked read and skipped, so
  a stuck message can't re-hit the AI on every cycle.
- A common setup is a plus-address or alias (e.g. `bookings+you@example.com`)
  that users forward to, filtered into a dedicated folder — set
  `IMAP_MAILBOX` to that folder.
- A mail of up to 10 MB is read, with the PDFs attached to it. PDFs are read in
  processes of their own, two at most at a time with up to 512 MB each, so
  leave the backend about 1 GB beyond what it takes itself.

### Receiving by webhook (Resend inbound)

Instead of a mailbox, [Resend](https://resend.com) can receive mail for a
domain and notify Toqui. No mailbox credentials are involved, and a
forwarded confirmation is imported within seconds.

1. In Resend, add a domain, e.g. `in.example.com` (a subdomain leaves your
   main mail untouched), and enable receiving on it: add the MX record
   Resend shows. To also send Toqui's welcome and invite emails from it,
   add the SPF and DKIM records Resend shows for sending.
2. Create a webhook for the `email.received` event pointing at
   `https://<your API host>/webhooks/resend/inbound`, and copy its
   `whsec_…` signing secret.
3. Set on the backend:

```
RESEND_API_KEY=re_...             # full access: it reads received emails
RESEND_WEBHOOK_SECRET=whsec_...
RESEND_REQUIRE_DMARC_PASS=true    # default
EMAIL_FROM=Toqui <toqui@in.example.com>
```

Users then forward confirmations to any address at that domain, and the
same `From` matching applies. Unlike IMAP, the sender is authenticated:
Resend reports SPF, DKIM and DMARC for each message, and by default Toqui
imports only mail whose **DMARC** verdict is `pass`. SPF and DKIM on their
own vouch for the sending server and the signing domain, not the `From`
header; only DMARC ties them to it. So each user's email domain must
publish a DMARC record (Gmail and Outlook.com do; a Google Workspace or
custom domain needs SPF or DKIM aligned with it, plus a `_dmarc` TXT
record). `RESEND_REQUIRE_DMARC_PASS=false` drops that requirement and
rejects only outright failures, which lets a forged `From` on a domain
without DMARC through.

`RESEND_API_KEY` also enables Toqui's outbound welcome and invite emails,
sent from `EMAIL_FROM`. Leave `EMAIL_FROM` unset and they go out as
`hello@toqui.travel`, which Resend will refuse for your account.

Toqui answers each delivery at once and imports it in the background. It
retries transient failures (Resend or AI provider down) a few times, then
logs and drops the message. Imports still queued when the backend stops are
lost. Replay any dropped event from Resend's dashboard.
The limits on size and on PDFs are those of the mailbox above.

---

## Optional: web search for the AI

The chat AI can look up current information (opening hours, closures, events)
via a `web_search` tool. With no backend configured it degrades gracefully —
it tells the user it can't verify live details and answers from its own
knowledge. Two backends:

**SearXNG (self-hostable, recommended).** The compose file ships an optional
`searxng` service (off by default):

```bash
docker compose --profile search up -d      # starts searxng alongside the stack
```

Then, because SearXNG disables its JSON API by default, enable it once: edit
the settings file in the `searxng_data` volume to add `json` under
`search.formats` (`[html, json]`) and restart the `searxng` service. Finally
set in `.env`:

```
SEARCH_PROVIDER=searxng
SEARXNG_URL=http://searxng:8080
```

Point `SEARXNG_URL` at an existing instance (e.g. one already on your server)
instead if you have one. If that instance sits behind an authenticating proxy,
set `SEARXNG_TOKEN`; it is sent as `Authorization: Bearer <token>`.

**Google Custom Search (hosted).** Set `GOOGLE_CUSTOM_SEARCH_API_KEY` +
`GOOGLE_CUSTOM_SEARCH_CX` (and `SEARCH_PROVIDER=google`, or leave it blank to
auto-select). Optionally set `GOOGLE_PLACES_API_KEY` for the `place_lookup`
tool (ratings/hours/coordinates); it degrades gracefully when unset.

### Places on the map

A trip's map shows the itinerary items that have a position, and an item gets
one when the server looks its place up. `GEOCODER` chooses the service. Note
the first row: a server that already has a Google key for the assistant's
place search looks places up with Google unless you say otherwise.

| `GEOCODER` | What it does |
|---|---|
| unset | Google if `GOOGLE_PLACES_API_KEY` is set, otherwise off |
| `off` | No lookups, whatever keys are set |
| `google` | Google Geocoding API, with `GOOGLE_PLACES_API_KEY` |
| `nominatim` | OpenStreetMap's Nominatim, at `NOMINATIM_URL` (default: the public `https://nominatim.openstreetmap.org`) |

`nominatim` also needs `NOMINATIM_USER_AGENT`: a name for your deployment that
the service's operators can recognise, such as `Toqui at trips.example.com`.
The public service [requires one](https://operations.osmfoundation.org/policies/nominatim/),
allows one request a second (the server keeps to that), and is meant for light
use; point `NOMINATIM_URL` at your own instance for anything heavier.

What is looked up: the place the assistant names for an item it adds, a hotel
booking's address or its name with the rest of that address after the street
(sent only when that names at least a town and a region or country), a flight's
departure airport, and the address, location, pickup point, station or port of
other bookings, as the booking wrote them. An item with only a title is not
looked up. Items that already exist are looked up the first time their trip is
opened after you turn lookups on.

Each place is asked for once. The answer, found or not, is kept in the
`place_lookups` table for 90 days and deleted within a day after; the table has place names
and addresses in it but nothing that says whose they were. An item is tried
once too: changing the service later, or a booking gaining an address, does
not try it again. To retry a trip's items, set their `location_checked_at`
back to `NULL`; to have the same service asked afresh about a place it did not
find, delete that place's row from `place_lookups` as well.

After a lookup fails (the service is down, refuses the server, or
`NOMINATIM_URL` is wrong) the server asks nothing for ten minutes. The pacing
and that pause are kept by each server process, so two replicas ask the public
service twice as often as its limit allows: run one, or your own instance.

---

## Backups

Postgres holds ALL user data — users, trips, bookings, itinerary,
refresh tokens, and chat history. `pg_dump` it however you'd back up
any Postgres database. For docker-compose:

```bash
docker compose exec postgres pg_dump -U toqui toqui > backup.sql
```

---

## Privacy defaults

The AGPL build has no third-party telemetry: no PostHog, no Sentry,
no Google Analytics. Errors go to stdout/stderr; logs are yours.
The AI provider you choose is the only third party your server sends
user content to (per their own terms), unless you enable Resend: then Resend also
handles outbound emails and, with the inbound webhook, the forwarded
booking emails. If place lookups are on (`GEOCODER`, or a Google key with
`GEOCODER` unset; see "Places on the map"), that service receives the names
and addresses of the places in your users' trips, from your server's address
and with no account attached.

Some services are called from the user's own device, not from your
server, and see its IP address: map tiles (OpenStreetMap on the web,
CARTO in the mobile apps) learn the area a trip's map shows, and
Open-Meteo learns the coordinates and dates a forecast is for.

If you re-add analytics, the AGPL obligates you to publish those
modifications. That's the point — the privacy story is enforceable
downstream.
