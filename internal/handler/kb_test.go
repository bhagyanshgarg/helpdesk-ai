package handler

import (
	"fmt"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

func TestKnowledgeBaseEndpointMatrix(t *testing.T) {
	e := newEnv(t)
	asha := e.customer(t, "Asha")
	ravi := e.staff(t, "Ravi")
	meera := e.admin(t, "Meera")

	created := serveAs(e.r, meera.Token, "POST", "/api/v1/kb", `{"title":"Password reset","body":"Reset emails can land in spam."}`)
	if created.Code != 201 {
		t.Fatalf("setup create = %d %s", created.Code, created.Body.String())
	}
	id := decodeJSON[model.KBArticle](t, created).ID
	one := fmt.Sprintf("/api/v1/kb/%d", id)
	good := `{"title":"Password reset v2","body":"Check the spam folder."}`

	tests := []struct {
		name         string
		token        string
		method, path string
		body         string
		want         int
		code         string
	}{
		{"admin lists", meera.Token, "GET", "/api/v1/kb", "", 200, ""},
		{"staff lists", ravi.Token, "GET", "/api/v1/kb", "", 200, ""},
		{"staff searches", ravi.Token, "GET", "/api/v1/kb?search=spam+reset", "", 200, ""},
		{"customer cannot list", asha.Token, "GET", "/api/v1/kb", "", 403, "FORBIDDEN"},
		{"anonymous cannot list", "", "GET", "/api/v1/kb", "", 401, "UNAUTHORIZED"},
		{"staff reads one", ravi.Token, "GET", one, "", 200, ""},
		{"customer cannot read one", asha.Token, "GET", one, "", 403, "FORBIDDEN"},
		{"unknown article", ravi.Token, "GET", "/api/v1/kb/9999", "", 404, "NOT_FOUND"},
		{"bad id", ravi.Token, "GET", "/api/v1/kb/abc", "", 400, "VALIDATION_FAILED"},
		{"admin creates", meera.Token, "POST", "/api/v1/kb", good, 201, ""},
		{"staff cannot create", ravi.Token, "POST", "/api/v1/kb", good, 403, "FORBIDDEN"},
		{"customer cannot create", asha.Token, "POST", "/api/v1/kb", good, 403, "FORBIDDEN"},
		{"create without title", meera.Token, "POST", "/api/v1/kb", `{"body":"x"}`, 400, "VALIDATION_FAILED"},
		{"create whitespace body", meera.Token, "POST", "/api/v1/kb", `{"title":"t","body":"   "}`, 400, "VALIDATION_FAILED"},
		{"admin updates", meera.Token, "PUT", one, good, 200, ""},
		{"staff cannot update", ravi.Token, "PUT", one, good, 403, "FORBIDDEN"},
		{"update unknown", meera.Token, "PUT", "/api/v1/kb/9999", good, 404, "NOT_FOUND"},
		{"update invalid", meera.Token, "PUT", one, `{"title":""}`, 400, "VALIDATION_FAILED"},
		{"staff cannot delete", ravi.Token, "DELETE", one, "", 403, "FORBIDDEN"},
		{"anonymous cannot delete", "", "DELETE", one, "", 401, "UNAUTHORIZED"},
		{"admin deletes", meera.Token, "DELETE", one, "", 204, ""},
		{"delete again", meera.Token, "DELETE", one, "", 404, "NOT_FOUND"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveAs(e.r, tc.token, tc.method, tc.path, tc.body)
			if rec.Code != tc.want || errCode(rec) != tc.code {
				t.Fatalf("%s %s = %d %s, want %d %q", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want, tc.code)
			}
		})
	}
}

func TestKnowledgeBaseSearchOverHTTP(t *testing.T) {
	e := newEnv(t)
	meera := e.admin(t, "Meera")
	for _, a := range []string{`{"title":"Password reset","body":"Reset emails can land in spam."}`, `{"title":"Refund policy","body":"Refunds take 14 days."}`} {
		if rec := serveAs(e.r, meera.Token, "POST", "/api/v1/kb", a); rec.Code != 201 {
			t.Fatal(rec.Body.String())
		}
	}
	hits := decodeJSON[[]model.KBArticle](t, serveAs(e.r, meera.Token, "GET", "/api/v1/kb?search=refund", ""))
	if len(hits) != 1 || hits[0].Title != "Refund policy" {
		t.Errorf("search = %+v", hits)
	}
	if all := decodeJSON[[]model.KBArticle](t, serveAs(e.r, meera.Token, "GET", "/api/v1/kb", "")); len(all) != 2 {
		t.Errorf("list = %+v", all)
	}
	if hits := decodeJSON[[]model.KBArticle](t, serveAs(e.r, meera.Token, "GET", "/api/v1/kb?search='%3B+DROP+TABLE+kb_articles%3B--", "")); len(hits) != 0 {
		t.Errorf("hostile search = %+v", hits)
	}
}
