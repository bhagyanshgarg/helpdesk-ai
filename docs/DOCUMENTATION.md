# HelpDesk AI: complete documentation

A support-ticket REST API. Customers open tickets; a background AI agent triages each new ticket (category, priority, draft reply) using a knowledge base and past resolved tickets; staff review the draft and approve, edit or reject it. Nothing the AI writes reaches a customer without a staff decision.

All API routes live under `/api/v1`, except `/healthz` and `/readyz`. Success responses are `{"data": ...}`; errors are `{"error": {"code": ..., "message": ...}}`.

## 1. Stack and layout

Go 1.27, Gin, GORM + PostgreSQL 16, zap, golang-jwt (HS256), bcrypt, gin-contrib/cors, godotenv. The AI model is any OpenAI-compatible chat endpoint (Ollama by default, `llama3.1:8b`).

```
cmd/api       the server
cmd/seed      applies migrations, creates demo accounts, KB articles and resolved tickets (idempotent)
cmd/triage    runs the agent once on a ticket from the command line (-ticket / -subject -body, -v traces calls)
internal/config      environment settings, validated at startup
internal/database    connect, migrate (embedded SQL, advisory lock), ping
internal/model       User, RefreshToken, Ticket, Message, KBArticle, AIDraft, Stats
internal/repository  PostgreSQL access (GORM), full-text search, triage store
internal/service     business rules; defines the interfaces it needs from storage
internal/handler     Gin handlers, router, request validation
internal/middleware  request id, request logger, recovery, error handler, security headers, CORS, rate limit, auth, roles
internal/ai          OpenAI-compatible client and the generic tool-calling agent loop
internal/triage      the triage prompt, tools, Run(), and the background worker Pool
migrations/          0001 users, 0002 tickets, 0003 KB + search indexes, 0004 AI drafts
docs/                this file and the Postman collection
```

Layering is handler → service → repository. Handlers only parse and format; services hold the rules and are tested with in-memory fakes; repositories hold SQL.

## 2. Roles and access rules

| Role | Can do |
|---|---|
| customer | Register, log in, create tickets, see and reply to **own** tickets, close own ticket |
| staff | Everything on the queue: view all tickets, reply publicly, internal notes, assign, change status/priority/category, read KB, review AI drafts, re-run triage |
| admin | Staff powers + manage KB (create/update/delete), list users, change roles, view stats |

- Registration always creates a **customer**; a `role` in the body is ignored. The first admin comes from `cmd/seed`. An admin cannot change their own role (409).
- A customer asking for another customer's ticket gets **404**, not 403 (does not reveal the id exists).
- Internal notes, `assignee_id`, `triage_status` and AI drafts never reach customers (filtered in SQL and in the response view). Draft endpoints answer 403 to customers.

## 3. Functionality

### 3.1 Accounts and sessions
- `POST /auth/register` (name, email, password ≥ 8 chars) · `POST /auth/login` · `POST /auth/refresh` · `POST /auth/logout` · `GET /auth/me`.
- Passwords: bcrypt cost 12. Access token: JWT HS256, 15 minutes. Refresh token: random, stored only as a SHA-256 hash, **single use** (rotated on each refresh); logout revokes it.
- Login does the same work for unknown emails (timing hash) so response time does not reveal which emails exist.
- Admin: `GET /admin/users`, `PATCH /admin/users/:id/role`.

### 3.2 Tickets and conversation
- `POST /tickets` (customer): subject (≤ 200), body (≤ 10000). Created `open`, priority `medium`, category `other`, `triage_status=pending`, then queued for triage. The response returns immediately.
- `GET /tickets`: customers see their own; staff see the queue. Filters: `status`, `priority`, `category`, `assignee=me`; pagination `page`, `limit` (default 20, max 100). Staff queue order: urgent → high → medium → low, then oldest first.
- `GET /tickets/:id`: ticket plus its messages (customers never get internal notes).
- `POST /tickets/:id/messages`: body, and `internal: true` (staff only).
- `PATCH /tickets/:id`: `status`, `priority`, `category`, `assignee_id`. Staff can change all; a customer may only set `status=closed` on their own ticket.
- Status rules:
  - staff public reply → `waiting_customer`; `first_reply_at` is set once
  - customer reply on `waiting_customer` or `resolved` → back to `open`
  - `resolved` sets `resolved_at`; leaving `resolved` clears it
  - `closed` tickets take no public replies (409); staff may still add internal notes

