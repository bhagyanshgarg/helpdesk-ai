package handler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

func draftPath(id uint, suffix string) string { return ticketPath(id, "/ai-draft"+suffix) }

// waitDraft polls as staff until the background triage has saved a draft.
func (e *testEnv) waitDraft(t *testing.T, staff account, ticketID uint) model.AIDraft {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if rec := serveAs(e.r, staff.Token, "GET", draftPath(ticketID, ""), ""); rec.Code == 200 {
			return decodeJSON[model.AIDraft](t, rec)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no AI draft for ticket %d after 10s", ticketID)
	return model.AIDraft{}
}

func (e *testEnv) triageStatus(t *testing.T, staff account, id uint) string {
	t.Helper()
	return decodeJSON[service.TicketDetail](t, serveAs(e.r, staff.Token, "GET", ticketPath(id, ""), "")).TriageStatus
}

// waitTriage polls until the ticket's triage_status is the wanted one.
func (e *testEnv) waitTriage(t *testing.T, staff account, id uint, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.triageStatus(t, staff, id) != want {
		if time.Now().After(deadline) {
			t.Fatalf("ticket %d never reached triage_status %q (is %q)", id, want, e.triageStatus(t, staff, id))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTicketIsTriagedInTheBackgroundThenStaffApproves(t *testing.T) {
	e := newEnv(t)
	asha, bela := e.customer(t, "Asha"), e.customer(t, "Bela")
	ravi := e.staff(t, "Ravi")

	// The customer gets the 201 at once; the model has not even been asked yet.
	id := e.raise(t, asha, "Password reset email never arrives")
	draft := e.waitDraft(t, ravi, id)
	if draft.Status != model.DraftPending || draft.SuggestedCategory != "account" || draft.SuggestedPriority != "high" ||
		draft.Model != "fake-model" || draft.Steps != 2 || !strings.Contains(draft.Reply, "spam") || draft.Summary == "" {
		t.Fatalf("draft = %+v", draft)
	}
	if got := e.triageStatus(t, ravi, id); got != "done" {
		t.Errorf("triage_status = %q, want done", got)
	}
	// Nothing has been sent or changed by the AI itself.
	before := decodeJSON[service.TicketDetail](t, serveAs(e.r, asha.Token, "GET", ticketPath(id, ""), ""))
	if len(before.Messages) != 0 || before.Status != "open" || before.Category != "other" || before.Priority != "medium" {
		t.Fatalf("the AI must not touch the ticket before approval: %+v", before)
	}

	// Customers (even the owner) and anonymous callers cannot reach any draft endpoint.
	for _, tc := range []struct {
		name, token string
		want        int
	}{{"owner", asha.Token, 403}, {"other customer", bela.Token, 403}, {"anonymous", "", 401}} {
		for _, req := range [][2]string{{"GET", draftPath(id, "")}, {"POST", draftPath(id, "/approve")}, {"POST", draftPath(id, "/reject")}, {"POST", ticketPath(id, "/triage")}} {
			if rec := serveAs(e.r, tc.token, req[0], req[1], `{}`); rec.Code != tc.want {
				t.Errorf("%s %s %s = %d, want %d", tc.name, req[0], req[1], rec.Code, tc.want)
			}
		}
	}

	// Staff edit one sentence and approve: it is posted as Ravi's message.
	rec := serveAs(e.r, ravi.Token, "POST", draftPath(id, "/approve"), `{"reply":"Hi Asha, check your spam folder; I also sent a fresh link."}`)
	if rec.Code != 200 {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body.String())
	}
	msg := decodeJSON[model.Message](t, rec)
	if msg.AuthorID != ravi.ID || msg.Internal || msg.Body != "Hi Asha, check your spam folder; I also sent a fresh link." {
		t.Errorf("posted message = %+v, want Ravi's edited reply", msg)
	}
	after := decodeJSON[service.TicketDetail](t, serveAs(e.r, asha.Token, "GET", ticketPath(id, ""), ""))
	if after.Status != "waiting_customer" || after.Category != "account" || after.Priority != "high" || after.FirstReplyAt == nil ||
		len(after.Messages) != 1 || after.Messages[0].AuthorID != ravi.ID {
		t.Fatalf("ticket after approval = %+v", after)
	}
	if body := serveAs(e.r, asha.Token, "GET", ticketPath(id, ""), "").Body.String(); strings.Contains(body, "pending_review") || strings.Contains(body, "fake-model") || strings.Contains(body, "summary") {
		t.Errorf("the customer's view leaks the AI draft: %s", body)
	}
	if d := decodeJSON[model.AIDraft](t, serveAs(e.r, ravi.Token, "GET", draftPath(id, ""), "")); d.Status != model.DraftApproved || d.ReviewedBy == nil || *d.ReviewedBy != ravi.ID {
		t.Errorf("draft after approval = %+v", d)
	}

	// A reviewed draft cannot be reviewed again.
	for _, path := range []string{draftPath(id, "/approve"), draftPath(id, "/reject")} {
		if rec := serveAs(e.r, ravi.Token, "POST", path, `{}`); rec.Code != 409 || errCode(rec) != "CONFLICT" {
			t.Errorf("second review %s = %d %s, want 409 CONFLICT", path, rec.Code, rec.Body.String())
		}
	}
	if n := len(decodeJSON[service.TicketDetail](t, serveAs(e.r, ravi.Token, "GET", ticketPath(id, ""), "")).Messages); n != 1 {
		t.Errorf("the reply was posted %d times, want once", n)
	}
}

func TestApproveWithoutABodyPostsTheDraftAsWritten(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	id := e.raise(t, asha, "Reset")
	draft := e.waitDraft(t, ravi, id)
	rec := serveAs(e.r, ravi.Token, "POST", draftPath(id, "/approve"), "")
	if rec.Code != 200 || decodeJSON[model.Message](t, rec).Body != draft.Reply {
		t.Fatalf("approve = %d %s, want the draft reply as written", rec.Code, rec.Body.String())
	}
}

func TestRejectingADraftChangesNothingOnTheTicket(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	id := e.raise(t, asha, "Reset")
	e.waitDraft(t, ravi, id)

	rec := serveAs(e.r, ravi.Token, "POST", draftPath(id, "/reject"), `{"reason":"Wrong category"}`)
	d := decodeJSON[model.AIDraft](t, rec)
	if rec.Code != 200 || d.Status != model.DraftRejected || d.ReviewNote != "Wrong category" || d.ReviewedBy == nil || *d.ReviewedBy != ravi.ID {
		t.Fatalf("reject = %d %+v", rec.Code, d)
	}
	tk := decodeJSON[service.TicketDetail](t, serveAs(e.r, ravi.Token, "GET", ticketPath(id, ""), ""))
	if tk.Status != "open" || tk.Category != "other" || len(tk.Messages) != 0 {
		t.Errorf("rejecting must not change the ticket: %+v", tk)
	}
	if rec := serveAs(e.r, ravi.Token, "POST", draftPath(id, "/approve"), `{}`); rec.Code != 409 {
		t.Errorf("approving a rejected draft = %d, want 409", rec.Code)
	}
}

func TestDraftEndpointEdgeCases(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	e.llm.fail.Store(true) // no draft will ever exist for this ticket
	noDraft := e.raise(t, asha, "No draft here")
	e.waitTriage(t, ravi, noDraft, "failed") // the worker has finished with it before the model comes back
	e.llm.fail.Store(false)
	closedID := e.raise(t, asha, "Closed one")
	e.waitDraft(t, ravi, closedID)
	serveAs(e.r, asha.Token, "PATCH", ticketPath(closedID, ""), `{"status":"closed"}`)

	for _, tc := range []struct {
		name, method, path, body string
		want                     int
		code                     string
	}{
		{"no draft yet: get", "GET", draftPath(noDraft, ""), "", 404, "NOT_FOUND"},
		{"no draft yet: approve", "POST", draftPath(noDraft, "/approve"), `{}`, 404, "NOT_FOUND"},
		{"no draft yet: reject", "POST", draftPath(noDraft, "/reject"), `{}`, 404, "NOT_FOUND"},
		{"unknown ticket", "GET", draftPath(9999, ""), "", 404, "NOT_FOUND"},
		{"bad id", "GET", "/api/v1/tickets/abc/ai-draft", "", 400, "VALIDATION_FAILED"},
		{"approve on a closed ticket", "POST", draftPath(closedID, "/approve"), `{}`, 409, "CONFLICT"},
		{"reply too long", "POST", draftPath(closedID, "/approve"), `{"reply":"` + strings.Repeat("a", 10001) + `"}`, 400, "VALIDATION_FAILED"},
		{"reason too long", "POST", draftPath(closedID, "/reject"), `{"reason":"` + strings.Repeat("a", 1001) + `"}`, 400, "VALIDATION_FAILED"},
		{"malformed body", "POST", draftPath(closedID, "/approve"), `{`, 400, "VALIDATION_FAILED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveAs(e.r, ravi.Token, tc.method, tc.path, tc.body)
			if rec.Code != tc.want || errCode(rec) != tc.code {
				t.Fatalf("%s %s = %d %s, want %d %s", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want, tc.code)
			}
		})
	}
}

func TestFailedTriageCanBeRerun(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	e.llm.fail.Store(true)
	id := e.raise(t, asha, "Reset")
	e.waitTriage(t, ravi, id, "failed")
	if rec := serveAs(e.r, ravi.Token, "GET", draftPath(id, ""), ""); rec.Code != 404 {
		t.Fatalf("a failed triage must leave no draft, got %d", rec.Code)
	}

	e.llm.fail.Store(false) // the model is back
	rec := serveAs(e.r, ravi.Token, "POST", ticketPath(id, "/triage"), "")
	if rec.Code != 202 || decodeJSON[service.TicketView](t, rec).TriageStatus != "pending" {
		t.Fatalf("re-run = %d %s, want 202 and pending", rec.Code, rec.Body.String())
	}
	e.waitDraft(t, ravi, id)
	if got := e.triageStatus(t, ravi, id); got != "done" {
		t.Errorf("triage_status after the re-run = %q", got)
	}
	if rec := serveAs(e.r, ravi.Token, "POST", ticketPath(9999, "/triage"), ""); rec.Code != 404 {
		t.Errorf("re-run on an unknown ticket = %d, want 404", rec.Code)
	}
}

func TestRerunSupersedesTheOldDraft(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	id := e.raise(t, asha, "Reset")
	first := e.waitDraft(t, ravi, id)
	serveAs(e.r, ravi.Token, "POST", ticketPath(id, "/triage"), "")
	deadline := time.Now().Add(10 * time.Second)
	var second model.AIDraft
	for second.ID == 0 || second.ID == first.ID {
		if time.Now().After(deadline) {
			t.Fatal("no second draft")
		}
		time.Sleep(10 * time.Millisecond)
		second = decodeJSON[model.AIDraft](t, serveAs(e.r, ravi.Token, "GET", draftPath(id, ""), ""))
	}
	var old model.AIDraft
	if err := e.db.First(&old, first.ID).Error; err != nil || old.Status != model.DraftRejected {
		t.Errorf("the first draft is %+v (%v); an unreviewed older draft must be superseded", old, err)
	}
	if second.Status != model.DraftPending {
		t.Errorf("the latest draft = %+v, want pending_review", second)
	}
}

// The customer must not wait for the model.
func TestRaisingATicketReturnsBeforeTheModelAnswers(t *testing.T) {
	e := newEnv(t)
	e.llm.gate = make(chan struct{}) // the model is stuck until we say so
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")

	start := time.Now()
	id := e.raise(t, asha, "Reset")
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("POST /tickets took %v with the model blocked", took)
	}
	if rec := serveAs(e.r, ravi.Token, "GET", draftPath(id, ""), ""); rec.Code != 404 {
		t.Fatalf("draft exists while the model is blocked: %d", rec.Code)
	}
	if got := e.triageStatus(t, ravi, id); got != "pending" {
		t.Errorf("triage_status = %q while the model is blocked, want pending", got)
	}
	close(e.llm.gate)
	e.waitDraft(t, ravi, id)
}

// A restart loses the in-memory queue; the database still knows.
func TestResumePicksUpTicketsThatWerePendingAtStartup(t *testing.T) {
	e := newEnv(t)
	asha, ravi := e.customer(t, "Asha"), e.staff(t, "Ravi")
	var ids []uint
	for i := 0; i < 3; i++ { // saved as pending but never queued, as after a crash
		tk := model.Ticket{Subject: fmt.Sprintf("Lost %d", i), Body: "b", CustomerID: asha.ID, Status: "open", Priority: "medium", Category: "other", TriageStatus: model.TriagePending}
		if err := e.db.Create(&tk).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tk.ID)
	}
	if err := e.pool.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		e.waitDraft(t, ravi, id)
	}
}

