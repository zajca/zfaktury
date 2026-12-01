package email

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"log/slog"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/zajca/zfaktury/internal/config"
)

// Attachment represents a file attached to an email message.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// EmailMessage holds all data for sending an email.
type EmailMessage struct {
	To          []string
	Cc          []string
	Bcc         []string
	Subject     string
	BodyHTML    string
	BodyText    string
	Attachments []Attachment
}

// EmailSender sends emails via SMTP.
type EmailSender struct {
	cfg config.SMTPConfig
}

// NewEmailSender creates a new EmailSender with the provided SMTP config.
func NewEmailSender(cfg config.SMTPConfig) *EmailSender {
	return &EmailSender{cfg: cfg}
}

// IsConfigured returns true when the SMTP host is set.
func (s *EmailSender) IsConfigured() bool {
	return s.cfg.Host != ""
}

// SendReport describes what the relay accepted during a send.
type SendReport struct {
	// CopiesFailed counts the configured blind-copy recipients the relay refused.
	// A non-zero value means the message reached its visible recipients but not
	// every copy.
	CopiesFailed int
}

// Send delivers the message via SMTP and reports only whether the message went
// out. A refused configured blind copy is not an error, so a caller that cares
// about it must use SendWithReport.
func (s *EmailSender) Send(ctx context.Context, msg EmailMessage) error {
	_, err := s.SendWithReport(ctx, msg)
	return err
}

// SendWithReport delivers the message via SMTP and reports how many configured
// blind copies the relay refused.
//
// A recipient the caller put in To, Cc or Bcc is fatal when the relay refuses it:
// a refusal fails the send before DATA. An address from the configured [smtp] bcc
// list is best effort: a refusal is counted in the report, never logged with the
// address, and the message still goes to the visible recipients.
//
// It checks ctx for cancellation before dialing but the underlying net/smtp
// library does not support context natively.
func (s *EmailSender) SendWithReport(ctx context.Context, msg EmailMessage) (SendReport, error) {
	if !s.IsConfigured() {
		return SendReport{}, fmt.Errorf("email sender: SMTP not configured (host is empty)")
	}

	select {
	case <-ctx.Done():
		return SendReport{}, ctx.Err()
	default:
	}

	raw, err := buildRawMessage(s.cfg.From, msg)
	if err != nil {
		return SendReport{}, fmt.Errorf("email sender: building message: %w", err)
	}

	recipients := collectRecipients(msg)
	copies := configuredCopies(msg, s.cfg.Bcc...)
	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)

	slog.Info("sending email",
		"recipient_count", len(recipients)+len(copies),
		"primary_count", len(recipients),
		"copy_count", len(copies),
		"subject", msg.Subject,
		"smtp_host", s.cfg.Host,
		"smtp_port", s.cfg.Port,
	)

	copiesFailed, err := s.sendViaSMTP(addr, recipients, copies, raw)
	if err != nil {
		return SendReport{}, fmt.Errorf("email sender: %w", err)
	}

	report := SendReport{CopiesFailed: copiesFailed}
	if report.CopiesFailed > 0 {
		// The address stays out of the log on purpose: a blind copy is a private
		// address and the count is all an operator needs to see.
		slog.Warn("email delivered without every configured copy",
			"copies_failed", report.CopiesFailed,
			"copy_count", len(copies),
			"subject", msg.Subject,
		)
	}

	slog.Info("email sent successfully",
		"recipient_count", len(recipients)+len(copies),
		"primary_count", len(recipients),
		"copy_count", len(copies),
		"subject", msg.Subject,
	)
	return report, nil
}

// sendViaSMTP handles three connection modes:
//   - port 465: implicit TLS
//   - port 587: STARTTLS
//   - anything else: plain SMTP
//
// It returns the number of refused configured copies and the first fatal error.
func (s *EmailSender) sendViaSMTP(addr string, recipients, copies []string, raw []byte) (int, error) {
	from := s.cfg.From
	auth := s.buildAuth()

	switch s.cfg.Port {
	case 465:
		return s.sendTLS(addr, from, recipients, copies, raw, auth)
	case 587:
		return s.sendSTARTTLS(addr, from, recipients, copies, raw, auth)
	default:
		return s.sendPlain(addr, from, recipients, copies, raw, auth)
	}
}

