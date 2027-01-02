package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"mapriv/internal/imapx"
)

func (s *Server) mailboxCreds(r *http.Request) (imapx.Creds, bool) {
	sess := s.mb.get(bearer(r))
	if sess == nil {
		return imapx.Creds{}, false
	}
	return imapx.Creds{
		Email: sess.Email, Password: sess.Password, Host: sess.Host, Port: sess.Port,
		Deadline: time.Now().Add(imapx.RequestBudget),
	}, true
}

// mailboxError writes an IMAP failure as JSON. Upstream failures map to 503,
// not 502: Cloudflare replaces origin 502 responses with its branded error
// page, hiding the real error from clients. MailboxError.Status carries
// explicit codes such as 404 for a missing message.
func mailboxError(w http.ResponseWriter, err error) {
	var me *imapx.MailboxError
	if errors.As(err, &me) {
		status := me.Status
		if status == 0 {
			status = 503
		}
		fail(w, status, me.Msg)
		return
	}
	fail(w, 503, err.Error())
}

func (s *Server) handleMailboxLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	email := strings.TrimSpace(req.Email)
	if email == "" || req.Password == "" {
		fail(w, 400, "Email and password required")
		return
	}
	if !strings.Contains(email, "@") {
		fail(w, 400, "Invalid email address")
		return
	}
	creds, err := imapx.Authenticate(s.st, email, req.Password)
	if err != nil {
		msg := err.Error()
		if me, okE := err.(*imapx.MailboxError); okE {
			msg = me.Msg
		}
		fail(w, 401, msg)
		return
	}
	token := s.mb.create(email, req.Password, creds.Host, creds.Port)
	ok(w, map[string]any{"token": token, "email": email, "server": creds.Server()})
}

func (s *Server) handleMailboxLogout(w http.ResponseWriter, r *http.Request) {
	s.mb.destroy(bearer(r))
	ok(w, nil)
}

func (s *Server) handleMailboxOverview(w http.ResponseWriter, r *http.Request) {
	creds, found := s.mailboxCreds(r)
	if !found {
		fail(w, 401, "Session expired")
		return
	}
	data, err := imapx.FolderOverview(creds)
	if err != nil {
		mailboxError(w, err)
		return
	}
	payload := map[string]any{"email": creds.Email, "server": creds.Server()}
	for k, v := range data {
		payload[k] = v
	}
	ok(w, payload)
}

func (s *Server) handleMailboxFolders(w http.ResponseWriter, r *http.Request) {
	creds, found := s.mailboxCreds(r)
	if !found {
		fail(w, 401, "Session expired")
		return
	}
	folders, err := imapx.ListFolders(creds)
	if err != nil {
		mailboxError(w, err)
		return
	}
	ok(w, map[string]any{"folders": folders})
}

func (s *Server) handleMailboxMessages(w http.ResponseWriter, r *http.Request) {
	creds, found := s.mailboxCreds(r)
	if !found {
		fail(w, 401, "Session expired")
		return
	}
	folder := r.URL.Query().Get("folder")
	if folder == "" {
		folder = "INBOX"
	}
	limit := queryInt(r, "limit", 25)
	if limit < 1 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	offset := queryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := imapx.ListMessages(creds, folder, limit, offset, query)
	if err != nil {
		mailboxError(w, err)
		return
	}
	res["limit"] = limit
	res["offset"] = offset
	ok(w, res)
}

func (s *Server) handleMailboxMessage(w http.ResponseWriter, r *http.Request) {
	creds, found := s.mailboxCreds(r)
	if !found {
		fail(w, 401, "Session expired")
		return
	}
	uid, okUID := pathInt(r, "uid")
	if !okUID {
		fail(w, 400, "Invalid UID")
		return
	}
	folder := r.URL.Query().Get("folder")
	if folder == "" {
		folder = "INBOX"
	}
	msg, err := imapx.FetchMessage(creds, folder, uint32(uid), true)
	if err != nil {
		mailboxError(w, err)
		return
	}
	ok(w, map[string]any{"message": enrichMessage(msg)})
}

func (s *Server) handleMailboxDelete(w http.ResponseWriter, r *http.Request) {
	creds, found := s.mailboxCreds(r)
	if !found {
		fail(w, 401, "Session expired")
		return
	}
	var req struct {
		Folder    string `json:"folder"`
		UIDs      []any  `json:"uids"`
		Permanent bool   `json:"permanent"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	folder := strings.TrimSpace(req.Folder)
	if folder == "" {
		folder = "INBOX"
	}
	if len(req.UIDs) == 0 {
		fail(w, 400, "No UIDs provided")
		return
	}
	uids := make([]uint32, 0, len(req.UIDs))
	for _, raw := range req.UIDs {
		n, isInt := toInt(raw)
		if !isInt || n <= 0 {
			fail(w, 400, "Invalid UID")
			return
		}
		uids = append(uids, uint32(n))
	}
	res, err := imapx.DeleteMessages(creds, folder, uids, req.Permanent)
	if err != nil {
		mailboxError(w, err)
		return
	}
	ok(w, res)
}
