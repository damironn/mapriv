package imapx

import (
	"fmt"
	"io"
	"mime"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"

	"mapriv/internal/detect"
	"mapriv/internal/store"
)

// Creds identifies an IMAP account plus its resolved server.
type Creds struct {
	Email    string
	Password string
	Host     string
	Port     int
	// Deadline caps the whole operation across every IMAP command. Zero uses
	// RequestBudget from the moment the operation starts.
	Deadline time.Time
}

func (c Creds) Server() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// MailboxError carries user-facing IMAP errors. Status is an optional HTTP
// status hint for handlers; zero defaults to 503 (upstream mailbox failed).
// 502 is never used: Cloudflare replaces origin 502 pages with its own error.
type MailboxError struct {
	Msg    string
	Status int
}

func (e *MailboxError) Error() string { return e.Msg }

func werr(format string, a ...any) error { return &MailboxError{Msg: fmt.Sprintf(format, a...)} }

func notFound(format string, a ...any) error {
	return &MailboxError{Msg: fmt.Sprintf(format, a...), Status: 404}
}

func (c Creds) deadline() time.Time {
	if !c.Deadline.IsZero() {
		return c.Deadline
	}
	return time.Now().Add(RequestBudget)
}

// arm clamps cl's per-command timeout to the remaining request budget so a
// slow mailbox server cannot push an HTTP handler past the tunnel timeout.
func arm(cl *client.Client, deadline time.Time) error {
	rem := time.Until(deadline)
	if rem <= 0 {
		return werr("Mailbox server timed out, try again")
	}
	if rem < CmdTimeout {
		cl.Timeout = rem
	} else {
		cl.Timeout = CmdTimeout
	}
	return nil
}

// finish ends an IMAP session: polite LOGOUT while budget remains, followed by
// Terminate so the TCP connection and its reader goroutine are always released.
func finish(cl *client.Client, deadline time.Time) {
	if cl == nil {
		return
	}
	if rem := time.Until(deadline); rem > 2*time.Second {
		if rem < CmdTimeout {
			cl.Timeout = rem
		}
		if cl.State() != imap.LogoutState {
			_ = cl.Logout()
		}
	}
	_ = cl.Terminate()
}

// CredsFor resolves the IMAP server for an email address.
func CredsFor(st *store.Store, email, password string) (Creds, error) {
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return Creds{}, werr("Invalid email address")
	}
	det := detect.Resolve(strings.ToLower(email[at+1:]), st)
	if det == nil {
		det = &detect.Result{Host: "imap." + strings.ToLower(email[at+1:]), Port: 993}
	}
	return Creds{Email: email, Password: password, Host: det.Host, Port: det.Port}, nil
}

func connect(c Creds) (*client.Client, error) {
	cl, err := Dial(c.Host, c.Port)
	if err != nil {
		return nil, werr("Connection error: %v", err)
	}
	if err := arm(cl, c.deadline()); err != nil {
		_ = cl.Terminate()
		return nil, err
	}
	if err := cl.Login(c.Email, c.Password); err != nil {
		_ = cl.Terminate()
		return nil, werr("Login failed: %v", err)
	}
	return cl, nil
}

// Authenticate verifies credentials and returns the server string.
func Authenticate(st *store.Store, email, password string) (Creds, error) {
	c, err := CredsFor(st, email, password)
	if err != nil {
		return c, err
	}
	cl, err := connect(c)
	if err != nil {
		return c, err
	}
	finish(cl, c.deadline())
	return c, nil
}

