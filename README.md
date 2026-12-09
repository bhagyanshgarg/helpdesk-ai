# helpdesk-ai

HelpDesk AI: a support-ticket API where an AI agent triages every new ticket and drafts a reply that a staff member reviews before it is sent. Built in five milestones; this README grows with them.

## Run it locally

```bash
cp .env.example .env              # then edit JWT_SECRET
# PostgreSQL: any server works; with Docker:
docker run -d --name helpdesk-pg -e POSTGRES_USER=helpdesk -e POSTGRES_PASSWORD=helpdesk -e POSTGRES_DB=helpdesk -p 5432:5432 postgres:16
go run ./cmd/seed                 # applies migrations, creates admin@helpdesk.local / Password123!
go run ./cmd/api
```

Set `DATABASE_URL` in `.env` to match your database (the example uses port 5433).

## Run it with Docker Compose

```bash
export JWT_SECRET=$(openssl rand -hex 24)
docker-compose up --build -d                                   # db + ollama + api
docker-compose exec ollama ollama pull llama3.1:8b             # once; a few GB
docker-compose run --rm --entrypoint /app/seed api             # demo accounts, KB, resolved tickets
curl localhost:8080/readyz
```

Import `docs/helpdesk-ai.postman_collection.json` into Postman. Run the logins first; they store the tokens. A CPU-only model needs minutes per ticket; compose already sets `TRIAGE_TIMEOUT=10m` and `LLM_TIMEOUT=5m`. Use a GPU or a hosted OpenAI-compatible endpoint (`LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL`) to get drafts in seconds.

## Architecture

```
client -> middleware (request id, logs, recover, CORS, headers, rate limit, JWT, role)
       -> handler -> service -> repository -> PostgreSQL
POST /tickets -> saved with triage_status=pending -> pool.Enqueue (never blocks)
worker -> agent loop (search_similar_tickets, search_kb, set_triage, draft_reply)
       -> ai_drafts row (pending_review) -> staff approve/edit/reject -> message sent
```

The database is the source of truth: the queue only holds ids, and `Resume` re-queues `pending` tickets after a restart. Shutdown stops the HTTP server first (no new tickets), then the pool (running job gets a grace period, then is cancelled and stays `pending`), then the database pool.

## Demo script (5 minutes)

1. `docker-compose up`, seed, `GET /readyz` is 200.
2. Log in as asha (customer), create a ticket "I can't log in after resetting my password". Response is 201 immediately; `triage_status` is hidden from her.
3. Log in as ravi (staff). `GET /tickets` shows the queue ordered by priority. After triage, `GET /tickets/:id/ai-draft` shows category, priority, reply and the steps the agent took.
4. Edit and approve: `POST .../ai-draft/approve` with a changed `reply`. The ticket becomes `waiting_customer`; asha now sees the reply, never the internal notes.
5. As karan (another customer), `GET /tickets/:id` is 404. As asha, `GET .../ai-draft` is 403.
6. As admin, `GET /admin/stats` (approval rate, first response time). Then `docker-compose stop api` mid-triage and start it again: the ticket is resumed.

## Viva answers

- **Why does the agent not auto-send?** An LLM can be wrong or be steered by ticket text (prompt injection). A draft needs a human decision; approval is one transaction with a row lock, so two staff cannot both send.
- **How do you stop prompt injection?** Ticket text is wrapped in `<ticket>` tags with `<`/`>` escaped and the system prompt says it is data. More importantly the tools cannot send mail, change roles or read other tickets: the worst a hostile ticket can do is produce a bad draft that a human rejects. Similar-ticket search returns only staff resolutions, never other customers' text.
- **What if the model loops or never calls the tools?** MaxSteps is 8; after at most 2 reminders the run ends with `ErrIncomplete` and the ticket is `failed` (staff can re-run triage).
- **What happens on crash or shutdown?** `pending` is stored before queueing. Interrupted jobs are left `pending` and `Resume` picks them up on start.
- **Why 404 for another customer's ticket?** A 403 would confirm the id exists.

## Production hardening

Request bodies are validated (`binding` tags), every error uses one JSON shape, CORS has an explicit allow-list (no `*`), per-IP rate limits cover login and the API, security headers are set, zap logs carry a request id, `/healthz` is liveness and `/readyz` pings the database. Coverage is above 70% on every logic package: `go test -race -cover ./...`.

