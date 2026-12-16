package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func TestDeliveriesAreIdempotentPerVersion(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zone := zones[0].ID
	a, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone, DisplayName: "Andrea", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	sched, err := st.SaveSchedule(ctx, store.NewSchedule{
		WeekStart: testWeek, Publish: true, Rules: []byte(`{}`), Days: weekOf(a.ID, zone, 540),
	})
	if err != nil {
		t.Fatal(err)
	}

	for range 2 { // queueing again is harmless
		if err := st.QueueDeliveries(ctx, sched.ID, []int64{a.ID}, store.ChannelTelegram); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := st.ScheduleDeliveries(ctx, sched.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != store.DeliveryPending || rows[0].Employee != "Andrea" {
		t.Fatalf("deliveries = %+v, %v", rows, err)
	}

	d, err := st.ClaimDelivery(ctx, sched.ID, a.ID, store.ChannelTelegram)
	if err != nil || d.Attempts != 1 {
		t.Fatalf("claim = %+v, %v", d, err)
	}
	if err := st.FinishDelivery(ctx, d.ID, store.DeliveryFailed, "", strings.Repeat("x", 500), time.Now()); err != nil {
		t.Fatal(err)
	}
	d, err = st.ClaimDelivery(ctx, sched.ID, a.ID, store.ChannelTelegram)
	if err != nil || d.Attempts != 2 || d.Status != store.DeliveryFailed || len(d.Error) != 300 {
		t.Fatalf("second claim = %+v, %v", d, err)
	}
	hash := strings.Repeat("a", 64)
	if err := st.FinishDelivery(ctx, d.ID, store.DeliverySent, hash, "", time.Now()); err != nil {
		t.Fatal(err)
	}

	// Sent: nobody can claim it again, requeueing keeps it, and a late failure
	// does not undo it.
	if _, err := st.ClaimDelivery(ctx, sched.ID, a.ID, store.ChannelTelegram); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("claim of a sent delivery: %v", err)
	}
	if err := st.QueueDeliveries(ctx, sched.ID, []int64{a.ID}, store.ChannelTelegram); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishDelivery(ctx, d.ID, store.DeliveryFailed, "", "late", time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, err = st.ScheduleDeliveries(ctx, sched.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != store.DeliverySent || rows[0].SentAt == nil || rows[0].Attempts != 2 {
		t.Fatalf("after sending: %+v, %v", rows, err)
	}
	if got, err := st.LastSentHash(ctx, testWeek, a.ID, store.ChannelTelegram); err != nil || got != hash {
		t.Errorf("LastSentHash = %q, %v", got, err)
	}
	if _, err := st.LastSentHash(ctx, testWeek.AddDate(0, 0, 7), a.ID, store.ChannelTelegram); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("LastSentHash of another week: %v", err)
	}
}

func TestTelegramLinksListAndAdminRevoke(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zones[0].ID, DisplayName: "Andrea", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateAdmin(ctx, "ana@example.org", testHash)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	l, err := st.RequestTelegramLink(ctx, store.TelegramLink{
		EmployeeID: a.ID, TelegramUserID: 501, ChatID: 9001, RequestedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.TelegramLinks(ctx, store.LinkPending, now); err != nil || len(got) != 1 || got[0].EmployeeName != "Andrea" {
		t.Fatalf("pending = %+v, %v", got, err)
	}
	if got, err := st.TelegramLinks(ctx, store.LinkPending, now.Add(2*time.Hour)); err != nil || len(got) != 0 {
		t.Errorf("an expired request is listed: %+v, %v", got, err)
	}
	if _, err := st.RevokeTelegramLinkByAdmin(ctx, l.ID, admin.ID, now); !errors.Is(err, store.ErrLinkNotPending) {
		t.Errorf("revoking a pending request: %v", err)
	}
	if _, err := st.DecideTelegramLink(ctx, l.ID, admin.ID, true, "web", now); err != nil {
		t.Fatal(err)
	}
	if got, err := st.TelegramLinks(ctx, store.LinkApproved, now); err != nil || len(got) != 1 {
		t.Fatalf("approved = %+v, %v", got, err)
	}
	if chats, err := st.ApprovedTelegramChats(ctx, []int64{a.ID}); err != nil || chats[a.ID] != 9001 {
		t.Errorf("chats = %v, %v", chats, err)
	}
	if _, err := st.RevokeTelegramLinkByAdmin(ctx, l.ID, admin.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RevokeTelegramLinkByAdmin(ctx, l.ID, admin.ID, now); !errors.Is(err, store.ErrLinkNotPending) {
		t.Errorf("revoking twice: %v", err)
	}
	if _, err := st.RevokeTelegramLinkByAdmin(ctx, l.ID+100, admin.ID, now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("revoking a missing link: %v", err)
	}
	if chats, _ := st.ApprovedTelegramChats(ctx, []int64{a.ID}); len(chats) != 0 {
		t.Errorf("chats after revoke = %v", chats)
	}
}

func TestEmailRecipientsNeedAddressOptInAndActive(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, email string, optIn, active bool) int64 {
		t.Helper()
		e, err := st.CreateEmployee(ctx, nil, store.Employee{
			ZoneID: zones[0].ID, DisplayName: name, Email: email, EmailOptIn: optIn, Active: active,
		})
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	ok := mk("Con Permiso", "ok@example.org", true, true)
	noOpt := mk("Sin Permiso", "no@example.org", false, true)
	noMail := mk("Sin Correo", "", false, true) // the schema forbids opt-in without an address
	inactive := mk("Inactiva", "off@example.org", true, false)

	got, err := st.EmailRecipients(ctx, []int64{ok, noOpt, noMail, inactive})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[ok].Email != "ok@example.org" || got[ok].Name != "Con Permiso" {
		t.Fatalf("recipients = %+v", got)
	}
}
