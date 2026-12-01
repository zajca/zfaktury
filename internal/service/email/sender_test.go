package email

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"

	"github.com/zajca/zfaktury/internal/config"
)

func TestIsConfigured(t *testing.T) {
	t.Run("returns false when host is empty", func(t *testing.T) {
		s := NewEmailSender(config.SMTPConfig{})
		if s.IsConfigured() {
			t.Error("expected IsConfigured() == false for empty host")
		}
	})

	t.Run("returns true when host is set", func(t *testing.T) {
		s := NewEmailSender(config.SMTPConfig{Host: "smtp.example.com", Port: 587})
		if !s.IsConfigured() {
			t.Error("expected IsConfigured() == true when host is set")
		}
	})
}

func TestSend_NotConfigured(t *testing.T) {
	s := NewEmailSender(config.SMTPConfig{})
	err := s.Send(context.Background(), EmailMessage{
		To:      []string{"test@example.com"},
		Subject: "Test",
	})
	if err == nil {
		t.Fatal("expected error when SMTP not configured")
	}
	if !strings.Contains(err.Error(), "not configured") {
		t.Errorf("unexpected error message: %s", err.Error())
	}
}

func TestSend_ContextCancelled(t *testing.T) {
	s := NewEmailSender(config.SMTPConfig{Host: "smtp.example.com", Port: 587})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	err := s.Send(ctx, EmailMessage{
		To:      []string{"test@example.com"},
		Subject: "Test",
	})
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got: %v", err)
	}
}

func TestCollectRecipients(t *testing.T) {
	msg := EmailMessage{
		To:  []string{"a@example.com", "b@example.com"},
		Cc:  []string{"c@example.com", "a@example.com"}, // duplicate of To
		Bcc: []string{"d@example.com"},
	}
	recipients := collectRecipients(msg)

	// Expect 4 unique addresses.
	if len(recipients) != 4 {
		t.Errorf("expected 4 recipients, got %d: %v", len(recipients), recipients)
	}

	seen := make(map[string]bool)
	for _, r := range recipients {
		if seen[r] {
			t.Errorf("duplicate recipient: %s", r)
		}
		seen[r] = true
	}
}

func TestCollectRecipients_ExtraDeduplicated(t *testing.T) {
	msg := EmailMessage{
		To: []string{"a@example.com"},
		Cc: []string{"c@example.com"},
	}
	recipients := collectRecipients(msg, []string{"c@example.com", "extra@example.com", "extra@example.com"}...)

	want := []string{"a@example.com", "c@example.com", "extra@example.com"}
	if strings.Join(recipients, ",") != strings.Join(want, ",") {
		t.Errorf("collectRecipients() = %v, want %v", recipients, want)
	}
}

func TestBuildRawMessage_Headers(t *testing.T) {
	msg := EmailMessage{
		To:       []string{"to@example.com"},
		Cc:       []string{"cc@example.com"},
		Subject:  "Hello World",
		BodyText: "Plain text body",
		BodyHTML: "<p>HTML body</p>",
	}

	raw, err := buildRawMessage("from@example.com", msg)
	if err != nil {
		t.Fatalf("buildRawMessage error: %v", err)
	}

	rawStr := string(raw)

	checks := []struct {
		name    string
		contain string
	}{
		{"From header", "From: from@example.com"},
		{"To header", "To: to@example.com"},
		{"Cc header", "Cc: cc@example.com"},
		{"Subject header", "Subject: Hello World"},
		{"MIME-Version header", "MIME-Version: 1.0"},
		{"multipart/alternative", "multipart/alternative"},
		{"text/plain part", "text/plain"},
		{"text/html part", "text/html"},
	}

	for _, c := range checks {
		if !strings.Contains(rawStr, c.contain) {
			t.Errorf("%s: expected to find %q in message", c.name, c.contain)
		}
	}
}

func TestBuildRawMessage_CzechSubject(t *testing.T) {
	msg := EmailMessage{
		To:       []string{"to@example.com"},
		Subject:  "Faktura 2024-001 - Novák s.r.o.",
		BodyText: "Text",
		BodyHTML: "<p>HTML</p>",
	}

	raw, err := buildRawMessage("from@example.com", msg)
	if err != nil {
		t.Fatalf("buildRawMessage error: %v", err)
	}

	rawStr := string(raw)
	// Czech characters require RFC 2047 encoding.
	if !strings.Contains(rawStr, "=?UTF-8?B?") {
		t.Error("expected RFC 2047 encoded subject for Czech characters")
	}
}

