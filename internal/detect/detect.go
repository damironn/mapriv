// Package detect resolves the IMAP server for an email domain.
// Chain: built-in provider map -> cached result -> Mozilla autoconfig ->
// DNS SRV -> MX derivation -> common hostname probing -> OCN smart patterns.
package detect

import (
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"mapriv/internal/providers"
	"mapriv/internal/store"
)

type Result struct {
	Host   string
	Port   int
	Method string
}

const dialTimeout = 3 * time.Second

var httpClient = &http.Client{Timeout: 4 * time.Second}

var commonPatterns = []string{
	"imap.%s", "imap4.%s", "mail.%s", "mx.%s",
	"imaps.%s", "secure.%s", "ssl.%s",
	"webmail.%s", "email.%s", "pop.%s", "pop3.%s",
	"in.%s", "inbound.%s", "%s",
}

func ProbeTCP(host string, port int) bool {
	if host == "" || port <= 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)), dialTimeout)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

type autoconfigXML struct {
	Servers []struct {
		Type     string `xml:"type,attr"`
		Hostname string `xml:"hostname"`
		Port     int    `xml:"port"`
	} `xml:"emailProvider>incomingServer"`
}

func tryAutoconfig(domain string) *Result {
	urls := []string{
		"https://autoconfig.thunderbird.net/v1.1/" + domain,
		fmt.Sprintf("https://autoconfig.%s/mail/config-v1.1.xml?emailaddress=user@%s", domain, domain),
		fmt.Sprintf("https://%s/.well-known/autoconfig/mail/config-v1.1.xml", domain),
	}
	for _, u := range urls {
		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "Mapriv/1.0")
		resp, err := httpClient.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		if resp.StatusCode != 200 {
			continue
		}
		var cfg autoconfigXML
		if err := xml.Unmarshal(body, &cfg); err != nil {
			continue
		}
		for _, s := range cfg.Servers {
			if !strings.EqualFold(s.Type, "imap") {
				continue
			}
			host := strings.TrimSpace(strings.ReplaceAll(s.Hostname, "%EMAILDOMAIN%", domain))
			if host == "" {
				continue
			}
			port := s.Port
			if port == 0 {
				port = 993
			}
			return &Result{Host: host, Port: port, Method: "autoconfig"}
		}
	}
	return nil
}

func trySRV(domain string) *Result {
	for _, svc := range []struct {
		name string
		port int
	}{{"imaps", 993}, {"imap", 143}} {
		_, addrs, err := net.LookupSRV(svc.name, "tcp", domain)
		if err != nil || len(addrs) == 0 {
			continue
		}
		sort.Slice(addrs, func(i, j int) bool {
			if addrs[i].Priority != addrs[j].Priority {
				return addrs[i].Priority < addrs[j].Priority
			}
			return addrs[i].Weight > addrs[j].Weight
		})
		for _, a := range addrs {
			host := strings.TrimSuffix(a.Target, ".")
			if host == "" {
				continue
			}
			port := int(a.Port)
			if port == 0 {
				port = svc.port
			}
			if ProbeTCP(host, port) {
				return &Result{Host: host, Port: port, Method: "dns_srv"}
			}
		}
	}
	return nil
}

func tryMX(domain string) *Result {
	recs, err := net.LookupMX(domain)
	if err != nil || len(recs) == 0 {
		return nil
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Pref < recs[j].Pref })
	for _, r := range recs {
		mxHost := strings.TrimSuffix(r.Host, ".")
		parts := strings.Split(mxHost, ".")
		parent := mxHost
		if len(parts) > 2 {
			parent = strings.Join(parts[len(parts)-2:], ".")
		}
		for _, cand := range []string{"imap." + parent, mxHost, "mail." + parent} {
			if ProbeTCP(cand, 993) {
				return &Result{Host: cand, Port: 993, Method: "mx_derive"}
			}
		}
	}
	return nil
}