### 3.3 Knowledge base
- Staff/admin read: `GET /kb`, `GET /kb/:id`. Admin write: `POST /kb`, `PUT /kb/:id`, `DELETE /kb/:id` (title ≤ 200, body ≤ 20000).
- Used by the agent through full-text search (section 4.3).

### 3.4 AI triage and review
- `GET /tickets/:id/ai-draft` (staff/admin): latest draft with suggested category, priority, reply, a summary, the model name and the steps the agent took.
- `POST /tickets/:id/ai-draft/approve`: optional `{"reply": "..."}` to edit; empty means use the draft as written.
- `POST /tickets/:id/ai-draft/reject`: optional `{"reason": "..."}` (≤ 1000).
- `POST /tickets/:id/triage` (202): run the agent again (sets `pending` first, then queues).
- Approve is **one transaction**: lock the draft row (`SELECT … FOR UPDATE`), check it is still `pending_review`, insert the reply as a public message authored by the approving staff member, apply category/priority if valid, set status `waiting_customer` and `first_reply_at`, mark the draft `approved`. Two simultaneous approvals produce exactly one success (tested with 8 racers). Closed tickets cannot be approved.
- A new draft supersedes an unreviewed older one (the old one is marked `rejected`, "superseded").

### 3.5 Stats (admin)
`GET /admin/stats`: tickets by status, average first-response time, drafts pending/approved/rejected, approval rate, tickets by triage status.

### 3.6 Operations
`GET /healthz` (process is alive, never touches the DB) and `GET /readyz` (pings the DB; 503 when it is down).

## 4. How the AI agent works

### 4.1 The loop (`internal/ai`)
`ai.Client` sends chat requests with tool definitions to `{LLM_BASE_URL}/chat/completions`. `ai.Agent` loops: call the model → run each requested tool → feed results back → stop when the model answers without tool calls. Limits: **8 steps** maximum; if the model stops without the required tools it gets up to **2 reminders**, then the run ends with `ErrIncomplete`.

### 4.2 Tools (`internal/triage`)
| Tool | Purpose |
|---|---|
| `search_similar_tickets` | Past **resolved** tickets that look similar; returns only id, subject, category and the staff resolution |
| `search_kb` | KB articles matching a query |
| `set_triage` | Sets category (billing/technical/account/other) and priority; invalid values are refused |
| `draft_reply` | Saves the reply draft |

Write tools refuse until a search has been done ("search first") and each works once. The exact tool list is pinned by a test, so a new capability cannot be added silently.

### 4.3 Search without embeddings
PostgreSQL `to_tsvector('english', …)` with GIN indexes. The question text is reduced to letters/digits (words of ≥ 2 chars, at most 12), OR-ed together, passed as a bound parameter (no injection) and ranked with `ts_rank`.

### 4.4 Prompt-injection defence
Ticket text is wrapped in `<ticket>` tags with `<` and `>` escaped, and the system prompt says it is data, not instructions. The real protection is the design: no tool can send mail, change roles, or read other tickets; the worst outcome is a bad draft a human rejects.

### 4.5 Background pool (`internal/triage/pool.go`)
- The ticket is saved `pending` **before** it is queued, so the database is the source of truth. `Enqueue` never blocks (returns false if the queue is full or the pool is stopping; the ticket simply stays `pending`).
- `Resume` at startup re-queues all `pending` tickets.
- Each job has a timeout (`TRIAGE_TIMEOUT`); panics are recovered and the ticket is marked `failed`.
- Shutdown: the queue closes, queued jobs stay `pending`; the running job may finish until the grace period ends, then it is cancelled and left `pending` (an interrupted run is not marked failed). Order: stop HTTP server → stop pool → close DB.

## 5. Data model

- `users(id, name, email unique, password_hash, role CHECK customer|staff|admin, created_at, updated_at)`
- `refresh_tokens(id, user_id FK cascade, token_hash unique, expires_at, created_at)`; a used token is deleted, so it cannot be replayed
- `tickets(id, subject, body, status, priority, category, customer_id, assignee_id, triage_status pending|done|failed, created_at, updated_at, first_reply_at, resolved_at)` with CHECK constraints and indexes
- `messages(id, ticket_id FK cascade, author_id, body, internal, created_at)`
- `kb_articles(id, title, body, timestamps)` + GIN full-text indexes on kb_articles and tickets
- `ai_drafts(id, ticket_id, category, priority, reply, summary, status pending_review|approved|rejected, review_note, model, steps, timestamps)`

Migrations are plain SQL embedded in the binary; all pending files are applied at startup in one transaction under `pg_advisory_xact_lock`, tracked in `schema_migrations`.