## Roles

| Role | Who | Can do |
|---|---|---|
| customer | Anyone who registers | Raise tickets, see and reply on their own tickets |
| staff | Support team | See the whole queue, reply, add internal notes, change status, review AI drafts |
| admin | Team lead | Everything staff can do, plus users and roles, the knowledge base and stats |

`POST /auth/register` always creates a customer (a `role` in the body is ignored). Only an admin can change a role, and an admin cannot change their own, so the last admin cannot lock everyone out. The first admin is created by `go run ./cmd/seed`, never by the public API.

## Milestone 1 endpoints

| Method | Path | Who | Does |
|---|---|---|---|
| POST | `/api/v1/auth/register` | public | Create a customer account (`name`, `email`, `password`) |
| POST | `/api/v1/auth/login` | public | Access + refresh tokens (5 attempts/min/IP) |
| POST | `/api/v1/auth/refresh` | public | Rotate tokens (a refresh token works once) |
| POST | `/api/v1/auth/logout` | public | Delete a refresh token |
| GET | `/api/v1/auth/me` | logged in | Current user |
| GET | `/api/v1/admin/users` | admin | List users |
| PATCH | `/api/v1/admin/users/:id/role` | admin | `{"role":"customer\|staff\|admin"}` |
| GET | `/healthz`, `/readyz` | public | Liveness, and readiness (pings the database, 503 when down) |

## Milestone 2 endpoints: tickets and conversation

| Method | Path | Who | Does |
|---|---|---|---|
| POST | `/api/v1/tickets` | customer | Raise a ticket (`subject`, `body`) -> 201 |
| GET | `/api/v1/tickets` | logged in | Customers: their own. Staff: the queue, sorted urgent -> low then oldest first; filters `status`, `priority`, `category`, `assignee=me`; paging `page` (default 1), `limit` (default 20, max 100). Returns `{items, page, limit, total}` |
| GET | `/api/v1/tickets/:id` | owner or staff | Ticket with messages (internal notes and staff-only fields are never sent to customers) |
| POST | `/api/v1/tickets/:id/messages` | owner or staff | Reply; staff may send `"internal": true` |
| PATCH | `/api/v1/tickets/:id` | staff (a customer may only close their own) | `status`, `priority`, `category`, `assignee_id` (0 unassigns) |

Another customer's ticket answers **404**, not 403, so ticket IDs cannot be guessed.

| Status | Rule |
|---|---|
| open | New ticket |
| waiting_customer | Set by a staff reply (which also sets `first_reply_at`, once) |
| open (again) | A customer reply on `waiting_customer` or `resolved` |
| resolved | Set by staff; sets `resolved_at`, cleared when the ticket leaves `resolved` |
| closed | Staff, or the customer on their own ticket; no more public replies (409); staff may still add internal notes |

## Milestone 3: knowledge base and the triage agent

| Method | Path | Who | Does |
|---|---|---|---|
| GET | `/api/v1/kb` | staff, admin | List articles by title; `?search=` uses full-text search, best match first |
| GET | `/api/v1/kb/:id` | staff, admin | One article |
| POST, PUT, DELETE | `/api/v1/kb`, `/api/v1/kb/:id` | admin | Manage articles |

**Search without embeddings.** PostgreSQL full-text search (`to_tsvector` + a GIN index, migration `0003`). The text to search (from a person or from the model) is reduced to letters and digits and OR-ed, so a long sentence still finds something and nothing can inject query syntax. Results are ranked with `ts_rank`.

**The agent** (`internal/ai`, `internal/triage`). `ai.Client` is a small OpenAI-compatible client (Ollama, OpenAI, Gemini: only `LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL` change). `ai.Agent` is the loop: send messages and tools, run the tool calls the model asks for, send the results back, stop when the model answers in plain text. `triage.Run` gives it four tools:

