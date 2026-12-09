CREATE TABLE tickets (
    id            BIGSERIAL PRIMARY KEY,
    subject       VARCHAR(200) NOT NULL,
    body          TEXT         NOT NULL,
    status        VARCHAR(20)  NOT NULL DEFAULT 'open'
                  CHECK (status IN ('open', 'in_progress', 'waiting_customer', 'resolved', 'closed')),
    priority      VARCHAR(10)  NOT NULL DEFAULT 'medium' CHECK (priority IN ('low', 'medium', 'high', 'urgent')),
    category      VARCHAR(20)  NOT NULL DEFAULT 'other' CHECK (category IN ('billing', 'technical', 'account', 'other')),
    customer_id   BIGINT       NOT NULL REFERENCES users (id),
    assignee_id   BIGINT       REFERENCES users (id) ON DELETE SET NULL,
    triage_status VARCHAR(10)  NOT NULL DEFAULT 'pending' CHECK (triage_status IN ('pending', 'done', 'failed')),
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    first_reply_at TIMESTAMPTZ,
    resolved_at   TIMESTAMPTZ
);
CREATE INDEX tickets_status ON tickets (status);
CREATE INDEX tickets_priority ON tickets (priority);
CREATE INDEX tickets_customer_id ON tickets (customer_id);
CREATE INDEX tickets_assignee_id ON tickets (assignee_id);
CREATE INDEX tickets_triage_status ON tickets (triage_status) WHERE triage_status = 'pending';

CREATE TABLE messages (
    id         BIGSERIAL PRIMARY KEY,
    ticket_id  BIGINT      NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    author_id  BIGINT      NOT NULL REFERENCES users (id),
    body       TEXT        NOT NULL,
    internal   BOOLEAN     NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX messages_ticket_id ON messages (ticket_id);
