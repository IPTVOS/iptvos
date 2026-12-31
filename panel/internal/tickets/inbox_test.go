package tickets

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestStripQuote(t *testing.T) {
	cases := map[string]string{
		"Thanks, it works now!\n\n##- Please reply above this line -##\n\nHello Bob …":                  "Thanks, it works now!",
		"Still black screen.\n\nOn Mon, 6 Oct 2026 at 10:00, Support <s@x.tv> wrote:\n> Please restart": "Still black screen.",
		"Geht wieder.\n\nAm 06.10.2026 um 10:00 schrieb Support <s@x.tv>:\n> Bitte neu starten":         "Geht wieder.",
		"ok\n> quoted\n> more": "ok",
		"line one\nline two\n": "line one\nline two",
	}
	for in, want := range cases {
		if got := StripQuote(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

const sample = "From: Bob <Bob@Example.com>\r\n" +
	"To: support+t42-0123456789@tv.example.com\r\n" +
	"Subject: Re: Channel down [#42-0123456789]\r\n" +
	"Message-ID: <abc@example.com>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=XX\r\n\r\n" +
	"--XX\r\nContent-Type: text/plain; charset=iso-8859-1\r\n\r\nGr\xfc\xdfe, geht wieder\r\n" +
	"--XX\r\nContent-Type: image/png\r\nContent-Disposition: attachment; filename=\"shot.png\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
	"iVBORw0KGgo=\r\n--XX--\r\n"

func TestParseMail(t *testing.T) {
	p, err := ParseMail([]byte(sample), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if p.From != "bob@example.com" || p.MessageID != "abc@example.com" || !strings.Contains(p.Subject, "[#42-0123456789]") {
		t.Fatalf("headers: %+v", p)
	}
	if strings.TrimSpace(p.Text) != "Grüße, geht wieder" {
		t.Fatalf("text %q (charset)", p.Text)
	}
	if len(p.Files) != 1 || p.Files[0].Name != "shot.png" {
		t.Fatalf("files %+v", p.Files)
	}
	if m := plusRe.FindStringSubmatch(p.To[0]); m == nil || m[1] != "42" {
		t.Fatalf("plus address not found in %v", p.To)
	}
}

func TestReplyAddress(t *testing.T) {
	tk := &store.Ticket{ID: 7, ReplyToken: "abcdef0123"}
	if got := (Mailbox{Address: "help@tv.example.com", Plus: true}).replyAddress(tk); got != "help+t7-abcdef0123@tv.example.com" {
		t.Fatal(got)
	}
	if got := (Mailbox{Address: "help@tv.example.com"}).replyAddress(tk); got != "help@tv.example.com" {
		t.Fatal(got)
	}
}

// TestAutomaticMail: out-of-office notes are no answers; a person's mail is.
func TestAutomaticMail(t *testing.T) {
	for header, want := range map[string]bool{
		"Auto-Submitted: auto-replied": true, "Auto-Submitted: auto-generated": true, "Precedence: auto_reply": true, "X-Autoreply: yes": true,
		"Auto-Submitted: no": false, "Precedence: normal": false, "X-Mailer: Phone": false,
	} {
		p, err := ParseMail([]byte(header+"\r\n"+sample), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if p.Auto != want {
			t.Errorf("%s: automatic %v", header, p.Auto)
		}
	}
	p, _ := ParseMail([]byte("Auto-Submitted: auto-replied\r\n"+sample), 1<<20)
	if ok, err := (&Service{}).IngestParsed(t.Context(), p); ok || err != nil {
		t.Error("an out-of-office note became an answer")
	}
}

// TestMailWithoutCharset: a mail that does not say its charset still becomes
// text the database takes.
func TestMailWithoutCharset(t *testing.T) {
	p, err := ParseMail([]byte("From: a@example.com\r\nSubject: x\r\n\r\nGr\xfc\xdfe\r\n"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(p.Text) || !strings.HasPrefix(p.Text, "Gr") {
		t.Errorf("text %q", p.Text)
	}
}
