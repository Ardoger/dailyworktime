package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

const testHash = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"

func TestAdminsAndSessions(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()

	a, err := st.CreateAdmin(ctx, "ana@example.org", testHash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAdmin(ctx, "ana@example.org", testHash); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("duplicate email: %v", err)
	}
	if _, err := st.CreateAdmin(ctx, "Bob@Example.org", testHash); err == nil {
		t.Error("an email that is not normalized was stored")
	}
	if _, err := st.CreateAdmin(ctx, "bob@example.org", "plain"); err == nil {
		t.Error("a non-argon2id hash was stored")
	}
	if got, err := st.AdminByEmail(ctx, "ana@example.org"); err != nil || got.ID != a.ID {
		t.Errorf("AdminByEmail = %+v, %v", got, err)
	}
	if _, err := st.AdminByID(ctx, a.ID+100); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("AdminByID missing: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	id := sha256.Sum256([]byte("token"))
	sess := store.Session{ID: id[:], Subject: store.SubjectAdmin, SubjectID: a.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	got, err := st.SessionByID(ctx, id[:])
	if err != nil || !bytes.Equal(got.ID, id[:]) || got.SubjectID != a.ID || !got.ExpiresAt.Equal(sess.ExpiresAt) {
		t.Fatalf("SessionByID = %+v, %v", got, err)
	}
	if err := st.TouchSession(ctx, id[:], now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.SessionByID(ctx, id[:]); !got.LastSeenAt.Equal(now.Add(time.Minute)) {
		t.Errorf("LastSeenAt = %v", got.LastSeenAt)
	}
	if n, err := st.DeleteExpiredSessions(ctx, now.Add(30*time.Minute)); err != nil || n != 0 {
		t.Errorf("DeleteExpiredSessions early = %d, %v", n, err)
	}

	// A new password with revocation closes every session of the admin.
	if err := st.SetAdminPassword(ctx, a.ID, testHash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionByID(ctx, id[:]); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session after password reset: %v", err)
	}
	if err := st.SetAdminPassword(ctx, a.ID+100, testHash, true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetAdminPassword missing admin: %v", err)
	}

	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if n, err := st.DeleteExpiredSessions(ctx, now.Add(time.Hour)); err != nil || n != 1 {
		t.Errorf("DeleteExpiredSessions = %d, %v", n, err)
	}

	list, err := st.ListAdmins(ctx)
	if err != nil || len(list) != 1 || list[0].Email != "ana@example.org" {
		t.Errorf("ListAdmins = %+v, %v", list, err)
	}
}

// SQL injection: hostile text travels as a parameter, so it matches nothing
// and is stored literally.
func TestHostileInputIsLiteral(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	if _, err := st.CreateAdmin(ctx, "ana@example.org", testHash); err != nil {
		t.Fatal(err)
	}

	for _, email := range []string{"' OR 1=1 --", "x' OR '1'='1", "'; DROP TABLE admins; --"} {
		if _, err := st.AdminByEmail(ctx, email); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("AdminByEmail(%q) = %v, want ErrNotFound", email, err)
		}
	}

	hostile := []string{"' OR 1=1 --", "'; DROP TABLE audit_log; --"}
	for _, s := range hostile {
		if err := st.RecordAudit(ctx, store.AuditEntry{Action: "test.literal", Target: s, Detail: map[string]string{"note": s}}); err != nil {
			t.Fatal(err)
		}
	}
	log, err := st.AuditLog(ctx, 10)
	if err != nil || len(log) != 2 {
		t.Fatalf("AuditLog = %+v, %v", log, err)
	}
	for i, rec := range log {
		want := hostile[len(hostile)-1-i]
		var detail map[string]string
		if err := json.Unmarshal(rec.Detail, &detail); err != nil {
			t.Fatal(err)
		}
		if rec.Target != want || detail["note"] != want || rec.AdminID != nil {
			t.Errorf("audit %d = %+v %s, want target %q", i, rec, rec.Detail, want)
		}
	}
	if list, err := st.ListAdmins(ctx); err != nil || len(list) != 1 {
		t.Errorf("admins after hostile input = %+v, %v", list, err)
	}
}

func TestAuditDefaults(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	a, err := st.CreateAdmin(ctx, "ana@example.org", testHash)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAudit(ctx, store.AuditEntry{AdminID: &a.ID, Action: "rules.update"}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAudit(ctx, store.AuditEntry{}); err == nil {
		t.Error("audit without action accepted")
	}
	log, err := st.AuditLog(ctx, 1)
	if err != nil || len(log) != 1 || log[0].AdminID == nil || *log[0].AdminID != a.ID || string(log[0].Detail) != "{}" {
		t.Errorf("AuditLog = %+v, %v", log, err)
	}
}
