package cmd

import (
	"strings"
	"testing"

	"google.golang.org/api/gmail/v1"
)

func TestGmailPresentationSchemas(t *testing.T) {
	t.Parallel()

	t.Run("drafts", func(t *testing.T) {
		t.Parallel()
		got := renderPlainTable(t, []*gmail.Draft{
			{Id: "d1", Message: &gmail.Message{Id: "m1"}},
			{Id: "d2"},
		}, gmailDraftColumns())
		assertTableOutput(t, got, "ID\tMESSAGE_ID\nd1\tm1\nd2\t\n")
	})

	t.Run("labels", func(t *testing.T) {
		t.Parallel()
		got := renderPlainTable(t, []*gmail.Label{{
			Id:   "Label_1",
			Name: "Custom",
			Type: "user",
		}}, gmailLabelColumns())
		assertTableOutput(t, got, "ID\tNAME\tTYPE\nLabel_1\tCustom\tuser\n")
	})

	t.Run("messages", func(t *testing.T) {
		t.Parallel()
		item := messageItem{
			ID:       "m1",
			ThreadID: "t1",
			Date:     "2026-06-12",
			From:     "sender@example.com",
			Subject:  "Receipt",
			Labels:   []string{"INBOX", "Work"},
		}
		got := renderPlainTable(t, []messageItem{item}, gmailMessageColumns(false, false, false))
		assertTableOutput(
			t,
			got,
			"ID\tTHREAD\tDATE\tFROM\tSUBJECT\tLABELS\n"+
				"m1\tt1\t2026-06-12\tsender@example.com\tReceipt\tINBOX,Work\n",
		)
	})

	t.Run("message fields", func(t *testing.T) {
		t.Parallel()
		for _, full := range []bool{true, false} {
			got := renderPlainTable(t, []messageItem{{Body: "one\x07two\nthree\u2028four\u2029five"}}, gmailMessageColumns(true, false, full))
			if !strings.HasSuffix(got, "\tone two three four five\n") {
				t.Fatalf("message row = %q", got)
			}
		}
	})

	t.Run("messages with body", func(t *testing.T) {
		t.Parallel()
		body := strings.Repeat("x", gmailDefaultTextBodyLimit+1) + "\nmore"
		got := renderPlainTable(t, []messageItem{{
			ID:   "m1",
			Body: body,
		}}, gmailMessageColumns(true, false, false))
		assertTableOutput(
			t,
			got,
			"ID\tTHREAD\tDATE\tFROM\tSUBJECT\tLABELS\tBODY\n"+
				"m1\t\t\t\t\t\t"+strings.Repeat("x", gmailDefaultTextBodyLimit)+gmailTextTruncationMarker+"\n",
		)
	})

	t.Run("messages with attachments", func(t *testing.T) {
		t.Parallel()
		got := renderPlainTable(t, []messageItem{{
			ID: "m1",
			Attachments: []attachmentOutput{
				{Filename: "icon.png", MimeType: "image/png", SizeHuman: "1.2 KiB"},
				{Filename: "report.pdf", MimeType: "application/pdf", SizeHuman: "34 KiB"},
			},
		}}, gmailMessageColumns(false, true, false))
		assertTableOutput(
			t,
			got,
			"ID\tTHREAD\tDATE\tFROM\tSUBJECT\tLABELS\tATTACHMENTS\n"+
				"m1\t\t\t\t\t\ticon.png (image/png, 1.2 KiB), report.pdf (application/pdf, 34 KiB)\n",
		)
	})

	t.Run("attachment table values replace controls", func(t *testing.T) {
		t.Parallel()
		got := renderPlainTable(t, []messageItem{{
			ID: "m1",
			Attachments: []attachmentOutput{{
				Filename:  "report\tQ1\n.pdf\x1b",
				MimeType:  "application\r/pdf",
				SizeHuman: "34 KiB",
			}},
		}}, gmailMessageColumns(false, true, false))
		assertTableOutput(
			t,
			got,
			"ID\tTHREAD\tDATE\tFROM\tSUBJECT\tLABELS\tATTACHMENTS\n"+
				"m1\t\t\t\t\t\treport Q1 .pdf  (application /pdf, 34 KiB)\n",
		)
	})

	t.Run("threads", func(t *testing.T) {
		t.Parallel()
		got := renderPlainTable(t, []threadItem{
			{ID: "t1", Date: "2026-06-12", From: "sender@example.com", Subject: "One\x07more", Labels: []string{"INBOX"}, MessageCount: 1},
			{ID: "t2", Date: "2026-06-13", From: "sender@example.com", Subject: "Many", MessageCount: 3},
		}, gmailThreadColumns())
		assertTableOutput(
			t,
			got,
			"ID\tDATE\tFROM\tSUBJECT\tLABELS\tTHREAD\n"+
				"t1\t2026-06-12\tsender@example.com\tOne more\tINBOX\t-\n"+
				"t2\t2026-06-13\tsender@example.com\tMany\t\t[3 msgs]\n",
		)
	})

	t.Run("email status", func(t *testing.T) {
		t.Parallel()
		got := renderPlainTable(t, []gmailEmailStatusRow{{
			Email:  "user\texample.com",
			Status: "pending\tverification",
		}}, gmailEmailStatusColumns())
		assertTableOutput(t, got, "EMAIL\tSTATUS\nuser example.com\tpending verification\n")
	})
}