func TestBuildRawMessage_WithAttachment(t *testing.T) {
	msg := EmailMessage{
		To:       []string{"to@example.com"},
		Subject:  "Invoice with PDF",
		BodyText: "See attachment",
		BodyHTML: "<p>See attachment</p>",
		Attachments: []Attachment{
			{
				Filename:    "invoice.pdf",
				ContentType: "application/pdf",
				Data:        []byte("%PDF-1.4 fake pdf data"),
			},
		},
	}

	raw, err := buildRawMessage("from@example.com", msg)
	if err != nil {
		t.Fatalf("buildRawMessage error: %v", err)
	}

	rawStr := string(raw)

	checks := []struct {
		name    string
		contain string
	}{
		{"multipart/mixed", "multipart/mixed"},
		{"attachment disposition", `attachment; filename="invoice.pdf"`},
		{"pdf content type", "application/pdf"},
		{"base64 encoding", "base64"},
	}

	for _, c := range checks {
		if !strings.Contains(rawStr, c.contain) {
			t.Errorf("%s: expected to find %q", c.name, c.contain)
		}
	}
}

func TestBuildRawMessage_NoCcWhenEmpty(t *testing.T) {
	msg := EmailMessage{
		To:       []string{"to@example.com"},
		Subject:  "Test",
		BodyText: "Text",
		BodyHTML: "<p>HTML</p>",
	}

	raw, err := buildRawMessage("from@example.com", msg)
	if err != nil {
		t.Fatalf("buildRawMessage error: %v", err)
	}

	rawStr := string(raw)
	if strings.Contains(rawStr, "Cc:") {
		t.Error("Cc header should not be present when Cc is empty")
	}
}

func TestEncodeHeader(t *testing.T) {
	cases := []struct {
		input   string
		wantEnc bool // whether RFC 2047 encoding is expected
	}{
		{"Hello World", false},
		{"Faktura Novák", true},
		{"Invoice 2024-001", false},
		{"Dvořák účetnictví", true},
	}

	for _, c := range cases {
		result := encodeHeader(c.input)
		hasEnc := strings.HasPrefix(result, "=?UTF-8?B?")
		if hasEnc != c.wantEnc {
			t.Errorf("encodeHeader(%q): wantEncoded=%v, got=%q", c.input, c.wantEnc, result)
		}
	}
}

// fakeSMTPServer is a loopback SMTP server that records the envelope recipients
// and the message body of a send, so a test can inspect what the sender actually
// put on the wire. It can be told to refuse chosen recipients.
type fakeSMTPServer struct {
	host string
	port int

	mu         sync.Mutex
	recipients []string
	rejected   map[string]bool
	data       []byte
}

// startFakeSMTPServer listens on an ephemeral loopback port. The port is never
// 465 or 587, so the sender always uses the plain SMTP path.
func startFakeSMTPServer(t *testing.T) *fakeSMTPServer {
	t.Helper()
	return startFakeSMTPServerRejecting(t)
}

// startFakeSMTPServerRejecting starts a fake server that answers 550 to every
// RCPT TO naming one of the rejected mailboxes. Any other recipient is accepted.
func startFakeSMTPServerRejecting(t *testing.T, rejected ...string) *fakeSMTPServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening for fake SMTP: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	srv := &fakeSMTPServer{rejected: make(map[string]bool, len(rejected))}
	for _, addr := range rejected {
		srv.rejected[addr] = true
	}
	addr := ln.Addr().(*net.TCPAddr)
	srv.host = addr.IP.String()
	srv.port = addr.Port

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn)
		}
	}()

	return srv
}

