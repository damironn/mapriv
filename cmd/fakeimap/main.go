// Command fakeimap runs a tiny in-memory TLS IMAP server for local demos.
//
//	go run ./cmd/fakeimap -addr 127.0.0.1:1993
//
// Default accounts: username@test.local / password and user2@test.local / password2
// (both map to the same in-memory INBOX with 6 messages).
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/server"
)

type aliasBackend struct {
	be       *memory.Backend
	accounts map[string]string // email -> password
}

func (b *aliasBackend) Login(_ *imap.ConnInfo, username, password string) (backend.User, error) {
	if pw, exists := b.accounts[username]; exists && pw == password {
		return b.be.Login(nil, "username", "password")
	}
	return b.be.Login(nil, username, password)
}

// parseAccounts reads "email:password,email2:password2".
func parseAccounts(spec string) map[string]string {
	out := map[string]string{}
	for _, part := range bytes.Split([]byte(spec), []byte(",")) {
		line := string(bytes.TrimSpace(part))
		if line == "" {
			continue
		}
		email, pw, found := bytes.Cut([]byte(line), []byte(":"))
		if !found || len(email) == 0 || len(pw) == 0 {
			log.Fatalf("bad -accounts entry %q (want email:password)", line)
		}
		out[string(bytes.TrimSpace(email))] = string(bytes.TrimSpace(pw))
	}
	return out
}

type litReader struct {
	r *bytes.Reader
	n int
}

func (l litReader) Read(p []byte) (int, error) { return l.r.Read(p) }
func (l litReader) Len() int                   { return l.n }

const invoiceMsg = "From: Billing <billing@shop.test>\r\n" +
	"To: username@test.local\r\n" +
	"Subject: Invoice #42 ready\r\n" +
	"Date: Mon, 02 Jan 2026 10:00:00 +0000\r\n" +
	"Message-ID: <42@shop.test>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"\r\n" +
	"<p>Your <b>invoice #42</b> is ready. Total 120 USD.</p>\r\n"

func selfSigned(host string) tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost", host},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		log.Fatalf("cert: %v", err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		log.Fatalf("keypair: %v", err)
	}
	return cert
}

func main() {
	addr := flag.String("addr", "127.0.0.1:1993", "listen address")
	accounts := flag.String("accounts", "username@test.local:password,user2@test.local:password2",
		"comma separated email:password logins")
	flag.Parse()
	accs := parseAccounts(*accounts)

	be := memory.New()
	// memory backend seeds INBOX with one plain text message; add Trash + an HTML invoice.
	u, err := be.Login(nil, "username", "password")
	if err != nil {
		log.Fatalf("memory login: %v", err)
	}
	if err := u.CreateMailbox("Trash"); err != nil {
		log.Printf("create Trash: %v", err)
	}
	inbox, err := u.GetMailbox("INBOX")
	if err != nil {
		log.Fatalf("inbox: %v", err)
	}
	if err := inbox.CreateMessage(nil, time.Now(), litReader{r: bytes.NewReader([]byte(invoiceMsg)), n: len(invoiceMsg)}); err != nil {
		log.Fatalf("append: %v", err)
	}
	// A few more messages so the 5-newest limit on the free-mail page is visible.
	for i, subject := range []string{
		"Your verification code is 482913",
		"Welcome to Mapriv",
		"Security alert: new sign-in",
		"Newsletter #7 — weekly digest",
	} {
		msg := fmt.Sprintf("From: Service <%d@shop.test>\r\nTo: username@test.local\r\n"+
			"Subject: %s\r\nDate: Mon, 02 Jan 2026 1%d:30:00 +0000\r\n"+
			"Message-ID: <extra%d@shop.test>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
			i+1, subject, i+1, i+1, subject)
		if err := inbox.CreateMessage(nil, time.Now(), litReader{r: bytes.NewReader([]byte(msg)), n: len(msg)}); err != nil {
			log.Fatalf("append extra: %v", err)
		}
	}

	host, _, _ := net.SplitHostPort(*addr)
	cert := selfSigned(host)
	ln, err := tls.Listen("tcp", *addr, &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	srv := server.New(&aliasBackend{be: be, accounts: accs})
	srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	log.Printf("fake IMAP (TLS) on %s — %d accounts", *addr, len(accs))
	log.Fatal(srv.Serve(ln))
}