func (s *EmailSender) buildAuth() smtp.Auth {
	if s.cfg.Username == "" {
		return nil
	}
	return smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
}

// sendTLS connects with implicit TLS (port 465).
func (s *EmailSender) sendTLS(addr, from string, recipients, copies []string, raw []byte, auth smtp.Auth) (int, error) {
	tlsCfg := &tls.Config{
		ServerName: s.cfg.Host,
		MinVersion: tls.VersionTLS12,
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, tlsCfg)
	if err != nil {
		return 0, fmt.Errorf("TLS dial %s: %w", addr, err)
	}
	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return 0, fmt.Errorf("SMTP client over TLS: %w", err)
	}
	defer func() { _ = client.Close() }()
	return sendWithClient(client, from, recipients, copies, raw, auth)
}

// sendSTARTTLS connects plain then upgrades to TLS.
func (s *EmailSender) sendSTARTTLS(addr, from string, recipients, copies []string, raw []byte, auth smtp.Auth) (int, error) {
	client, err := smtp.Dial(addr)
	if err != nil {
		return 0, fmt.Errorf("SMTP dial %s: %w", addr, err)
	}
	defer func() { _ = client.Close() }()

	tlsCfg := &tls.Config{
		ServerName: s.cfg.Host,
		MinVersion: tls.VersionTLS12,
	}
	if err := client.StartTLS(tlsCfg); err != nil {
		return 0, fmt.Errorf("STARTTLS %s: %w", addr, err)
	}
	return sendWithClient(client, from, recipients, copies, raw, auth)
}

// sendPlain connects without TLS (localhost relay or port 25).
func (s *EmailSender) sendPlain(addr, from string, recipients, copies []string, raw []byte, auth smtp.Auth) (int, error) {
	client, err := smtp.Dial(addr)
	if err != nil {
		return 0, fmt.Errorf("SMTP dial %s: %w", addr, err)
	}
	defer func() { _ = client.Close() }()
	return sendWithClient(client, from, recipients, copies, raw, auth)
}

// sendWithClient performs the SMTP DATA transaction on an already-connected
// client and returns the number of refused configured copies.
//
// The primary recipients are fatal: a refusal returns before DATA. A refused copy
// is counted and the transaction continues, so the visible recipients still get
// the message. The error strings name a recipient by position, never by address.
func sendWithClient(client *smtp.Client, from string, recipients, copies []string, raw []byte, auth smtp.Auth) (int, error) {
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return 0, fmt.Errorf("SMTP auth: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return 0, fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	for i, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return 0, fmt.Errorf("SMTP RCPT TO #%d: %w", i+1, err)
		}
	}
	copiesFailed := 0
	for _, rcpt := range copies {
		if err := client.Rcpt(rcpt); err != nil {
			copiesFailed++
		}
	}
	wc, err := client.Data()
	if err != nil {
		return 0, fmt.Errorf("SMTP DATA: %w", err)
	}
	if _, err := wc.Write(raw); err != nil {
		_ = wc.Close()
		return 0, fmt.Errorf("SMTP writing message: %w", err)
	}
	if err := wc.Close(); err != nil {
		return 0, fmt.Errorf("SMTP closing DATA writer: %w", err)
	}
	if err := client.Quit(); err != nil {
		return 0, fmt.Errorf("SMTP QUIT: %w", err)
	}
	return copiesFailed, nil
}

