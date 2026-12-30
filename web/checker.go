package web

import (
	"net/http"
	"sort"
	"strings"

	"mapriv/internal/checkrun"
	"mapriv/internal/detect"
	"mapriv/internal/providers"
)

func splitKeywords(raw string) []string {
	var out []string
	for _, k := range strings.Split(raw, ",") {
		k = strings.TrimSpace(k)
		if k != "" {
			out = append(out, k)
		}
	}
	return out
}

func (s *Server) handleStartCheck(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Combo           string `json:"combo"`
		Keywords        string `json:"keywords"`
		SaveWithKeyword *bool  `json:"save_with_keyword"`
		SaveNoKeyword   *bool  `json:"save_no_keyword"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	combos := checkrun.ParseCombos(req.Combo)
	if len(combos) == 0 {
		fail(w, 400, "No valid email:password combos provided")
		return
	}
	keywords := splitKeywords(req.Keywords)
	saveWithKeyword, saveNoKeyword := true, true
	if req.SaveWithKeyword != nil {
		saveWithKeyword = *req.SaveWithKeyword
	}
	if req.SaveNoKeyword != nil {
		saveNoKeyword = *req.SaveNoKeyword
	}

	if u.RefreshQuota() {
		_ = s.st.SaveUser(u)
	}
	if !u.HasUnlimited() && u.QuotaUsedToday+len(combos) > u.DailyQuota {
		remaining := u.DailyQuota - u.QuotaUsedToday
		if remaining < 0 {
			remaining = 0
		}
		writeJSON(w, 429, map[string]any{
			"success":         false,
			"error":           "Daily quota exceeded. " + itoa(remaining) + " checks left of " + itoa(u.DailyQuota) + ".",
			"quota_remaining": remaining,
		})
		return
	}
	if !u.HasUnlimited() {
		u.QuotaUsedToday += len(combos)
		_ = s.st.SaveUser(u)
	}

	threads := s.st.GetSettingInt("max_threads", 10)
	if threads < 1 {
		threads = 1
	}
	if threads > 100 {
		threads = 100
	}
	jobID, err := s.mgr.Start(u.ID, combos, keywords, threads, saveWithKeyword, saveNoKeyword)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	var remaining any
	if !u.HasUnlimited() {
		rem := u.DailyQuota - u.QuotaUsedToday
		if rem < 0 {
			rem = 0
		}
		remaining = rem
	}
	ok(w, map[string]any{
		"status": "started", "total": len(combos), "job_id": jobID,
		"quota_remaining": remaining, "unlimited": u.HasUnlimited(),
	})
}

func (s *Server) handleStopCheck(w http.ResponseWriter, r *http.Request) {
	s.mgr.Stop()
	ok(w, map[string]any{"status": "stopped"})
}

func (s *Server) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.mgr.Status())
}

func (s *Server) handleGetValidText(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{"text": s.mgr.ValidText()})
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	jobs, err := s.st.ListJobs(u.ID, 50)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.JSON())
	}
	ok(w, map[string]any{"jobs": out})
}

func (s *Server) handleDebugLog(w http.ResponseWriter, r *http.Request) {
	status := s.mgr.Status()
	rows, _ := status["valid_emails"].([]checkrun.ValidRow)
	out := []map[string]any{}
	for _, row := range rows {
		if row.Error != "" {
			out = append(out, map[string]any{"email": row.Email, "status": row.Status, "error": row.Error})
		}
	}
	ok(w, map[string]any{"debug_logs": out})
}

func (s *Server) handleDebugKeyword(w http.ResponseWriter, r *http.Request) {
	status := s.mgr.Status()
	rows, _ := status["valid_emails"].([]checkrun.ValidRow)
	out := []map[string]any{}
	for _, row := range rows {
		out = append(out, map[string]any{
			"email": row.Email, "inbox_count": row.MessageCount,
			"keyword_found": row.KeywordFound, "keyword_count": row.TotalKeyword,
			"error": row.Error,
		})
	}
	ok(w, map[string]any{"debug_keyword": out})
}

func (s *Server) handleDetectedSubdomains(w http.ResponseWriter, r *http.Request) {
	cache, err := s.st.ListIMAPCache()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	cached := map[string][]any{}
	for domain, info := range cache {
		host, _ := info["detected_server"].(string)
		port := 993
		if p, okP := info["port"].(int); okP {
			port = p
		}
		cached[domain] = []any{host, port}
	}
	ok(w, map[string]any{
		"detected_subdomains": cache,
		"cached_servers":      cached,
		"total_detected":      len(cache),
		"total_cached":        len(cached),
	})
}

func (s *Server) handleClearSubdomainCache(w http.ResponseWriter, r *http.Request) {
	if err := s.st.ClearIMAPCache(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{"message": "Subdomain cache cleared"})
}

func (s *Server) handleTestSubdomain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	if domain == "" {
		fail(w, 400, "Domain is required")
		return
	}
	res := detect.Resolve(domain, s.st)
	if res == nil {
		ok(w, map[string]any{"domain": domain, "detected_server": nil, "detection_info": nil})
		return
	}
	ok(w, map[string]any{
		"domain":          domain,
		"detected_server": []any{res.Host, res.Port},
		"detection_info": map[string]any{
			"detected_server": res.Host, "port": res.Port, "detection_method": res.Method,
		},
	})
}

func (s *Server) handleIMAPServers(w http.ResponseWriter, r *http.Request) {
	list := make([]map[string]any, 0, len(providers.Servers))
	for domain, srv := range providers.Servers {
		list = append(list, map[string]any{"domain": domain, "host": srv.Host, "port": srv.Port})
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i]["domain"].(string) < list[j]["domain"].(string)
	})
	ok(w, map[string]any{"total": len(list), "servers": list})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
