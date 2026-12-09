package handler

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

// raise has a customer open a ticket over HTTP and returns its ID.
func (e *testEnv) raise(t *testing.T, who account, subject string) uint {
	t.Helper()
	body := fmt.Sprintf(`{"subject":%q,"body":"details of %s"}`, subject, subject)
	rec := serveAs(e.r, who.Token, "POST", "/api/v1/tickets", body)
	if rec.Code != 201 {
		t.Fatalf("raise %q = %d %s", subject, rec.Code, rec.Body.String())
	}
	return decodeJSON[service.TicketView](t, rec).ID
}

func ticketPath(id uint, suffix string) string {
	return fmt.Sprintf("/api/v1/tickets/%d%s", id, suffix)
}

func TestTicketEndpointMatrix(t *testing.T) {
	e := newEnv(t)
	asha, bela := e.customer(t, "Asha"), e.customer(t, "Bela")
	ravi := e.staff(t, "Ravi")
	id := e.raise(t, asha, "Password reset email never arrives")
	own, other := ticketPath(id, ""), ticketPath(id+1000, "")

	tests := []struct {
		name         string
		token        string
		method, path string
		body         string
		want         int
		code         string
	}{
		// POST /tickets
		{"raise ok", asha.Token, "POST", "/api/v1/tickets", `{"subject":"Billing question","body":"I was charged twice"}`, 201, ""},
		{"raise without subject", asha.Token, "POST", "/api/v1/tickets", `{"body":"b"}`, 400, "VALIDATION_FAILED"},
		{"raise whitespace subject", asha.Token, "POST", "/api/v1/tickets", `{"subject":"   ","body":"b"}`, 400, "VALIDATION_FAILED"},
		{"raise malformed json", asha.Token, "POST", "/api/v1/tickets", `{`, 400, "VALIDATION_FAILED"},
		{"raise as staff", ravi.Token, "POST", "/api/v1/tickets", `{"subject":"s","body":"b"}`, 403, "FORBIDDEN"},
		{"raise anonymous", "", "POST", "/api/v1/tickets", `{"subject":"s","body":"b"}`, 401, "UNAUTHORIZED"},
		// GET /tickets
		{"customer list", asha.Token, "GET", "/api/v1/tickets", "", 200, ""},
		{"staff queue", ravi.Token, "GET", "/api/v1/tickets?status=open&priority=medium&category=other&assignee=me&page=1&limit=10", "", 200, ""},
		{"queue bad status", ravi.Token, "GET", "/api/v1/tickets?status=nope", "", 400, "VALIDATION_FAILED"},
		{"queue limit too big", ravi.Token, "GET", "/api/v1/tickets?limit=500", "", 400, "VALIDATION_FAILED"},
		{"queue page not a number", ravi.Token, "GET", "/api/v1/tickets?page=abc", "", 400, "VALIDATION_FAILED"},
		{"list anonymous", "", "GET", "/api/v1/tickets", "", 401, "UNAUTHORIZED"},
		// GET /tickets/:id
		{"owner reads", asha.Token, "GET", own, "", 200, ""},
		{"staff reads", ravi.Token, "GET", own, "", 200, ""},
		{"other customer gets 404 not 403", bela.Token, "GET", own, "", 404, "NOT_FOUND"},
		{"unknown ticket", ravi.Token, "GET", other, "", 404, "NOT_FOUND"},
		{"bad id", ravi.Token, "GET", "/api/v1/tickets/abc", "", 400, "VALIDATION_FAILED"},
		{"read anonymous", "", "GET", own, "", 401, "UNAUTHORIZED"},
		// POST /tickets/:id/messages
		{"owner replies", asha.Token, "POST", ticketPath(id, "/messages"), `{"body":"Still nothing"}`, 201, ""},
		{"staff replies", ravi.Token, "POST", ticketPath(id, "/messages"), `{"body":"Check your spam folder"}`, 201, ""},
		{"staff note", ravi.Token, "POST", ticketPath(id, "/messages"), `{"body":"VIP customer","internal":true}`, 201, ""},
		{"customer note", asha.Token, "POST", ticketPath(id, "/messages"), `{"body":"x","internal":true}`, 403, "FORBIDDEN"},
		{"other customer replies", bela.Token, "POST", ticketPath(id, "/messages"), `{"body":"x"}`, 404, "NOT_FOUND"},
		{"empty reply", asha.Token, "POST", ticketPath(id, "/messages"), `{"body":""}`, 400, "VALIDATION_FAILED"},
		{"reply unknown ticket", ravi.Token, "POST", ticketPath(id+1000, "/messages"), `{"body":"x"}`, 404, "NOT_FOUND"},
		{"reply anonymous", "", "POST", ticketPath(id, "/messages"), `{"body":"x"}`, 401, "UNAUTHORIZED"},
		// PATCH /tickets/:id
		{"staff patches", ravi.Token, "PATCH", own, fmt.Sprintf(`{"status":"in_progress","priority":"high","category":"account","assignee_id":%d}`, ravi.ID), 200, ""},
		{"patch bad status", ravi.Token, "PATCH", own, `{"status":"done"}`, 400, "VALIDATION_FAILED"},
		{"patch empty", ravi.Token, "PATCH", own, `{}`, 400, "VALIDATION_FAILED"},
		{"patch assignee is a customer", ravi.Token, "PATCH", own, fmt.Sprintf(`{"assignee_id":%d}`, bela.ID), 400, "VALIDATION_FAILED"},
		{"customer changes priority", asha.Token, "PATCH", own, `{"priority":"urgent"}`, 403, "FORBIDDEN"},
		{"other customer closes", bela.Token, "PATCH", own, `{"status":"closed"}`, 404, "NOT_FOUND"},
		{"patch unknown ticket", ravi.Token, "PATCH", other, `{"status":"closed"}`, 404, "NOT_FOUND"},
		{"patch anonymous", "", "PATCH", own, `{"status":"closed"}`, 401, "UNAUTHORIZED"},
		{"owner closes", asha.Token, "PATCH", own, `{"status":"closed"}`, 200, ""},
		{"reply on closed ticket", asha.Token, "POST", ticketPath(id, "/messages"), `{"body":"too late"}`, 409, "CONFLICT"},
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

func TestCustomerNeverSeesInternalNotesOrStaffFields(t *testing.T) {
	e := newEnv(t)
	asha := e.customer(t, "Asha")
	ravi := e.staff(t, "Ravi")
	id := e.raise(t, asha, "Cannot log in")
	serveAs(e.r, ravi.Token, "POST", ticketPath(id, "/messages"), `{"body":"SECRET internal note","internal":true}`)
	serveAs(e.r, ravi.Token, "POST", ticketPath(id, "/messages"), `{"body":"Public answer"}`)

	rec := serveAs(e.r, asha.Token, "GET", ticketPath(id, ""), "")
	if strings.Contains(rec.Body.String(), "SECRET") || strings.Contains(rec.Body.String(), "triage_status") || strings.Contains(rec.Body.String(), "assignee_id") {
		t.Errorf("customer response leaks staff data: %s", rec.Body.String())
	}
	d := decodeJSON[service.TicketDetail](t, rec)
	if len(d.Messages) != 1 || d.Messages[0].Body != "Public answer" {
		t.Errorf("customer messages = %+v, want only the public reply", d.Messages)
	}
	d = decodeJSON[service.TicketDetail](t, serveAs(e.r, ravi.Token, "GET", ticketPath(id, ""), ""))
	if len(d.Messages) != 2 || d.TriageStatus != model.TriagePending {
		t.Errorf("staff view = %+v, want 2 messages and triage_status", d)
	}
	// The list view hides staff fields too.
	if body := serveAs(e.r, asha.Token, "GET", "/api/v1/tickets", "").Body.String(); strings.Contains(body, "triage_status") {
		t.Errorf("customer list leaks triage_status: %s", body)
	}
}

func TestCustomerListShowsOnlyOwnTickets(t *testing.T) {
	e := newEnv(t)
	asha, bela := e.customer(t, "Asha"), e.customer(t, "Bela")
	e.raise(t, asha, "Asha one")
	e.raise(t, asha, "Asha two")
	e.raise(t, bela, "Bela one")
	// Filters in the query string do not widen a customer's scope.
	for _, q := range []string{"", "?status=open", "?assignee=me", "?priority=urgent&category=other"} {
		page := decodeJSON[service.TicketPage](t, serveAs(e.r, asha.Token, "GET", "/api/v1/tickets"+q, ""))
		if page.Total != 2 {
			t.Errorf("customer list%s: total = %d, want 2", q, page.Total)
		}
		for _, it := range page.Items {
			if it.CustomerID != asha.ID {
				t.Errorf("customer list%s returned someone else's ticket %+v", q, it)
			}
		}
	}
}

func TestStaffQueueSortsByPriorityAndFilters(t *testing.T) {
	e := newEnv(t)
	asha := e.customer(t, "Asha")
	ravi, meera := e.staff(t, "Ravi"), e.admin(t, "Meera")
	low := e.raise(t, asha, "low one")
	urgent := e.raise(t, asha, "urgent one")
	high := e.raise(t, asha, "high one")
	medium := e.raise(t, asha, "medium one")
	set := func(id uint, body string) {
		if rec := serveAs(e.r, ravi.Token, "PATCH", ticketPath(id, ""), body); rec.Code != 200 {
			t.Fatalf("patch %d: %d %s", id, rec.Code, rec.Body.String())
		}
	}
	set(low, `{"priority":"low"}`)
	set(urgent, `{"priority":"urgent","category":"billing"}`)
	set(high, fmt.Sprintf(`{"priority":"high","assignee_id":%d,"status":"in_progress"}`, ravi.ID))

	ids := func(q string) []uint {
		page := decodeJSON[service.TicketPage](t, serveAs(e.r, meera.Token, "GET", "/api/v1/tickets"+q, ""))
		out := []uint{}
		for _, it := range page.Items {
			out = append(out, it.ID)
		}
		return out
	}
	eq := func(name string, got, want []uint) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	eq("queue order (urgent, high, medium, low)", ids(""), []uint{urgent, high, medium, low})
	eq("status=in_progress", ids("?status=in_progress"), []uint{high})
	eq("priority=low", ids("?priority=low"), []uint{low})
	eq("category=billing", ids("?category=billing"), []uint{urgent})
	eq("assignee=me for Ravi", func() []uint {
		page := decodeJSON[service.TicketPage](t, serveAs(e.r, ravi.Token, "GET", "/api/v1/tickets?assignee=me", ""))
		return []uint{page.Items[0].ID}
	}(), []uint{high})
	eq("assignee=me for Meera (none)", ids("?assignee=me"), []uint{})

	// Pagination: page size 2, total stays 4.
	p1 := decodeJSON[service.TicketPage](t, serveAs(e.r, ravi.Token, "GET", "/api/v1/tickets?limit=2&page=1", ""))
	p2 := decodeJSON[service.TicketPage](t, serveAs(e.r, ravi.Token, "GET", "/api/v1/tickets?limit=2&page=2", ""))
	p3 := decodeJSON[service.TicketPage](t, serveAs(e.r, ravi.Token, "GET", "/api/v1/tickets?limit=2&page=3", ""))
	if p1.Total != 4 || len(p1.Items) != 2 || len(p2.Items) != 2 || len(p3.Items) != 0 || p1.Items[0].ID != urgent || p2.Items[0].ID != medium {
		t.Errorf("pagination: p1=%+v p2=%+v p3=%+v", p1, p2, p3)
	}
}

func TestConversationStatusFlowOverHTTP(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	id := e.raise(t, asha, "Reset email never arrives")
	status := func() service.TicketView {
		return decodeJSON[service.TicketView](t, serveAs(e.r, ravi.Token, "GET", ticketPath(id, ""), ""))
	}
	say := func(tok, body string) {
		if rec := serveAs(e.r, tok, "POST", ticketPath(id, "/messages"), body); rec.Code != 201 {
			t.Fatalf("say %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if s := status(); s.Status != "open" || s.FirstReplyAt != nil {
		t.Fatalf("new ticket = %+v", s)
	}
	say(ravi.Token, `{"body":"Please check spam"}`)
	if s := status(); s.Status != "waiting_customer" || s.FirstReplyAt == nil {
		t.Fatalf("after staff reply = %+v, want waiting_customer with first_reply_at", s)
	}
	say(asha.Token, `{"body":"That worked, thanks!"}`)
	if s := status(); s.Status != "open" {
		t.Fatalf("after customer reply = %+v, want open", s)
	}
	serveAs(e.r, ravi.Token, "PATCH", ticketPath(id, ""), `{"status":"resolved"}`)
	if s := status(); s.Status != "resolved" || s.ResolvedAt == nil {
		t.Fatalf("after resolving = %+v", s)
	}
	say(asha.Token, `{"body":"It broke again"}`)
	if s := status(); s.Status != "open" || s.ResolvedAt != nil {
		t.Fatalf("customer reopening by replying = %+v, want open and no resolved_at", s)
	}
}