// collectRecipients returns the envelope recipients the message names itself
// (To, then Cc, then Bcc), deduplicated. The configured blind copies are not part
// of this list: they are envelope-only recipients, so they cannot appear in a
// message header, and configuredCopies decides which of them to add.
func collectRecipients(msg EmailMessage) []string {
	seen := make(map[string]struct{})
	var all []string
	for _, list := range [][]string{msg.To, msg.Cc, msg.Bcc} {
		for _, addr := range list {
			if _, ok := seen[addr]; !ok {
				seen[addr] = struct{}{}
				all = append(all, addr)
			}
		}
	}
	return all
}

// configuredCopies returns the configured [smtp] bcc addresses that are not
// already a recipient of the message, deduplicated. Such an address is
// envelope-only, so the sender treats its refusal as best effort. An address the
// caller put in To, Cc or Bcc keeps its visible, fatal role and is not returned
// here, even when the configuration names it too.
func configuredCopies(msg EmailMessage, extra ...string) []string {
	if len(extra) == 0 {
		return nil
	}
	primary := make(map[string]struct{})
	for _, list := range [][]string{msg.To, msg.Cc, msg.Bcc} {
		for _, addr := range list {
			primary[addr] = struct{}{}
		}
	}
	seen := make(map[string]struct{})
	var copies []string
	for _, addr := range extra {
		if _, ok := primary[addr]; ok {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		copies = append(copies, addr)
	}
	return copies
}

// buildRawMessage constructs the full MIME message bytes.
//
// Structure when there are attachments:
//
//	multipart/mixed
//	  multipart/alternative
//	    text/plain  (quoted-printable)
//	    text/html   (quoted-printable)
//	  attachment …
//
// Structure without attachments:
//
//	multipart/alternative
//	  text/plain
//	  text/html
func buildRawMessage(from string, msg EmailMessage) ([]byte, error) {
	var buf bytes.Buffer

	writeHeader(&buf, "From", from)
	writeHeader(&buf, "To", strings.Join(msg.To, ", "))
	if len(msg.Cc) > 0 {
		writeHeader(&buf, "Cc", strings.Join(msg.Cc, ", "))
	}
	writeHeader(&buf, "Subject", encodeHeader(msg.Subject))
	writeHeader(&buf, "MIME-Version", "1.0")
	writeHeader(&buf, "Date", time.Now().Format(time.RFC1123Z))

	if len(msg.Attachments) > 0 {
		if err := writeMixedBody(&buf, msg); err != nil {
			return nil, err
		}
	} else {
		if err := writeAlternativeBody(&buf, msg.BodyText, msg.BodyHTML); err != nil {
			return nil, err
		}
	}

	return buf.Bytes(), nil
}

// writeMixedBody writes a multipart/mixed body (alternative + attachments).
func writeMixedBody(buf *bytes.Buffer, msg EmailMessage) error {
	mw := multipart.NewWriter(buf)
	writeHeader(buf, "Content-Type", fmt.Sprintf(`multipart/mixed; boundary="%s"`, mw.Boundary()))
	buf.WriteString("\r\n")

	// Build the inner alternative part with a known boundary.
	altBoundary := "alt" + mw.Boundary()
	altBuf, err := buildAlternativeBytes(msg.BodyText, msg.BodyHTML, altBoundary)
	if err != nil {
		return err
	}
	altH := textproto.MIMEHeader{
		"Content-Type": {fmt.Sprintf(`multipart/alternative; boundary="%s"`, altBoundary)},
	}
	altPart, err := mw.CreatePart(altH)
	if err != nil {
		return fmt.Errorf("creating alternative part: %w", err)
	}
	if _, err := altPart.Write(altBuf); err != nil {
		return fmt.Errorf("writing alternative part: %w", err)
	}

	// Write attachments.
	for _, att := range msg.Attachments {
		if err := writeAttachment(mw, att); err != nil {
			return err
		}
	}
	return mw.Close()
}

// writeAlternativeBody writes a multipart/alternative body directly into buf.
func writeAlternativeBody(buf *bytes.Buffer, textBody, htmlBody string) error {
	aw := multipart.NewWriter(buf)
	writeHeader(buf, "Content-Type", fmt.Sprintf(`multipart/alternative; boundary="%s"`, aw.Boundary()))
	buf.WriteString("\r\n")
	if err := writeTextPart(aw, textBody); err != nil {
		return err
	}
	if err := writeHTMLPart(aw, htmlBody); err != nil {
		return err
	}
	return aw.Close()
}

// buildAlternativeBytes builds the inner multipart/alternative content as bytes
// for embedding inside a multipart/mixed part. The boundary parameter ensures
// the boundary used in the body matches the one declared in the Content-Type header.
func buildAlternativeBytes(textBody, htmlBody, boundary string) ([]byte, error) {
	var buf bytes.Buffer
	aw := multipart.NewWriter(&buf)
	if err := aw.SetBoundary(boundary); err != nil {
		return nil, fmt.Errorf("setting alternative boundary: %w", err)
	}
	if err := writeTextPart(aw, textBody); err != nil {
		return nil, err
	}
	if err := writeHTMLPart(aw, htmlBody); err != nil {
		return nil, err
	}
	if err := aw.Close(); err != nil {
		return nil, fmt.Errorf("closing inner alternative: %w", err)
	}
	return buf.Bytes(), nil
}

func writeTextPart(w *multipart.Writer, body string) error {
	h := textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}
	part, err := w.CreatePart(h)
	if err != nil {
		return fmt.Errorf("creating text/plain part: %w", err)
	}
	qpw := quotedprintable.NewWriter(part)
	if _, err := qpw.Write([]byte(body)); err != nil {
		return fmt.Errorf("writing text/plain body: %w", err)
	}
	return qpw.Close()
}

