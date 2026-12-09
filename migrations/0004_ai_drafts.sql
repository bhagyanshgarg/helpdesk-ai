CREATE TABLE ai_drafts (
    id                 BIGSERIAL PRIMARY KEY,
    ticket_id          BIGINT      NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    suggested_category VARCHAR(20),
    suggested_priority VARCHAR(10),
    reply              TEXT,
    summary            TEXT,
    status             VARCHAR(20) NOT NULL DEFAULT 'pending_review'
                       CHECK (status IN ('pending_review', 'approved', 'rejected')),
    reviewed_by        BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    review_note        TEXT,
    model              VARCHAR(100),
    steps              INT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ai_drafts_ticket_id ON ai_drafts (ticket_id, id DESC);
