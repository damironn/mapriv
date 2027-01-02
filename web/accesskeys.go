package web

import (
	"net/http"
	"strings"
	"time"

	"mapriv/internal/store"
)

// activeAccessKeyCount counts keys that exist and are not past their expiry.
func (s *Server) activeAccessKeyCount() (int, error) {
	keys, err := s.st.ListAccessKeys()
	if err != nil {
		return 0, err
	}
	nowT := time.Now().UTC()
	active := 0
	for _, k := range keys {
		if !k.Expired(nowT) {
			active++
		}
	}
	return active, nil
}

// GET /admin/keys — metadata for every free-mail access key. Expired keys are
// purged before listing; the purge deletes key rows only (no sessions/accounts).
func (s *Server) handleListAccessKeys(w http.ResponseWriter, r *http.Request) {
	nowT := time.Now().UTC()
	if _, err := s.st.PurgeExpiredAccessKeys(nowT); err != nil {
		fail(w, 500, err.Error())
		return
	}
	keys, err := s.st.ListAccessKeys()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(keys))
	active := 0
	for _, k := range keys {
		out = append(out, accessKeyView(k, nowT))
		if !k.Expired(nowT) {
			active++
		}
	}
	ok(w, map[string]any{
		"keys": out, "total": len(out), "active": active,
		"require_key": s.publicRequireKey(),
	})
}

// POST /admin/keys — generate a new key (or register a custom one). Existing
// keys keep working. The plaintext key is returned once; only its hash is stored.
func (s *Server) handleCreateAccessKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		Key        string `json:"key"`
		TTLMinutes *int   `json:"ttl_minutes"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) > publicAccessKeyMaxNameLen {
		fail(w, 400, "name is too long")
		return
	}
	key := strings.TrimSpace(req.Key)
	if key != "" {
		if len(key) < publicAccessKeyMinLen {
			fail(w, 400, "key must be at least 8 characters")
			return
		}
		if len(key) > publicAccessKeyMaxLen {
			fail(w, 400, "key is too long")
			return
		}
	} else {
		key = randToken(24)
	}
	ttl := 0
	if req.TTLMinutes != nil {
		ttl = *req.TTLMinutes
	}
	if ttl < 0 || ttl > publicAccessKeyMaxTTLMinutes {
		fail(w, 400, "ttl_minutes is out of range")
		return
	}
	nowT := time.Now().UTC()
	var expiresAt time.Time
	if ttl > 0 {
		expiresAt = nowT.Add(time.Duration(ttl) * time.Minute)
	}
	hash := hashPublicAccessKey(key)
	keys, err := s.st.ListAccessKeys()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	for _, k := range keys {
		if k.Hash == hash {
			fail(w, 400, "This access key already exists")
			return
		}
	}
	item, err := s.st.CreateAccessKey(name, hash, expiresAt, ttl > 0)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{
		"key":         key,
		"item":        accessKeyView(*item, nowT),
		"require_key": s.publicRequireKey(),
	})
}

// DELETE /admin/keys/{id} — revoke (delete) one key row. Existing mailbox
// sessions stay valid; only future claims using this key are rejected.
func (s *Server) handleRevokeAccessKey(w http.ResponseWriter, r *http.Request) {
	id, idOK := pathInt(r, "id")
	if !idOK || id <= 0 {
		fail(w, 400, "Invalid access key id")
		return
	}
	keys, err := s.st.ListAccessKeys()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	nowT := time.Now().UTC()
	var target *store.AccessKey
	active := 0
	for i := range keys {
		if !keys[i].Expired(nowT) {
			active++
		}
		if keys[i].ID == id {
			target = &keys[i]
		}
	}
	if target == nil {
		fail(w, 404, "Access key not found")
		return
	}
	if !target.Expired(nowT) && s.publicRequireKey() && active <= 1 {
		fail(w, 400, "Cannot revoke the last active access key while require-key is enabled; add another key or turn off require-key first")
		return
	}
	deleted, err := s.st.DeleteAccessKey(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if !deleted {
		fail(w, 404, "Access key not found")
		return
	}
	ok(w, map[string]any{"revoked": true, "id": id})
}