func writeHTMLPart(w *multipart.Writer, body string) error {
	h := textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}
	part, err := w.CreatePart(h)
	if err != nil {
		return fmt.Errorf("creating text/html part: %w", err)
	}
	qpw := quotedprintable.NewWriter(part)
	if _, err := qpw.Write([]byte(body)); err != nil {
		return fmt.Errorf("writing text/html body: %w", err)
	}
	return qpw.Close()
}

func writeAttachment(w *multipart.Writer, att Attachment) error {
	ct := att.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	h := textproto.MIMEHeader{
		"Content-Type":              {fmt.Sprintf(`%s; name="%s"`, ct, att.Filename)},
		"Content-Transfer-Encoding": {"base64"},
		"Content-Disposition":       {fmt.Sprintf(`attachment; filename="%s"`, att.Filename)},
	}
	part, err := w.CreatePart(h)
	if err != nil {
		return fmt.Errorf("creating attachment part %s: %w", att.Filename, err)
	}
	encoded := base64.StdEncoding.EncodeToString(att.Data)
	// Wrap at 76 chars per MIME spec.
	for len(encoded) > 76 {
		if _, err := fmt.Fprintf(part, "%s\r\n", encoded[:76]); err != nil {
			return fmt.Errorf("writing attachment data %s: %w", att.Filename, err)
		}
		encoded = encoded[76:]
	}
	if len(encoded) > 0 {
		if _, err := fmt.Fprintf(part, "%s\r\n", encoded); err != nil {
			return fmt.Errorf("writing attachment tail %s: %w", att.Filename, err)
		}
	}
	return nil
}

func writeHeader(buf *bytes.Buffer, key, value string) {
	buf.WriteString(key)
	buf.WriteString(": ")
	buf.WriteString(sanitizeHeaderValue(value))
	buf.WriteString("\r\n")
}

// sanitizeHeaderValue strips CRLF sequences to prevent email header injection.
func sanitizeHeaderValue(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}

// encodeHeader encodes a header value as RFC 2047 UTF-8 base64 when it
// contains non-ASCII characters.
func encodeHeader(value string) string {
	for _, r := range value {
		if r > 127 {
			encoded := base64.StdEncoding.EncodeToString([]byte(value))
			return fmt.Sprintf("=?UTF-8?B?%s?=", encoded)
		}
	}
	return value
}