type Folder struct {
	Name  string `json:"name"`
	Slug  string `json:"slug"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

func classifyFolder(raw string) (slug, label string) {
	lower := strings.ToLower(raw)
	parts := strings.FieldsFunc(lower, func(r rune) bool { return r == '/' || r == '.' })
	base := lower
	if len(parts) > 0 {
		base = parts[len(parts)-1]
	}
	has := func(keys ...string) bool {
		for _, k := range keys {
			if base == k || strings.Contains(lower, k) {
				return true
			}
		}
		return false
	}
	switch {
	case has("inbox"):
		return "inbox", "Inbox"
	case has("sent", "sent items", "sent mail", "sent messages"):
		return "sent", "Sent"
	case has("draft", "drafts"):
		return "drafts", "Drafts"
	case has("trash", "deleted", "bin"):
		return "trash", "Trash"
	case has("junk", "spam"):
		return "spam", "Spam"
	case has("archive", "all mail"):
		return "archive", "Archive"
	}
	segs := strings.Split(raw, "/")
	return "other", segs[len(segs)-1]
}

func drainMessages(do func(ch chan *imap.Message) error) ([]*imap.Message, error) {
	ch := make(chan *imap.Message, 16)
	var out []*imap.Message
	done := make(chan struct{})
	go func() {
		for m := range ch {
			out = append(out, m)
		}
		close(done)
	}()
	err := do(ch)
	<-done
	return out, err
}

// ListFolders lists mailboxes with message counts.
func ListFolders(c Creds) ([]Folder, error) {
	deadline := c.deadline()
	cl, err := connect(c)
	if err != nil {
		return nil, err
	}
	defer finish(cl, deadline)

	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	infos, err := drainMailboxes(func(ch chan *imap.MailboxInfo) error { return cl.List("", "*", ch) })
	if err != nil || len(infos) == 0 {
		return []Folder{{Name: "INBOX", Slug: "inbox", Label: "Inbox"}}, nil
	}
	var folders []Folder
	seen := map[string]bool{}
	for _, info := range infos {
		slug, label := classifyFolder(info.Name)
		if seen[slug] && slug != "other" {
			continue
		}
		seen[slug] = true
		count := 0
		if arm(cl, deadline) == nil {
			if mbox, err := cl.Select(info.Name, true); err == nil && mbox != nil {
				count = int(mbox.Messages)
			}
		}
		folders = append(folders, Folder{Name: info.Name, Slug: slug, Label: label, Count: count})
	}
	order := map[string]int{"inbox": 0, "sent": 1, "drafts": 2, "archive": 3, "spam": 4, "trash": 5, "other": 9}
	sort.SliceStable(folders, func(i, j int) bool {
		oi, ok1 := order[folders[i].Slug]
		if !ok1 {
			oi = 8
		}
		oj, ok2 := order[folders[j].Slug]
		if !ok2 {
			oj = 8
		}
		if oi != oj {
			return oi < oj
		}
		return strings.ToLower(folders[i].Label) < strings.ToLower(folders[j].Label)
	})
	return folders, nil
}

func drainMailboxes(do func(ch chan *imap.MailboxInfo) error) ([]*imap.MailboxInfo, error) {
	ch := make(chan *imap.MailboxInfo, 16)
	var out []*imap.MailboxInfo
	done := make(chan struct{})
	go func() {
		for m := range ch {
			out = append(out, m)
		}
		close(done)
	}()
	err := do(ch)
	<-done
	return out, err
}

func decodeWords(s string) string {
	if s == "" || !strings.Contains(s, "=?") {
		return s
	}
	dec := new(mime.WordDecoder)
	if out, err := dec.DecodeHeader(s); err == nil {
		return out
	}
	return s
}

func addrJSON(a *imap.Address) map[string]string {
	if a == nil {
		return map[string]string{"name": "", "addr": ""}
	}
	addr := a.MailboxName + "@" + a.HostName
	name := decodeWords(a.PersonalName)
	if name == "" {
		name = addr
	}
	return map[string]string{"name": name, "addr": addr}
}

func addrListJSON(list []*imap.Address) []map[string]string {
	out := []map[string]string{}
	for _, a := range list {
		out = append(out, addrJSON(a))
	}
	return out
}

// ListMessages returns newest-first envelopes, paged with offset from the newest.
func ListMessages(c Creds, folder string, limit, offset int, query string) (map[string]any, error) {
	return listMessages(c, folder, limit, offset, query, nil, nil)
}

// ListMessagesFromDomains behaves like ListMessages but only includes envelopes
// whose sender address passes keep. Candidates are narrowed with a server-side
// FROM search over domains instead of fetching every envelope in a large
// mailbox; keep() then verifies each candidate exactly. totals and paging are
// computed over the filtered result.
func ListMessagesFromDomains(c Creds, folder string, limit, offset int, query string, domains []string, keep func(fromAddr string) bool) (map[string]any, error) {
	if keep == nil {
		return ListMessages(c, folder, limit, offset, query)
	}
	return listMessages(c, folder, limit, offset, query, keep, domains)
}

func envelopeJSON(m *imap.Message) map[string]any {
	env := m.Envelope
	if env == nil {
		env = new(imap.Envelope)
	}
	fromName, fromAddr := "", ""
	if len(env.From) > 0 {
		a := addrJSON(env.From[0])
		fromName, fromAddr = a["name"], a["addr"]
	}
	unread := true
	flagged, answered := false, false
	for _, f := range m.Flags {
		switch strings.ToLower(f) {
		case `\seen`:
			unread = false
		case `\flagged`:
			flagged = true
		case `\answered`:
			answered = true
		}
	}
	subject := decodeWords(env.Subject)
	if subject == "" {
		subject = "(no subject)"
	}
	return map[string]any{
		"uid":        m.Uid,
		"subject":    subject,
		"from_name":  fromName,
		"from_addr":  fromAddr,
		"to":         strings.Join(envTo(env), ", "),
		"date":       isoDate(env.Date),
		"date_raw":   env.Date.Format(time.RFC1123Z),
		"size":       m.Size,
		"flags":      strings.Join(m.Flags, " "),
		"unread":     unread,
		"flagged":    flagged,
		"answered":   answered,
		"message_id": env.MessageId,
	}
}

func fetchEnvelopes(cl *client.Client, uids []uint32) ([]map[string]any, error) {
	set := new(imap.SeqSet)
	for _, u := range uids {
		set.AddNum(u)
	}
	items := []imap.FetchItem{imap.FetchUid, imap.FetchFlags, imap.FetchRFC822Size, imap.FetchEnvelope}
	msgs, err := drainMessages(func(ch chan *imap.Message) error { return cl.UidFetch(set, items, ch) })
	if err != nil {
		return nil, werr("Fetch failed: %v", err)
	}
	order := map[uint32]int{}
	for i, u := range uids {
		order[u] = i
	}
	sort.SliceStable(msgs, func(i, j int) bool { return order[msgs[i].Uid] < order[msgs[j].Uid] })
	out := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, envelopeJSON(m))
	}
	return out, nil
}

func listMessages(c Creds, folder string, limit, offset int, query string, keep func(fromAddr string) bool, domains []string) (map[string]any, error) {
	if folder == "" {
		folder = "INBOX"
	}
	deadline := c.deadline()
	cl, err := connect(c)
	if err != nil {
		return nil, err
	}
	defer finish(cl, deadline)

	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	if _, err := cl.Select(folder, true); err != nil {
		return nil, werr("Cannot open folder: %s", folder)
	}
	var uids []uint32
	trimmedQuery := strings.TrimSpace(query)
	if keep != nil && len(domains) > 0 {
		uids, err = searchFromDomains(cl, domains, deadline)
		if err != nil {
			return nil, err
		}
		if trimmedQuery != "" {
			qu, qerr := searchQuery(cl, trimmedQuery, deadline)
			if qerr != nil {
				return nil, qerr
			}
			uids = intersectUIDs(uids, qu)
		}
	} else if trimmedQuery != "" {
		uids, err = searchQuery(cl, trimmedQuery, deadline)
		if err != nil {
			return nil, err
		}
	} else {
		if err := arm(cl, deadline); err != nil {
			return nil, err
		}
		uids, err = cl.UidSearch(imap.NewSearchCriteria())
		if err != nil {
			return nil, werr("Search failed: %v", err)
		}
	}
	if len(uids) == 0 {
		return map[string]any{"total": 0, "messages": []any{}, "folder": folder}, nil
	}
	// newest first
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	for i, j := 0, len(uids)-1; i < j; i, j = i+1, j-1 {
		uids[i], uids[j] = uids[j], uids[i]
	}
	if keep != nil {
		out := make([]map[string]any, 0, limit)
		matched := 0
		const batchSize = 200
		for start := 0; start < len(uids); start += batchSize {
			end := start + batchSize
			if end > len(uids) {
				end = len(uids)
			}
			if err := arm(cl, deadline); err != nil {
				return nil, err
			}
			page, err := fetchEnvelopes(cl, uids[start:end])
			if err != nil {
				return nil, err
			}
			for _, m := range page {
				addr, _ := m["from_addr"].(string)
				if !keep(addr) {
					continue
				}
				matched++
				if matched > offset && len(out) < limit {
					out = append(out, m)
				}
			}
		}
		return map[string]any{"total": matched, "messages": out, "folder": folder}, nil
	}
	total := len(uids)
	if offset >= total {
		return map[string]any{"total": total, "messages": []any{}, "folder": folder}, nil
	}
	if offset+limit > total {
		limit = total - offset
	}
	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	out, err := fetchEnvelopes(cl, uids[offset:offset+limit])
	if err != nil {
		return nil, err
	}
	return map[string]any{"total": total, "messages": out, "folder": folder}, nil
}

func envTo(env *imap.Envelope) []string {
	var out []string
	for _, a := range env.To {
		out = append(out, a.MailboxName+"@"+a.HostName)
	}
	return out
}

func isoDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func searchQuery(cl *client.Client, q string, deadline time.Time) ([]uint32, error) {
	q = strings.TrimSpace(q)
	fields := []string{"From", "To", "Subject"}
	for _, f := range fields {
		if err := arm(cl, deadline); err != nil {
			return nil, err
		}
		crit := imap.NewSearchCriteria()
		crit.Header.Set(f, q)
		if uids, err := cl.UidSearch(crit); err == nil && len(uids) > 0 {
			return uids, nil
		}
	}
	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	crit := imap.NewSearchCriteria()
	crit.Body = []string{q}
	if uids, err := cl.UidSearch(crit); err == nil {
		return uids, nil
	}
	return nil, nil
}

// searchFromDomains returns candidate UIDs whose From header contains any of
// the allowed domains. Server-side HEADER search keeps huge inboxes cheap;
// callers still verify every envelope with their exact keep() matcher.
func searchFromDomains(cl *client.Client, domains []string, deadline time.Time) ([]uint32, error) {
	seen := map[uint32]bool{}
	out := make([]uint32, 0)
	for _, d := range domains {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if err := arm(cl, deadline); err != nil {
			return nil, err
		}
		crit := imap.NewSearchCriteria()
		crit.Header.Set("From", d)
		uids, err := cl.UidSearch(crit)
		if err != nil {
			return nil, werr("Search failed: %v", err)
		}
		for _, u := range uids {
			if !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}
	return out, nil
}

func intersectUIDs(a, b []uint32) []uint32 {
	inB := make(map[uint32]bool, len(b))
	for _, u := range b {
		inB[u] = true
	}
	out := make([]uint32, 0, len(a))
	for _, u := range a {
		if inB[u] {
			out = append(out, u)
		}
	}
	return out
}

// FolderOverview returns folders plus the first inbox page.
func FolderOverview(c Creds) (map[string]any, error) {
	folders, err := ListFolders(c)
	if err != nil {
		return nil, err
	}
	initial, err := ListMessages(c, "INBOX", 25, 0, "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"folders": folders, "initial": initial}, nil
}

// FetchMessage returns a parsed message (HTML preferred) and optionally marks it seen.
func FetchMessage(c Creds, folder string, uid uint32, markSeen bool) (map[string]any, error) {
	if folder == "" {
		folder = "INBOX"
	}
	deadline := c.deadline()
	cl, err := connect(c)
	if err != nil {
		return nil, err
	}
	defer finish(cl, deadline)

	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	if _, err := cl.Select(folder, !markSeen); err != nil {
		return nil, werr("Cannot open folder: %s", folder)
	}
	section := &imap.BodySectionName{Peek: !markSeen}
	set := new(imap.SeqSet)
	set.AddNum(uid)
	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	msgs, err := drainMessages(func(ch chan *imap.Message) error {
		return cl.UidFetch(set, []imap.FetchItem{section.FetchItem(), imap.FetchFlags, imap.FetchUid}, ch)
	})
	if err != nil {
		return nil, werr("Fetch failed: %v", err)
	}
	if len(msgs) == 0 {
		return nil, notFound("Message not found")
	}
	m := msgs[0]
	lit := m.GetBody(section)
	if lit == nil {
		return nil, werr("Empty message")
	}
	raw, err := io.ReadAll(io.LimitReader(lit, 20<<20))
	if err != nil || len(raw) == 0 {
		return nil, werr("Empty message")
	}
	parsed, err := parseMessage(raw)
	if err != nil {
		return nil, werr("Parse error: %v", err)
	}
	if markSeen && arm(cl, deadline) == nil {
		_ = cl.UidStore(set, imap.AddFlags, []interface{}{imap.SeenFlag}, nil)
	}
	parsed["uid"] = fmt.Sprintf("%d", uid)
	parsed["flags"] = strings.Join(m.Flags, " ")
	return parsed, nil
}

func findTrashFolder(cl *client.Client, deadline time.Time) string {
	if err := arm(cl, deadline); err != nil {
		return ""
	}
	infos, err := drainMailboxes(func(ch chan *imap.MailboxInfo) error { return cl.List("", "*", ch) })
	if err != nil {
		return ""
	}
	best, bestRank := "", 9
	for _, info := range infos {
		attrs := strings.ToLower(strings.Join(info.Attributes, " "))
		base := strings.ToLower(info.Name)
		rank := 9
		if strings.Contains(attrs, `\trash`) {
			rank = 0
		} else {
			segs := strings.Split(base, "/")
			last := segs[len(segs)-1]
			switch last {
			case "trash", "deleted", "deleted items", "deleted messages", "bin":
				rank = 1
			default:
				if strings.Contains(last, "trash") || strings.Contains(last, "deleted") {
					rank = 2
				} else if strings.Contains(attrs, `\junk`) {
					rank = 3
				}
			}
		}
		if rank < bestRank {
			best, bestRank = info.Name, rank
		}
	}
	return best
}

// DeleteMessages moves to Trash (or expunges when permanent/in Trash).
func DeleteMessages(c Creds, folder string, uids []uint32, permanent bool) (map[string]any, error) {
	if len(uids) == 0 {
		return map[string]any{"moved": 0, "deleted": 0, "target": nil}, nil
	}
	if folder == "" {
		folder = "INBOX"
	}
	deadline := c.deadline()
	cl, err := connect(c)
	if err != nil {
		return nil, err
	}
	defer finish(cl, deadline)

	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	if _, err := cl.Select(folder, false); err != nil {
		return nil, werr("Cannot open folder: %s", folder)
	}
	set := new(imap.SeqSet)
	for _, u := range uids {
		set.AddNum(u)
	}
	expunge := func() {
		if arm(cl, deadline) == nil {
			_ = cl.Expunge(nil)
		}
	}
	lf := strings.ToLower(folder)
	inTrash := strings.Contains(lf, "trash") || strings.Contains(lf, "deleted") || lf == "bin" || lf == "junk" || lf == "spam"
	if permanent || inTrash {
		if err := arm(cl, deadline); err != nil {
			return nil, err
		}
		if err := cl.UidStore(set, imap.AddFlags, []interface{}{imap.DeletedFlag}, nil); err != nil {
			return nil, werr("Delete failed: %v", err)
		}
		expunge()
		return map[string]any{"moved": 0, "deleted": len(uids), "target": nil}, nil
	}
	trash := findTrashFolder(cl, deadline)
	if trash == "" {
		if err := arm(cl, deadline); err != nil {
			return nil, err
		}
		if err := cl.UidStore(set, imap.AddFlags, []interface{}{imap.DeletedFlag}, nil); err != nil {
			return nil, werr("Delete failed: %v", err)
		}
		expunge()
		return map[string]any{"moved": 0, "deleted": len(uids), "target": nil}, nil
	}
	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	if err := cl.UidMove(set, trash); err == nil {
		return map[string]any{"moved": len(uids), "deleted": 0, "target": trash}, nil
	}
	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	if err := cl.UidCopy(set, trash); err != nil {
		return nil, werr("Failed to copy to %s", trash)
	}
	if err := arm(cl, deadline); err != nil {
		return nil, err
	}
	if err := cl.UidStore(set, imap.AddFlags, []interface{}{imap.DeletedFlag}, nil); err != nil {
		return nil, werr("Delete failed: %v", err)
	}
	expunge()
	return map[string]any{"moved": len(uids), "deleted": 0, "target": trash}, nil
}
