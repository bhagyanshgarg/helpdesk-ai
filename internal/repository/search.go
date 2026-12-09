package repository

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

// SearchRepo is the read-only search the triage agent uses: PostgreSQL
// full-text search, no embeddings and no extra service.
type SearchRepo struct{ db *gorm.DB }

func NewSearchRepo(db *gorm.DB) *SearchRepo { return &SearchRepo{db: db} }

const (
	ticketVector  = "to_tsvector('english', subject || ' ' || body)"
	kbVector      = "to_tsvector('english', title || ' ' || body)"
	maxResolution = 600
)

var wordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

// orQuery turns free text (from a customer or from the model) into a tsquery
// that matches ANY of its words. plainto_tsquery would need ALL of them, which
// finds nothing for a long sentence. Only letters and digits survive, so the
// text can never inject tsquery syntax, and the result is still passed as a
// query parameter.
func orQuery(text string) string {
	seen := map[string]bool{}
	var words []string
	for _, w := range wordRE.FindAllString(strings.ToLower(text), -1) {
		if utf8.RuneCountInString(w) < 2 || seen[w] {
			continue
		}
		seen[w] = true
		words = append(words, w)
		if len(words) == 12 {
			break
		}
	}
	return strings.Join(words, " | ")
}

// SimilarResolved returns up to limit resolved or closed tickets that match,
// best match first, with how staff answered them.
func (r *SearchRepo) SimilarResolved(ctx context.Context, text string, limit int) ([]model.SimilarTicket, error) {
	q := orQuery(text)
	if q == "" {
		return []model.SimilarTicket{}, nil
	}
	out := []model.SimilarTicket{}
	err := r.db.WithContext(ctx).Raw(`
		SELECT t.id, t.subject, t.category,
		       COALESCE((SELECT m.body FROM messages m JOIN users u ON u.id = m.author_id
		                 WHERE m.ticket_id = t.id AND NOT m.internal AND u.role IN ('staff', 'admin')
		                 ORDER BY m.id DESC LIMIT 1), '') AS resolution
		FROM tickets t
		WHERE t.status IN ('resolved', 'closed')
		  AND `+ticketVector+` @@ to_tsquery('english', ?)
		ORDER BY ts_rank(`+ticketVector+`, to_tsquery('english', ?)) DESC, t.updated_at DESC
		LIMIT ?`, q, q, limit).Scan(&out).Error
	for i := range out {
		out[i].Resolution = truncate(out[i].Resolution, maxResolution)
	}
	return out, err
}

// SearchKB returns up to limit knowledge-base articles, best match first.
func (r *SearchRepo) SearchKB(ctx context.Context, text string, limit int) ([]model.KBArticle, error) {
	return searchKB(ctx, r.db, text, limit)
}

func searchKB(ctx context.Context, db *gorm.DB, text string, limit int) ([]model.KBArticle, error) {
	q := orQuery(text)
	if q == "" {
		return []model.KBArticle{}, nil
	}
	out := []model.KBArticle{}
	err := db.WithContext(ctx).
		Where(kbVector+" @@ to_tsquery('english', ?)", q).
		Order(gorm.Expr("ts_rank("+kbVector+", to_tsquery('english', ?)) DESC, id", q)).
		Limit(limit).Find(&out).Error
	return out, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
