package main

import "github.com/bhagyanshgarg/helpdesk-ai/internal/model"

type account struct{ Name, Email, Role string }

// Demo accounts; every one uses the -password flag.
var accounts = []account{
	{"Meera (admin)", "admin@helpdesk.local", model.RoleAdmin}, // the -admin-email flag overrides the address
	{"Ravi (staff)", "ravi@helpdesk.local", model.RoleStaff},
	{"Sana (staff)", "sana@helpdesk.local", model.RoleStaff},
	{"Asha (customer)", "asha@example.com", model.RoleCustomer},
	{"Karan (customer)", "karan@example.com", model.RoleCustomer},
}

var articles = []struct{ Title, Body string }{
	{"Password reset emails", "Password reset emails are sent within a few minutes. If one does not arrive, check the spam or junk folder, make sure the address is the one on the account, and request a new link. Reset links expire after 30 minutes. Staff can trigger a fresh reset from the admin console."},
	{"Refund policy", "Refunds are handled by the billing team. Customers can request a refund within 14 days of a charge. Support staff must never promise a refund or a date; they create a billing ticket for review and the billing team replies within 3 business days."},
	{"Duplicate charges", "If a customer sees the same charge twice, one is usually a pending authorisation that drops off within 5 business days. Ask for the last four digits of the card and the dates. If both charges have posted, escalate to billing as high priority."},
	{"Two-factor authentication", "If a customer loses their second factor device, verify identity with the account email and the last invoice number, then staff can reset two-factor authentication. Never disable it based on a chat message alone."},
	{"Login problems", "Login failures are most often a wrong password or a locked account. After 5 failed attempts the account locks for 15 minutes. Ask the customer to wait, then use password reset. Check the status page for outages before investigating further."},
	{"Slow application performance", "Slowness is often caused by browser extensions or an old cached version. Ask for the browser and version, suggest a private window and a hard refresh, and check the status page. Collect a screenshot and the time of the problem before escalating to the technical team."},
	{"Changing the account email", "A customer can change their email in Profile settings after confirming the new address. If they no longer have access to the old mailbox, staff must verify identity first using the last invoice number."},
	{"Invoices and receipts", "Invoices are generated on the first day of each month and are available under Billing in the dashboard. Receipts can be downloaded as PDF. Staff can resend an invoice email but cannot change its contents."},
}

type pastTicket struct {
	Subject, Body, Category, Priority, Reply string
}

// Resolved tickets with a staff reply, so search_similar_tickets has something to find.
var past = []pastTicket{
	{"Cannot reset my password", "I click Forgot password but the email never comes.", "account", "high",
		"Hi, reset emails can land in the spam folder. Please check there and request a new link; links expire after 30 minutes. Let us know if it still does not arrive."},
	{"Reset link says expired", "The password reset link I got says it expired when I click it.", "account", "medium",
		"Hi, reset links are valid for 30 minutes. Please request a new one and open it right away. We have also sent you a fresh link."},
	{"Charged twice this month", "I see two identical charges on my card for the monthly plan.", "billing", "high",
		"Hi, one of the two charges is a pending authorisation that disappears within 5 business days. If both are still there after that, reply here and we will escalate to billing."},
	{"Need an invoice for last quarter", "Where can I download invoices for the last three months?", "billing", "low",
		"Hi, invoices are under Billing in your dashboard and can be downloaded as PDF. We have also emailed you the last three."},
	{"Locked out after wrong password", "My account says it is locked after I mistyped my password.", "account", "medium",
		"Hi, accounts lock for 15 minutes after 5 failed attempts. Please wait and then use Forgot password if you are unsure of it."},
	{"Lost my phone, cannot do two-factor", "I changed phones and cannot get the two-factor code to log in.", "account", "high",
		"Hi, we verified your identity and reset two-factor authentication on your account. Please log in and set it up again on your new phone."},
	{"App is very slow", "Pages take 20 seconds to load since yesterday.", "technical", "medium",
		"Hi, please try a private window and a hard refresh, and disable browser extensions. If it is still slow, send us your browser version and a screenshot."},
	{"Dashboard shows blank page", "After login the dashboard is completely white.", "technical", "high",
		"Hi, this was caused by an old cached version. A hard refresh (Ctrl+Shift+R) fixes it, and the issue is already fixed for new sessions."},
	{"Change email on my account", "I want to use my new email address for the account.", "account", "low",
		"Hi, you can change it in Profile settings after confirming the new address. Let us know if you cannot access the old mailbox."},
	{"Want a refund for annual plan", "I bought the annual plan by mistake, please refund me.", "billing", "medium",
		"Hi, refunds are reviewed by our billing team. We have opened a request for you and they will reply within 3 business days."},
}
