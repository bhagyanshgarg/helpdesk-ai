# helpdesk-ai

HelpDesk AI: a support-ticket API where an AI agent triages every new ticket and drafts a reply that a staff member reviews before it is sent. Built in five milestones; this README grows with them.

## Run it (so far)

```bash
cp .env.example .env              # then edit JWT_SECRET
# PostgreSQL: any server works; with Docker:
docker run -d --name helpdesk-pg -e POSTGRES_USER=helpdesk -e POSTGRES_PASSWORD=helpdesk -e POSTGRES_DB=helpdesk -p 5432:5432 postgres:16
go run ./cmd/seed                 # applies migrations, creates admin@helpdesk.local / Password123!
go run ./cmd/api
```

Set `DATABASE_URL` in `.env` to match your database (the example uses port 5433).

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