func (s *fakeSMTPServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	tp := textproto.NewConn(conn)
	_ = tp.PrintfLine("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			_ = tp.PrintfLine("250 fake")
		case strings.HasPrefix(upper, "RCPT"):
			mailbox := mailboxFromRcptLine(line)
			s.recordRecipient(mailbox)
			if s.refuses(mailbox) {
				_ = tp.PrintfLine("550 mailbox unavailable")
				continue
			}
			_ = tp.PrintfLine("250 ok")
		case strings.HasPrefix(upper, "DATA"):
			_ = tp.PrintfLine("354 go ahead")
			body, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.data = body
			s.mu.Unlock()
			_ = tp.PrintfLine("250 queued")
		case strings.HasPrefix(upper, "QUIT"):
			_ = tp.PrintfLine("221 bye")
			return
		default:
			_ = tp.PrintfLine("250 ok")
		}
	}
}

// mailboxFromRcptLine returns the mailbox of a "RCPT TO:<mailbox>" command as the
// server received it, without any RCPT parameters.
func mailboxFromRcptLine(line string) string {
	_, mailbox, found := strings.Cut(line, ":")
	if !found {
		return ""
	}
	mailbox = strings.TrimSpace(mailbox)
	mailbox = strings.TrimPrefix(mailbox, "<")
	mailbox = strings.TrimSuffix(mailbox, ">")
	if before, _, found := strings.Cut(mailbox, " "); found {
		mailbox = before
	}
	return mailbox
}

// recordRecipient stores a mailbox as the server received it.
func (s *fakeSMTPServer) recordRecipient(mailbox string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recipients = append(s.recipients, mailbox)
}

// refuses reports whether the server was told to answer 550 for this mailbox.
func (s *fakeSMTPServer) refuses(mailbox string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rejected[mailbox]
}

func (s *fakeSMTPServer) Recipients() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.recipients...)
}

func (s *fakeSMTPServer) Data() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.data...)
}

// parseReceivedHeader parses the header block of a received message. The fake
// SMTP server's dot reader turns CRLF into LF, and a message captured elsewhere
// may keep CRLF, so the assertion must not depend on the line-ending style.
func parseReceivedHeader(t *testing.T, raw []byte) textproto.MIMEHeader {
	t.Helper()
	header, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil {
		t.Fatalf("parsing received message headers: %v", err)
	}
	if len(header) == 0 {
		t.Fatal("received message has no headers, the header checks would prove nothing")
	}
	return header
}

// assertNoBccHeader fails when the received message carries a Bcc header, which
// would expose the configured addresses to every visible recipient. expectedHeaders
// names headers the message must carry, so a broken parse cannot make the check
// vacuously true.
func assertNoBccHeader(t *testing.T, raw []byte, expectedHeaders ...string) {
	t.Helper()

	header := parseReceivedHeader(t, raw)
	if values := header.Values("Bcc"); len(values) > 0 {
		t.Errorf("received message carries a Bcc header: %v", values)
	}
	for _, key := range expectedHeaders {
		if _, ok := header[key]; !ok {
			t.Errorf("header %q is missing from the received message, the header check proves nothing", key)
		}
	}

	// Second guard, independent of the parser: scan every line after normalising
	// the line endings.
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Errorf("received message carries a Bcc header: %q", line)
		}
	}
}

// assertHeadersDoNotMention fails when any header of the received message
// contains one of the given values. It catches an address leaked under a header
// name other than Bcc.
func assertHeadersDoNotMention(t *testing.T, raw []byte, values ...string) {
	t.Helper()

	header := parseReceivedHeader(t, raw)
	for key, headerValues := range header {
		for _, headerValue := range headerValues {
			for _, value := range values {
				if strings.Contains(strings.ToLower(headerValue), strings.ToLower(value)) {
					t.Errorf("header %q mentions %s: %q", key, value, headerValue)
				}
			}
		}
	}
}