func TestAdminStats(t *testing.T) {
	e := newEnv(t)
	asha, ravi, meera := e.customer(t, "Asha"), e.staff(t, "Ravi"), e.admin(t, "Meera")
	stats := func() model.Stats {
		rec := serveAs(e.r, meera.Token, "GET", "/api/v1/admin/stats", "")
		if rec.Code != 200 {
			t.Fatalf("stats = %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON[model.Stats](t, rec)
	}
	if rec := serveAs(e.r, ravi.Token, "GET", "/api/v1/admin/stats", ""); rec.Code != 403 {
		t.Errorf("staff reading stats = %d, want 403", rec.Code)
	}
	if rec := serveAs(e.r, asha.Token, "GET", "/api/v1/admin/stats", ""); rec.Code != 403 {
		t.Errorf("customer reading stats = %d, want 403", rec.Code)
	}
	if rec := serve(e.r, "GET", "/api/v1/admin/stats", ""); rec.Code != 401 {
		t.Errorf("anonymous reading stats = %d, want 401", rec.Code)
	}

	empty := stats()
	if len(empty.TicketsByStatus) != 5 || empty.AvgFirstResponseSeconds != nil || empty.Drafts.ApprovalRate != nil {
		t.Fatalf("empty stats = %+v; every status is present, averages and rates are null", empty)
	}

	a, b, c := e.raise(t, asha, "one"), e.raise(t, asha, "two"), e.raise(t, asha, "three")
	for _, id := range []uint{a, b, c} {
		e.waitDraft(t, ravi, id)
	}
	serveAs(e.r, ravi.Token, "POST", draftPath(a, "/approve"), `{}`)
	serveAs(e.r, ravi.Token, "POST", draftPath(b, "/reject"), `{}`)

	st := stats()
	if st.TicketsByStatus["open"] != 2 || st.TicketsByStatus["waiting_customer"] != 1 {
		t.Errorf("tickets_by_status = %v", st.TicketsByStatus)
	}
	if st.Drafts.Approved != 1 || st.Drafts.Rejected != 1 || st.Drafts.Pending != 1 || st.Drafts.ApprovalRate == nil || *st.Drafts.ApprovalRate != 0.5 {
		t.Errorf("drafts = %+v, want 1 approved, 1 rejected, 1 pending and a rate of 0.5", st.Drafts)
	}
	if st.AvgFirstResponseSeconds == nil || *st.AvgFirstResponseSeconds < 0 {
		t.Errorf("avg first response = %v, want a number after a staff reply", st.AvgFirstResponseSeconds)
	}
	if st.TriageByStatus["done"] != 3 {
		t.Errorf("triage_by_status = %v", st.TriageByStatus)
	}
}