func tryPatterns(domain string) *Result {
	cands := make([]string, 0, len(commonPatterns))
	seen := map[string]bool{}
	for _, p := range commonPatterns {
		c := fmt.Sprintf(p, domain)
		if !seen[c] {
			seen[c] = true
			cands = append(cands, c)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	type hit struct{ host string }
	hits := make(chan hit, len(cands))
	sem := make(chan struct{}, 6)
	deadline := time.Now().Add(8 * time.Second)
	for _, c := range cands {
		wg.Add(1)
		go func(host string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if time.Now().After(deadline) {
				return
			}
			if ProbeTCP(host, 993) {
				hits <- hit{host}
			}
		}(c)
	}
	wg.Wait()
	close(hits)
	var found []string
	for h := range hits {
		mu.Lock()
		found = append(found, h.host)
		mu.Unlock()
	}
	if len(found) == 0 {
		return nil
	}
	preferred := []string{"imap.", "imaps.", "mail.", "secure.", "ssl."}
	rank := func(h string) int {
		for i, p := range preferred {
			if strings.HasPrefix(h, p) {
				return i
			}
		}
		return 99
	}
	sort.Slice(found, func(i, j int) bool { return rank(found[i]) < rank(found[j]) })
	return &Result{Host: found[0], Port: 993, Method: "pattern_probe"}
}

func tryOCN(domain string) *Result {
	sub := strings.TrimSuffix(domain, ".ocn.ne.jp")
	pats := []string{
		"mail." + sub + ".ocn.ne.jp", sub + ".ocn.ne.jp", "pop." + sub + ".ocn.ne.jp",
		"imap." + sub + ".ocn.ne.jp", "secure." + sub + ".ocn.ne.jp", "ssl." + sub + ".ocn.ne.jp",
		"webmail." + sub + ".ocn.ne.jp", "imap4." + sub + ".ocn.ne.jp",
	}
	pats = append(pats, "mail.ocn.ne.jp", "imap.ocn.ne.jp", "pop.ocn.ne.jp", "secure.ocn.ne.jp")
	hits := make(chan string, len(pats))
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for _, p := range pats {
		wg.Add(1)
		go func(host string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ProbeTCP(host, 993) {
				hits <- host
			}
		}(p)
	}
	wg.Wait()
	close(hits)
	for h := range hits {
		return &Result{Host: h, Port: 993, Method: "ocn_smart"}
	}
	return &Result{Host: "mail." + sub + ".ocn.ne.jp", Port: 993, Method: "ocn_fallback"}
}

// Resolve finds the IMAP server for a domain. Never returns nil; falls back to imap.<domain>:993.
func Resolve(domain string, st *store.Store) *Result {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return nil
	}
	if s, ok := providers.Servers[domain]; ok {
		return &Result{Host: s.Host, Port: s.Port, Method: "builtin"}
	}
	if !strings.HasSuffix(domain, ".ocn.ne.jp") {
		for key, s := range providers.Servers {
			if strings.HasSuffix(domain, "."+key) {
				return &Result{Host: s.Host, Port: s.Port, Method: "builtin_suffix"}
			}
		}
	}
	if st != nil {
		if host, port, method, ok, err := st.GetIMAPCache(domain); err == nil && ok && host != "" {
			if method == "" {
				method = "cache"
			}
			return &Result{Host: host, Port: port, Method: method}
		}
	}

	chain := []func(string) *Result{tryAutoconfig, trySRV, tryMX, tryPatterns}
	if strings.HasSuffix(domain, ".ocn.ne.jp") {
		chain = append([]func(string) *Result{tryOCN}, chain...)
	}
	for _, fn := range chain {
		if res := fn(domain); res != nil && res.Host != "" {
			if st != nil {
				_ = st.PutIMAPCache(domain, res.Host, res.Port, res.Method)
			}
			return res
		}
	}
	return &Result{Host: "imap." + domain, Port: 993, Method: "fallback"}
}
