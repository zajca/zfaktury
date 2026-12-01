package config

import (
	"fmt"
	"net/mail"
	"strings"
)

// Validate checks the configuration for invalid or inconsistent values.
func (c *Config) Validate() error {
	var errs []string
	if c.Server.Port < 0 || c.Server.Port > 65535 {
		errs = append(errs, fmt.Sprintf("server.port must be 0-65535, got %d", c.Server.Port))
	}
	if c.SMTP.Host != "" && c.SMTP.Port == 0 {
		errs = append(errs, "smtp.port is required when smtp.host is set")
	}
	errs = append(errs, c.SMTP.validateBcc()...)
	if c.OCR.Provider != "" && c.OCR.APIKey == "" {
		errs = append(errs, "ocr.api_key is required when ocr.provider is set")
	}
	if err := c.Backup.S3.Validate(); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("config validation failed:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return nil
}

// validateBcc reports every configured BCC entry that cannot be used as an SMTP
// envelope recipient. The entry is checked as a bare mailbox: a display name or
// surrounding whitespace would be passed verbatim to RCPT TO and make the whole
// send fail, so both are refused here instead. A configured value is never echoed
// back, because a config error can end up in a log or a bug report; the position
// in the list identifies it well enough.
func (c *SMTPConfig) validateBcc() []string {
	var errs []string
	for i, raw := range c.Bcc {
		addr, err := mail.ParseAddress(raw)
		if err != nil || addr.Address != raw {
			errs = append(errs, fmt.Sprintf("smtp.bcc[%d] must be a bare e-mail address", i))
		}
	}
	return errs
}
