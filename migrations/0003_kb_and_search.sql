CREATE TABLE kb_articles (
    id         BIGSERIAL PRIMARY KEY,
    title      VARCHAR(200) NOT NULL,
    body       TEXT         NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT now()
);

-- Full-text search without any extra service. The expressions must match the
-- ones used in the queries (internal/repository/search.go) for the indexes to be used.
CREATE INDEX kb_articles_fts ON kb_articles USING GIN (to_tsvector('english', title || ' ' || body));
CREATE INDEX tickets_fts ON tickets USING GIN (to_tsvector('english', subject || ' ' || body));
