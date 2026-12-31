package ai

import (
	"regexp"
	"strings"
)

var redactions = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`), "[private key removed]"},
	{regexp.MustCompile(`\$(1|2[aby]|5|6|y|argon2id?)\$[./A-Za-z0-9$,=+-]{20,}`), "[password hash removed]"},
	{regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9]{30,}|\bgithub_pat_[A-Za-z0-9_]{30,}|\bsk-[A-Za-z0-9_-]{20,}|\bxox[abprs]-[A-Za-z0-9-]{10,}|\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`), "[token removed]"},
	{regexp.MustCompile(`(?i)(authorization:\s*(bearer|basic|token)\s+)\S+`), "${1}[removed]"},
	{regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)[a-z0-9_.-]*["']?\s*[:=]\s*)("[^"\n]+"|'[^'\n]+'|[^\s"',;]+)`), "${1}[removed]"},
	{regexp.MustCompile(`(\b(?:mysql|mariadb|mysqldump)\b[^\n;|&]*\s-p)[^\s'"-][^\s]*`), "${1}[removed]"},
	{regexp.MustCompile(`(\bsshpass\s+-p\s*)("[^"\n]*"|'[^'\n]*'|\S+)`), "${1}[removed]"},
	{regexp.MustCompile(`([a-z][a-z0-9+.-]*://[^/\s:@]+:)[^/\s@]+@`), "${1}[removed]@"},
}

// notSecret is settings that read like a password but hold none, such as the
// sudo tag NOPASSWD or a lookup line in nsswitch.conf.
var notSecret = regexp.MustCompile(`(?i)^(NOPASSWD|PASSWD)\s*:|^(passwd|password|shadow)\s*:\s*(files|compat|db|sss|ldap|systemd)$|[:=]\s*["']?(yes|no|true|false|none|null)["']?$`)

// mask matches what Redact and the output cap leave in place of text. Writing
// it back would destroy the real value.
var mask = regexp.MustCompile(`\[(private key |password hash |token )?removed\]|\[\.\.\. [0-9]+ bytes left out \.\.\.\]`)

func containsMask(s string) bool { return mask.MatchString(s) }

// Redact masks things that look like secrets before they reach an AI provider
// or the disk. It catches common shapes only. known are values, such as a sudo
// password, that are removed wherever they appear.
func Redact(text string, known ...string) string {
	for _, k := range known {
		if len(k) >= 4 {
			text = strings.ReplaceAll(text, k, "[removed]")
		}
	}
	for _, r := range redactions {
		text = r.re.ReplaceAllStringFunc(text, func(found string) string {
			if notSecret.MatchString(found) {
				return found
			}
			return r.re.ReplaceAllString(found, r.with)
		})
	}
	return text
}
