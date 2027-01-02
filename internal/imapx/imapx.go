// Package imapx implements the IMAP checker and webmail operations.
package imapx

import (
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"

	"mapriv/internal/detect"
	"mapriv/internal/store"
)

const (
	DialTimeout = 15 * time.Second
	CmdTimeout  = 20 * time.Second
	// RequestBudget bounds one IMAP operation end-to-end when the caller did
	// not set a Creds deadline, so HTTP responses are never cut off mid-flight.
	RequestBudget = 35 * time.Second
)

// TLSConfigFor builds the client TLS config. Tests override it to skip verification.
var TLSConfigFor = func(host string) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

// Dial opens a TLS IMAP connection with sane timeouts.
func Dial(host string, port int) (*client.Client, error) {
	d := &net.Dialer{Timeout: DialTimeout}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	c, err := client.DialWithDialerTLS(d, addr, TLSConfigFor(host))
	if err != nil {
		return nil, err
	}
	c.Timeout = CmdTimeout
	return c, nil
}

// closeClient ends an IMAP session. Client.Close is the IMAP CLOSE command
// (it keeps the TCP connection open), so always Terminate the socket after an
// optional polite LOGOUT.
func closeClient(c *client.Client, logout bool) {
	if c == nil {
		return
	}
	if logout && c.State() != imap.LogoutState {
		_ = c.Logout()
	}
	_ = c.Terminate()
}

// CheckResult is one credential check outcome.
type CheckResult struct {
	Status       string `json:"status"` // valid | invalid | error
	Server       string `json:"server"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	MessageCount int    `json:"message_count"`
	KeywordFound bool   `json:"keyword_found"`
	TotalKeyword int    `json:"total_keyword"`
	Match        string `json:"match"`
	Error        string `json:"error"`
	Method       string `json:"detection_method"`
}

func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, k := range []string{"timeout", "deadline", "connection", "eof", "no route", "refused", "unreachable", "network", "tls", "handshake", "broken pipe", "reset by peer"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// Check logs in with the given credentials, counts INBOX messages and searches keywords.
func Check(st *store.Store, email, password string, keywords []string) CheckResult {
	res := CheckResult{Status: "invalid"}
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		res.Status = "error"
		res.Error = "Invalid email address"
		return res
	}
	domain := strings.ToLower(email[at+1:])
	det := detect.Resolve(domain, st)
	if det == nil {
		det = &detect.Result{Host: "imap." + domain, Port: 993, Method: "fallback"}
	}
	res.Host, res.Port, res.Method = det.Host, det.Port, det.Method
	res.Server = fmt.Sprintf("%s:%d", det.Host, det.Port)

	c, err := Dial(det.Host, det.Port)
	if err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res
	}
	defer closeClient(c, true)

	if err := c.Login(email, password); err != nil {
		if isNetworkError(err) {
			res.Status = "error"
		} else {
			res.Status = "invalid"
		}
		res.Error = err.Error()
		return res
	}
	res.Status = "valid"

	mbox, err := c.Select("INBOX", true)
	if err != nil {
		res.Error = "Inbox error: " + err.Error()
		return res
	}
	res.MessageCount = int(mbox.Messages)

	if len(keywords) > 0 && keywords[0] != "" {
		kw := keywords[0]
		for _, crit := range keywordCriteria(kw) {
			uids, err := c.UidSearch(crit)
			if err != nil {
				continue
			}
			res.TotalKeyword = len(uids)
			if len(uids) > 0 {
				res.KeywordFound = true
			}
			break
		}
		res.Match = "no_keyword_match"
		if res.KeywordFound {
			res.Match = "keyword_match"
		}
	} else {
		res.Match = "no_keywords_provided"
	}
	return res
}

// keywordCriteria mirrors the original fallback chain: BODY, TEXT, SUBJECT, HEADER SUBJECT.
func keywordCriteria(kw string) []*imap.SearchCriteria {
	c1 := imap.NewSearchCriteria()
	c1.Body = []string{kw}
	c2 := imap.NewSearchCriteria()
	c2.Text = []string{kw}
	c3 := imap.NewSearchCriteria()
	c3.Header.Set("Subject", kw)
	return []*imap.SearchCriteria{c1, c2, c3}
}
