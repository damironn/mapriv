package imapx

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/encoding/htmlindex"
)

type parsedParts struct {
	html        string
	text        string
	attachments []map[string]any
}

func decodeCharset(s, charset string) string {
	cs := strings.ToLower(strings.TrimSpace(charset))
	if cs == "" || cs == "utf-8" || cs == "utf8" || cs == "us-ascii" || cs == "ascii" {
		return s
	}
	enc, err := htmlindex.Get(cs)
	if err != nil {
		return s
	}
	if out, err := enc.NewDecoder().String(s); err == nil {
		return out
	}
	return s
}

func decodeTransfer(h textproto.MIMEHeader, raw []byte) []byte {
	enc := strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding")))
	switch enc {
	case "base64":
		clean := bytes.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, raw)
		if b, err := base64.StdEncoding.DecodeString(string(clean)); err == nil {
			return b
		}
		if b, err := base64.RawStdEncoding.DecodeString(string(clean)); err == nil {
			return b
		}
	case "quoted-printable":
		if b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw))); err == nil {
			return b
		}
	}
	return raw
}

func walkPart(h textproto.MIMEHeader, body io.Reader, out *parsedParts) {
	ct := h.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil || mediaType == "" {
		mediaType = "text/plain"
		params = map[string]string{}
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return
		}
		mr := multipart.NewReader(body, boundary)
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			walkPart(textproto.MIMEHeader(p.Header), p, out)
			p.Close()
		}
		return
	}
	raw, err := io.ReadAll(io.LimitReader(body, 10<<20))
	if err != nil && len(raw) == 0 {
		return
	}
	decoded := decodeTransfer(h, raw)

	disposition, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	disp := strings.ToLower(disposition)
	isAttachment := disp == "attachment" || (disp == "inline" && strings.HasPrefix(mediaType, "image/")) || dparams["filename"] != ""
	if isAttachment {
		fname := dparams["filename"]
		if fname == "" {
			fname = "untitled"
		}
		out.attachments = append(out.attachments, map[string]any{
			"filename":     decodeWords(fname),
			"content_type": mediaType,
			"size":         len(decoded),
		})
		return
	}
	switch {
	case mediaType == "text/html":
		if out.html == "" {
			out.html = decodeCharset(string(decoded), params["charset"])
		}
	case mediaType == "text/plain":
		if out.text == "" {
			out.text = decodeCharset(string(decoded), params["charset"])
		}
	}
}

func headerAddrList(h mail.Header, key string) []map[string]string {
	out := []map[string]string{}
	list, err := h.AddressList(key)
	if err != nil {
		return out
	}
	for _, a := range list {
		name := decodeWords(a.Name)
		if name == "" {
			name = a.Address
		}
		out = append(out, map[string]string{"name": name, "addr": a.Address})
	}
	return out
}

func parseMessage(raw []byte) (map[string]any, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	hdr := msg.Header
	parts := &parsedParts{attachments: []map[string]any{}}
	walkPart(textproto.MIMEHeader(hdr), msg.Body, parts)

	subject := decodeWords(hdr.Get("Subject"))
	if subject == "" {
		subject = "(no subject)"
	}
	fromName, fromAddr := "", ""
	if list, err := hdr.AddressList("From"); err == nil && len(list) > 0 {
		fromAddr = list[0].Address
		fromName = decodeWords(list[0].Name)
		if fromName == "" {
			fromName = fromAddr
		}
	} else if a, err := mail.ParseAddress(decodeWords(hdr.Get("From"))); err == nil {
		fromAddr, fromName = a.Address, a.Name
	}
	dateISO, dateRaw := "", hdr.Get("Date")
	if t, err := hdr.Date(); err == nil {
		dateISO = t.Format(time.RFC3339)
	}

	return map[string]any{
		"subject":     subject,
		"from_name":   fromName,
		"from_addr":   fromAddr,
		"to":          headerAddrList(hdr, "To"),
		"cc":          headerAddrList(hdr, "Cc"),
		"date":        dateISO,
		"date_raw":    dateRaw,
		"body_html":   sanitizeHTML(parts.html),
		"body_text":   parts.text,
		"attachments": parts.attachments,
		"message_id":  hdr.Get("Message-Id"),
	}, nil
}

var (
	reEventHandler = regexp.MustCompile(`(?i)\son\w+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	reJSURI        = regexp.MustCompile(`(?i)(href|src|action|formaction)\s*=\s*["']?\s*javascript:[^"'>]*["']?`)
	reAnchor       = regexp.MustCompile(`(?i)<a\s+([^>]*?)>`)
	reVoidTags     = regexp.MustCompile(`(?i)<(link|meta|input|button)\b[^>]*/?>`)
)

// sanitizeHTML strips scripts/iframes/forms, event handlers and javascript: URIs.
func sanitizeHTML(html string) string {
	if html == "" {
		return ""
	}
	cleaned := html
	for _, tag := range []string{"script", "iframe", "object", "embed", "style", "form"} {
		reBlock := regexp.MustCompile(`(?is)<` + tag + `[^>]*>.*?</` + tag + `>`)
		cleaned = reBlock.ReplaceAllString(cleaned, "")
		reOpen := regexp.MustCompile(`(?is)<` + tag + `[^>]*/?>`)
		cleaned = reOpen.ReplaceAllString(cleaned, "")
	}
	cleaned = reVoidTags.ReplaceAllString(cleaned, "")
	cleaned = reEventHandler.ReplaceAllString(cleaned, "")
	cleaned = reJSURI.ReplaceAllString(cleaned, `$1="#"`)
	cleaned = reAnchor.ReplaceAllStringFunc(cleaned, func(m string) string {
		return m[:len(m)-1] + ` target="_blank" rel="noopener noreferrer nofollow">`
	})
	return cleaned
}