func TestSend_ConfiguredBccIsAnEnvelopeRecipientOnly(t *testing.T) {
	srv := startFakeSMTPServer(t)
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"copy@example.com", "copy@example.com"},
	})

	err := s.Send(context.Background(), EmailMessage{
		To:       []string{"customer@example.com", "copy@example.com"},
		Cc:       []string{"accounting@example.com"},
		Subject:  "Invoice 2026-001",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	recipients := srv.Recipients()
	want := []string{"customer@example.com", "copy@example.com", "accounting@example.com"}
	if strings.Join(recipients, ",") != strings.Join(want, ",") {
		t.Errorf("envelope recipients = %v, want %v", recipients, want)
	}
	if count := strings.Count(strings.Join(recipients, ","), "copy@example.com"); count != 1 {
		t.Errorf("copy@example.com appears %d times among the recipients, want exactly 1", count)
	}

	raw := srv.Data()
	if len(raw) == 0 {
		t.Fatal("fake SMTP server received no message body")
	}
	assertNoBccHeader(t, raw, "To", "Cc")
}

func TestSend_BccOnlyRecipientStillDelivered(t *testing.T) {
	srv := startFakeSMTPServer(t)
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"copy@example.com"},
	})

	err := s.Send(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Subject:  "Invoice 2026-002",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	recipients := srv.Recipients()
	want := []string{"customer@example.com", "copy@example.com"}
	if strings.Join(recipients, ",") != strings.Join(want, ",") {
		t.Errorf("envelope recipients = %v, want %v", recipients, want)
	}
	raw := srv.Data()
	assertNoBccHeader(t, raw, "To")
	// copy@example.com is only an envelope recipient here, so it must not be
	// mentioned by any header, under any name.
	assertHeadersDoNotMention(t, raw, "copy@example.com")
}

func TestSend_WithoutBccUnchanged(t *testing.T) {
	srv := startFakeSMTPServer(t)
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
	})

	err := s.Send(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Cc:       []string{"accounting@example.com"},
		Subject:  "Invoice 2026-003",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	recipients := srv.Recipients()
	want := []string{"customer@example.com", "accounting@example.com"}
	if strings.Join(recipients, ",") != strings.Join(want, ",") {
		t.Errorf("envelope recipients = %v, want %v", recipients, want)
	}

	raw := srv.Data()
	assertNoBccHeader(t, raw, "To", "Cc")
	for _, header := range []string{
		"From: sender@example.com",
		"To: customer@example.com",
		"Cc: accounting@example.com",
		"Subject: Invoice 2026-003",
	} {
		if !strings.Contains(string(raw), header) {
			t.Errorf("raw message lacks header %q", header)
		}
	}
}

func TestConfiguredCopies(t *testing.T) {
	tests := []struct {
		name string
		msg  EmailMessage
		cfg  []string
		want []string
	}{
		{
			name: "no configured addresses yields no copies",
			msg:  EmailMessage{To: []string{"customer@example.com"}},
		},
		{
			name: "configured address is a copy",
			msg:  EmailMessage{To: []string{"customer@example.com"}},
			cfg:  []string{"copy@example.com"},
			want: []string{"copy@example.com"},
		},
		{
			name: "duplicate configured addresses keep their first position",
			msg:  EmailMessage{To: []string{"customer@example.com"}},
			cfg:  []string{"copy@example.com", "copy@example.com"},
			want: []string{"copy@example.com"},
		},
		{
			name: "configured address that is also in To is primary",
			msg:  EmailMessage{To: []string{"copy@example.com"}},
			cfg:  []string{"copy@example.com", "copy@example.com", "other@example.com"},
			want: []string{"other@example.com"},
		},
		{
			name: "configured address that is also in Cc is primary",
			msg:  EmailMessage{To: []string{"customer@example.com"}, Cc: []string{"copy@example.com"}},
			cfg:  []string{"copy@example.com"},
		},
		{
			name: "configured address that is also in Bcc is primary",
			msg:  EmailMessage{To: []string{"customer@example.com"}, Bcc: []string{"copy@example.com"}},
			cfg:  []string{"copy@example.com"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := configuredCopies(tt.msg, tt.cfg...)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("configuredCopies() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSendWithReport_RefusedConfiguredCopyStillDelivers(t *testing.T) {
	srv := startFakeSMTPServerRejecting(t, "copy@example.com")
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"copy@example.com"},
	})

	report, err := s.SendWithReport(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Cc:       []string{"accounting@example.com"},
		Subject:  "Invoice 2026-004",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err != nil {
		t.Fatalf("SendWithReport() error = %v, want nil for a refused copy", err)
	}
	if report.CopiesFailed != 1 {
		t.Errorf("report.CopiesFailed = %d, want 1", report.CopiesFailed)
	}

	recipients := srv.Recipients()
	want := []string{"customer@example.com", "accounting@example.com", "copy@example.com"}
	if strings.Join(recipients, ",") != strings.Join(want, ",") {
		t.Errorf("envelope recipients = %v, want %v", recipients, want)
	}

	raw := srv.Data()
	if len(raw) == 0 {
		t.Fatal("the message body never reached the relay although only a copy was refused")
	}
	if !strings.Contains(string(raw), "To: customer@example.com") {
		t.Errorf("received message lacks the customer header: %q", string(raw))
	}
	assertNoBccHeader(t, raw, "To", "Cc")
	assertHeadersDoNotMention(t, raw, "copy@example.com")
}

func TestSendWithReport_RefusedPrimaryRecipientFails(t *testing.T) {
	srv := startFakeSMTPServerRejecting(t, "customer@example.com")
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"copy@example.com"},
	})

	report, err := s.SendWithReport(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Subject:  "Invoice 2026-005",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err == nil {
		t.Fatal("SendWithReport() error = nil, want an error for a refused To recipient")
	}
	if report.CopiesFailed != 0 {
		t.Errorf("report.CopiesFailed = %d, want 0", report.CopiesFailed)
	}
	if strings.Contains(err.Error(), "customer@example.com") {
		t.Errorf("error names the refused address: %v", err)
	}
	if !strings.Contains(err.Error(), "RCPT TO #1") {
		t.Errorf("error does not name the refused recipient by position: %v", err)
	}
	if raw := srv.Data(); len(raw) != 0 {
		t.Errorf("the message body reached the relay although a primary recipient was refused: %q", string(raw))
	}
}

