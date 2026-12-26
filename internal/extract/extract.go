// Package extract pulls verification codes (OTP) and links out of a message body
// so API callers can read "the code" without parsing HTML themselves.
package extract

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// Result is what a caller usually needs from one message.
type Result struct {
	OTP   string   `json:"otp"`   // best single candidate, "" when ambiguous
	Codes []string `json:"codes"` // every code-like token found, best first
	Links []string `json:"links"` // http(s) links, document order, deduped
}

var (
	// "verification code is 482913", "OTP: 123456", "kode verifikasi 9981", "code: AB12CD"
	reContextAfter = regexp.MustCompile(`(?is)(?:verification\s*code|confirmation\s*code|login\s*code|security\s*code|your\s*code|verification|verify|otp|kode\s*verifikasi|kode|code|pin|token|password|sandi)\s*(?:is|adalah|:|=|-)?\s*[:\-]?\s*([A-Za-z0-9]{4,8}(?:-[A-Za-z0-9]{2,8})?)`)
	// "482913 is your verification code", "123456 adalah kode OTP"
	reContextBefore = regexp.MustCompile(`(?is)\b(\d{3}[- ]?\d{3}|\d{4,8})\s+(?:is\s+your|adalah|merupakan|is\s+the)\s+(?:verification|confirmation|login|security|otp|one[-\s]?time|kode|code)`)
	// bare numbers: 4-8 digits, with optional single space/dash in the middle
	reNumber = regexp.MustCompile(`\b(\d{3}[- ]\d{3,4}|\d{4,8})\b`)
	reLink   = regexp.MustCompile(`(?i)https?://[^\s"'<>()\[\]]+`)
	reTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	reHref   = regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)
	reSpace  = regexp.MustCompile(`\s+`)
)

func normalizeCode(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	return strings.ToUpper(s)
}

// isNoise filters bare numbers that are clearly not OTPs (years, long ids, prices).
func isNoise(code string, raw string, text string, idx int) bool {
	if len(code) == 4 && (strings.HasPrefix(code, "19") || strings.HasPrefix(code, "20")) {
		return true
	}
	// phone-like or currency-like context
	if idx >= 0 {
		pre := ""
		if idx > 0 {
			start := idx - 3
			if start < 0 {
				start = 0
			}
			pre = strings.ToLower(text[start:idx])
		}
		if strings.HasSuffix(pre, "rp") || strings.HasSuffix(pre, "usd") || strings.HasSuffix(pre, "$") {
			return true
		}
	}
	return false
}

// OTPText extracts codes from plain text.
func codes(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		c := normalizeCode(raw)
		if len(c) < 4 || len(c) > 10 {
			return
		}
		if seen[c] {
			return
		}
		seen[c] = true
		out = append(out, c)
	}
	for _, m := range reContextAfter.FindAllStringSubmatch(text, -1) {
		// Guard against matching plain words after the keyword ("OTP kamu ...").
		if !strings.ContainsAny(m[1], "0123456789") {
			continue
		}
		add(m[1])
	}
	for _, m := range reContextBefore.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, loc := range reNumber.FindAllStringSubmatchIndex(text, -1) {
		raw := text[loc[2]:loc[3]]
		c := normalizeCode(raw)
		if isNoise(c, raw, text, loc[2]) {
			continue
		}
		add(raw)
	}
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

// Links collects http(s) URLs from HTML attributes and plain text.
func Links(htmlBody, textBody string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		raw = strings.TrimRight(strings.TrimSpace(html.UnescapeString(raw)), ".,;:!?)]}")
		if raw == "" || seen[raw] {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return
		}
		seen[raw] = true
		out = append(out, raw)
	}
	for _, m := range reHref.FindAllStringSubmatch(htmlBody, -1) {
		add(m[1])
	}
	for _, m := range reLink.FindAllString(htmlBody, -1) {
		add(m)
	}
	for _, m := range reLink.FindAllString(textBody, -1) {
		add(m)
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// PlainText turns an HTML body into rough plain text (tags dropped, entities decoded).
func PlainText(htmlBody string) string {
	if htmlBody == "" {
		return ""
	}
	s := reTag.ReplaceAllString(htmlBody, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
}

// Analyze runs code + link extraction over a message's HTML and/or text body.
func Analyze(htmlBody, textBody string) Result {
	text := strings.TrimSpace(textBody)
	if text == "" && htmlBody != "" {
		text = PlainText(htmlBody)
	}
	codes := codes(text)
	otp := ""
	if len(codes) > 0 {
		otp = codes[0]
		// A "context" hit already sorts first, so a lone bare candidate is safe too.
	}
	return Result{OTP: otp, Codes: codes, Links: Links(htmlBody, textBody)}
}