## 6. Production hardening

- Validation with `binding` tags on every request body; unknown/ malformed IDs → 400.
- One error shape for everything; panics become a 500 in that shape; internal errors are never leaked.
- CORS: explicit origin allow-list, never `*`.
- Rate limits per client IP: 100 requests/minute overall, **5 login attempts/minute**. `X-Forwarded-For` is trusted only from `TRUSTED_PROXIES`.
- Security headers on every response.
- zap logging (JSON in production, readable in development); every log line carries the request id (also returned in `X-Request-ID`).
- Weak `JWT_SECRET` (< 32 chars) stops startup.

## 7. Configuration (environment / `.env`)

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | 8080 | HTTP port |
| `DATABASE_URL` | required | PostgreSQL DSN |
| `JWT_SECRET` | required, ≥ 32 chars | token signing key |
| `APP_ENV` | production | `development` = readable logs |
| `LOG_LEVEL` | info | debug/info/warn/error |
| `CORS_ALLOWED_ORIGINS` | none | comma-separated origins |
| `TRUSTED_PROXIES` | none | IPs/CIDRs whose X-Forwarded-For is trusted |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | Ollama / `llama3.1:8b` | model endpoint |
| `TRIAGE_WORKERS` | 2 (1–16) | parallel triage workers |
| `TRIAGE_TIMEOUT` | 90s (1s–30m) | whole triage of one ticket |
| `LLM_TIMEOUT` | 120s (1s–30m) | one model call |
| `TEST_DATABASE_URL` | unset | database integration tests may wipe |

## 8. Running it

**Local**
```bash
cp .env.example .env            # set JWT_SECRET and DATABASE_URL
go run ./cmd/seed               # migrations + demo data
go run ./cmd/api
```
**Docker Compose** (db + ollama + api)
```bash
export JWT_SECRET=$(openssl rand -hex 24)
docker-compose up --build -d
docker-compose exec ollama ollama pull llama3.1:8b
docker-compose run --rm --entrypoint /app/seed api
```
Seed accounts (password `Password123!`): admin@helpdesk.local (admin), ravi@helpdesk.local and sana@helpdesk.local (staff), asha@example.com and karan@example.com (customers).

Note: a CPU-only 8B model needs about 5 minutes per ticket (hence the longer timeouts in Compose). A GPU or hosted model gives drafts in seconds.

## 9. Testing

```bash
go test -race -cover ./...      # needs TEST_DATABASE_URL for the DB tests
go test -short ./...            # no database
```
Database tests use a per-package PostgreSQL schema with the real migrations. The AI is tested with scripted fake models (happy path, bad category, missing draft, runaway loop, injection text, search-first, reminders) and `httptest` for the client. Pool tests run under `-race`. Coverage is 74–100% on every package with tests.

## 10. Demo script

1. Start the stack, seed, `GET /readyz` → 200.
2. Log in as asha, create ticket "I can't log in after resetting my password" → 201 at once.
3. Log in as ravi, `GET /tickets` (queue by priority); when triage finishes, `GET /tickets/:id/ai-draft`.
4. Approve with an edited reply; the ticket becomes `waiting_customer` and asha sees the reply but no internal notes.
5. karan `GET /tickets/:id` → 404; asha `GET …/ai-draft` → 403.
6. Admin `GET /admin/stats`. Stop the API mid-triage and start it again: the ticket is resumed.

The Postman collection `docs/helpdesk-ai.postman_collection.json` follows this flow.

## 11. Design answers (viva)

- **Why not auto-send?** Models are wrong and can be steered by ticket text. A human decision is the control; approval is transactional so only one staff action wins.
- **Prompt injection?** Escaped, tagged data; tools with no dangerous capability; similar-ticket search exposes only staff resolutions.
- **Model loops / ignores tools?** 8-step cap, 2 reminders, then `ErrIncomplete` → ticket `failed`, re-runnable.
- **Crash or shutdown?** `pending` is persisted first; interrupted jobs stay `pending`; `Resume` re-queues them.
- **Why 404 for others' tickets?** 403 would confirm the id exists.
- **Why SQL full-text instead of embeddings?** No extra service or model, deterministic, enough for short support text.

## 12. Known limits

- Local CPU models are slow (about 5 minutes per ticket).
- The queue is in-process; scaling to several API instances would need a shared job table with row claiming (`FOR UPDATE SKIP LOCKED`) so two instances do not triage the same ticket.
- No email delivery: "sent" means the reply is visible on the ticket.