func TestSendWithReport_ConfiguredCopyThatIsAlsoToIsPrimary(t *testing.T) {
	srv := startFakeSMTPServerRejecting(t, "customer@example.com")
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"customer@example.com"},
	})

	report, err := s.SendWithReport(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Subject:  "Invoice 2026-006",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err == nil {
		t.Fatal("SendWithReport() error = nil, want an error: a To address stays fatal even when the config names it as a copy")
	}
	if report.CopiesFailed != 0 {
		t.Errorf("report.CopiesFailed = %d, want 0", report.CopiesFailed)
	}
	if strings.Contains(err.Error(), "customer@example.com") {
		t.Errorf("error names the refused address: %v", err)
	}
	if raw := srv.Data(); len(raw) != 0 {
		t.Errorf("the message body reached the relay although the primary recipient was refused: %q", string(raw))
	}
}

func TestSend_StillReportsARefusedCopyAsSuccess(t *testing.T) {
	srv := startFakeSMTPServerRejecting(t, "copy@example.com")
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"copy@example.com"},
	})

	err := s.Send(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Subject:  "Invoice 2026-007",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	})
	if err != nil {
		t.Fatalf("Send() error = %v, want nil for a refused copy", err)
	}
	if len(srv.Data()) == 0 {
		t.Fatal("the message body never reached the relay")
	}
}

func TestSendWithReport_RefusedCopyIsLoggedWithoutTheAddress(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	srv := startFakeSMTPServerRejecting(t, "copy@example.com")
	s := NewEmailSender(config.SMTPConfig{
		Host: srv.host,
		Port: srv.port,
		From: "sender@example.com",
		Bcc:  []string{"copy@example.com"},
	})

	if _, err := s.SendWithReport(context.Background(), EmailMessage{
		To:       []string{"customer@example.com"},
		Subject:  "Invoice 2026-008",
		BodyText: "Text body",
		BodyHTML: "<p>HTML body</p>",
	}); err != nil {
		t.Fatalf("SendWithReport() error = %v, want nil for a refused copy", err)
	}

	warnings := logged.String()
	if !strings.Contains(warnings, "level=WARN") {
		t.Errorf("no warning was logged for the refused copy: %q", warnings)
	}
	if !strings.Contains(warnings, "copies_failed=1") {
		t.Errorf("the warning does not carry the failure count: %q", warnings)
	}
	if strings.Contains(warnings, "copy@example.com") {
		t.Errorf("the warning names the refused copy address: %q", warnings)
	}
}