| Tool | Reads or writes | Returns |
|---|---|---|
| `search_similar_tickets(query)` | resolved tickets | up to 5: id, subject, category and how staff answered (never the other customer's text) |
| `search_kb(query)` | knowledge base | up to 5 articles, trimmed |
| `set_triage(category, priority)` | the draft, in memory | `saved`, or an error listing the valid values (the model can correct itself) |
| `draft_reply(reply)` | the draft, in memory | `saved` |

Safety rules: tools are read-only searches plus writes to a draft; at most 8 model calls per ticket; the ticket is wrapped in `<ticket>` tags with `<` and `>` escaped; a run that did not call both `set_triage` and `draft_reply` is a failure, never a half-finished draft; a test pins the exact tool list, so adding a tool is a deliberate decision.

**Try it** (needs a running model, see below). It saves nothing:

```bash
go run ./cmd/seed                                    # demo users, 8 articles, 10 resolved tickets
go run ./cmd/triage -subject "Password reset email never arrives" -body "I asked three times, nothing comes."
go run ./cmd/triage -ticket 3
```

Ollama: `ollama pull llama3.1:8b` (or point `LLM_BASE_URL` at a hosted API).

Tried with `llama3.1:8b` on a CPU-only laptop: the model first skipped the searches and wrote its draft as plain text, so the agent now (a) makes `set_triage` and `draft_reply` refuse until a search has been done, and (b) reminds a model that finished without calling them (at most twice). The run then searched, corrected two bad tool calls from the error text, and produced `account` / `high` with a reply quoting the knowledge base, in 8 model calls (the limit) and about 5 minutes. A CPU model is slow, so set `TRIAGE_TIMEOUT` (for example `10m`); a hosted model needs seconds.
- `LLM_TIMEOUT` (default `120s`): limit for a single model call. A CPU-only 8B model needs more (try `300s`).

## Milestone 4: background triage and review

```
POST /tickets ──► save ticket (triage_status = pending) ──► pool.Enqueue(id) ──► 201 at once
                                                                  │  (in the background)
                          worker: load ticket → agent (timeout) → save AIDraft (pending_review) / mark triage failed
staff: GET /tickets/:id/ai-draft ──► edit ──► POST .../approve  (one transaction)
```

| Method | Path | Who | Does |
|---|---|---|---|
| GET | `/api/v1/tickets/:id/ai-draft` | staff, admin | Latest AI draft (category, priority, reply, summary, model, steps); 404 if none yet |
| POST | `/api/v1/tickets/:id/ai-draft/approve` | staff, admin | Optional `{"reply": "edited"}`. In **one transaction**: posts the reply **as the staff member**, applies the suggested category and priority, sets `waiting_customer` (and `first_reply_at` if empty), marks the draft approved |
| POST | `/api/v1/tickets/:id/ai-draft/reject` | staff, admin | Optional `{"reason": "..."}`; the ticket is not changed |
| POST | `/api/v1/tickets/:id/triage` | staff, admin | Re-run triage (for example after a failure) -> 202 |
| GET | `/api/v1/admin/stats` | admin | Tickets by status, average first-response time (s), drafts by status, **approval rate** (approved / reviewed), triage by status |

Customers get **403** on every draft endpoint, and the customer's ticket view never contains draft data.

**No ticket is ever lost.** The database is the source of truth: a ticket is saved as `pending` *before* it is queued. The in-memory queue (100 jobs) is only a convenience:

- queue full -> `Enqueue` returns false instead of blocking; the ticket stays `pending`;
- restart -> `pool.Resume` queues every `pending` ticket at startup;
- shutdown -> the server stops first, then the pool: the running ticket may finish within a grace period, queued and interrupted tickets simply stay `pending` (an interrupted run is *not* marked failed, since it is not the ticket's fault);
- a panic in a worker marks that ticket failed and the worker carries on;
- a second draft supersedes an unreviewed older one, so only the latest can be approved;
- a draft is approved or rejected exactly once (row lock + status check, tested with 8 racing approvals).

Settings: `TRIAGE_WORKERS` (default 2; keep 1-2 with a local model) and `TRIAGE_TIMEOUT` (default 90s per ticket).

Every error has one shape: `{"code":"...","message":"...","details":{...}}`.

## Design notes

- Layers: handler → service → repository; interfaces sit at the boundaries (`service` defines what it needs from storage).
- Schema is plain SQL in `migrations/`, embedded in the binary and applied at startup in one transaction under an advisory lock.
- Passwords: bcrypt cost 12. Access tokens: JWT HS256, 15 minutes. Refresh tokens: random, stored as SHA-256 hashes, single use.
- Settings come only from the environment (`.env.example` lists them all); a weak `JWT_SECRET` stops startup.

## Tests

```bash
go test ./...          # needs PostgreSQL via TEST_DATABASE_URL (skipped without it)
go test -short ./...   # no database
```
