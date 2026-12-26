package checkrun

import (
	"path/filepath"
	"testing"

	"mapriv/internal/store"
)

func TestRestoresLastJobOnStartup(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	jobID, err := st.CreateJob(1, 3, "invoice,code")
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := st.FinishJob(jobID, "completed", 2, 1, 1, 1); err != nil {
		t.Fatalf("finish job: %v", err)
	}
	a := &store.Account{
		Email: "a@real.tld", Password: "pw1", Server: "imap.real.tld:993", Status: "valid",
		MessageCount: 7, KeywordFound: true, TotalKeyword: 2, Match: "keyword_match",
		JobID: jobID, UserID: 1, IsPublic: true,
	}
	if _, err := st.UpsertAccount(a); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, err := st.UpsertAccount(&store.Account{
		Email: "b@real.tld", Password: "pw2", Server: "imap.real.tld:993", Status: "valid",
		MessageCount: 1, Match: "no_keyword_match", JobID: jobID, UserID: 1, IsPublic: true,
	}); err != nil {
		t.Fatalf("upsert 2: %v", err)
	}

	m := New(st)
	got := m.Status()
	if got["running"] != false {
		t.Fatalf("restored manager must not be running: %v", got)
	}
	if got["job_id"].(int64) != jobID || got["total"].(int) != 3 {
		t.Fatalf("job meta not restored: %v", got)
	}
	if got["valid_count"].(int) != 2 || got["invalid_count"].(int) != 1 || got["total_checked"].(int) != 3 {
		t.Fatalf("counters not restored: %v", got)
	}
	if got["valid_with_keyword"].(int) != 1 || got["valid_no_keyword"].(int) != 1 {
		t.Fatalf("keyword counters not restored: %v", got)
	}
	rows, ok := got["valid_emails"].([]ValidRow)
	if !ok || len(rows) != 2 {
		t.Fatalf("expected 2 restored rows, got %v", got["valid_emails"])
	}
	if rows[0].Email != "a@real.tld" || rows[0].Password != "pw1" || !rows[0].IsPublic || rows[0].MessageCount != 7 {
		t.Fatalf("first restored row wrong: %+v", rows[0])
	}
	if rows[0].Timestamp == "" {
		t.Fatalf("expected a restored timestamp")
	}
	if txt := m.ValidText(); txt == "" {
		t.Fatalf("expected valid text export after restore")
	}
}

func TestStaleRunningJobMarkedInterrupted(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	// Simulate a job that was running when the process died.
	jobID, _ := st.CreateJob(1, 5, "")
	if _, err := st.UpsertAccount(&store.Account{Email: "x@real.tld", Password: "p", Status: "valid",
		JobID: jobID, UserID: 1, IsPublic: true}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	m := New(st)
	jobs, err := st.ListJobs(1, 5)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs: %v %v", jobs, err)
	}
	if jobs[0].Status != "interrupted" || jobs[0].ID != jobID {
		t.Fatalf("expected interrupted job, got %+v", jobs[0])
	}
	if got := m.Status(); got["running"] != false {
		t.Fatalf("manager should be idle after restart: %v", got)
	}
}
