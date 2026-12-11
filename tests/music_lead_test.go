package tests

import (
	"bytes"
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/vilisseranen/castellers/controller"
	"github.com/vilisseranen/castellers/model"
)

func TestOnlyAdminSetsMusicLead(t *testing.T) {
	h.clearTables()
	memberToken := h.addAMember()
	adminToken := h.addAnAdmin()

	// A member cannot make themselves a leader of the musicians.
	m := h.getMemberAsMap(t, memberToken, "deadbeef")
	if m["musicLead"] != float64(0) {
		t.Fatalf("Expected musicLead to be 0. Got '%v'", m["musicLead"])
	}
	m["musicLead"] = 1
	h.putMember(t, memberToken, "deadbeef", m)
	m = h.getMemberAsMap(t, memberToken, "deadbeef")
	if m["musicLead"] != float64(0) {
		t.Errorf("A member changed their musicLead flag: got '%v'", m["musicLead"])
	}

	// An admin can, and the member keeps it when they update their profile.
	m = h.getMemberAsMap(t, adminToken, "deadbeef")
	m["musicLead"] = 1
	h.putMember(t, adminToken, "deadbeef", m)
	m = h.getMemberAsMap(t, memberToken, "deadbeef")
	m["musicLead"] = 0
	h.putMember(t, memberToken, "deadbeef", m)
	m = h.getMemberAsMap(t, memberToken, "deadbeef")
	if m["musicLead"] != float64(1) {
		t.Errorf("Expected musicLead to stay 1. Got '%v'", m["musicLead"])
	}
}

func memberUUIDs(list []model.Member) string {
	s := ""
	for _, member := range list {
		s += member.UUID
	}
	return s
}

func TestSummaryRecipients(t *testing.T) {
	members := []model.Member{
		{UUID: "a", Type: model.MEMBERSTYPEADMIN, Subscribed: 1},
		{UUID: "b", Type: model.MEMBERSTYPEREGULAR, Subscribed: 1, MusicLead: 1},
		{UUID: "c", Type: model.MEMBERSTYPEREGULAR, Subscribed: 1, Musician: 1},
		{UUID: "d", Type: model.MEMBERSTYPEADMIN, Subscribed: 0},
		{UUID: "e", Type: model.MEMBERSTYPEADMIN, Subscribed: 1, MusicLead: 1},
		{UUID: "f", Type: model.MEMBERSTYPEREGULAR, Subscribed: 0, MusicLead: 1},
	}
	practice := model.Event{Type: "practice"}
	music := model.Event{Type: model.EVENTSTYPEMUSIC}
	if got := memberUUIDs(controller.SummaryRecipients(practice, members)); got != "ae" {
		t.Errorf("Practice: expected the subscribed admins 'ae'. Got '%s'", got)
	}
	// Each recipient only once, even an admin who leads the musicians.
	if got := memberUUIDs(controller.SummaryRecipients(music, members)); got != "abe" {
		t.Errorf("Rehearsal: expected the admins and the leaders 'abe'. Got '%s'", got)
	}
}

func TestParticipationChangeRecipients(t *testing.T) {
	members := []model.Member{
		{UUID: "a", Type: model.MEMBERSTYPEADMIN, Subscribed: 1},
		{UUID: "b", Type: model.MEMBERSTYPEREGULAR, Subscribed: 1, MusicLead: 1},
		{UUID: "c", Type: model.MEMBERSTYPEADMIN, Subscribed: 1},
		{UUID: "d", Type: model.MEMBERSTYPEADMIN, Subscribed: 0},
	}
	practice := model.Event{Type: "practice"}
	music := model.Event{Type: model.EVENTSTYPEMUSIC}
	casteller := model.Member{UUID: "x"}
	musician := model.Member{UUID: "y", Musician: 1}

	if got := memberUUIDs(controller.ParticipationChangeRecipients(practice, casteller, "x", members)); got != "ac" {
		t.Errorf("Casteller at a practice: expected 'ac'. Got '%s'", got)
	}
	if got := memberUUIDs(controller.ParticipationChangeRecipients(practice, musician, "y", members)); got != "abc" {
		t.Errorf("Musician at a practice: expected 'abc'. Got '%s'", got)
	}
	if got := memberUUIDs(controller.ParticipationChangeRecipients(music, casteller, "x", members)); got != "abc" {
		t.Errorf("Rehearsal of the musicians: expected 'abc'. Got '%s'", got)
	}
	// The admin who made the change is not told.
	if got := memberUUIDs(controller.ParticipationChangeRecipients(practice, casteller, "a", members)); got != "c" {
		t.Errorf("Change by an admin: expected 'c'. Got '%s'", got)
	}
}

func (test *TestHelper) answerEvent(t *testing.T, token, eventUUID, answer string) {
	req, _ := http.NewRequest("POST", "/api/v1/members/events/"+eventUUID, bytes.NewBuffer([]byte(`{"answer":"`+answer+`"}`)))
	req.Header.Add("Authorization", "Bearer "+token)
	response := test.executeRequest(req)
	if err := test.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Fatal(err)
	}
}

func (test *TestHelper) markSummarySent(eventUUID string) {
	test.execSQL("INSERT INTO notifications (notificationType, objectUUID, sendDate, delivered) VALUES (?, ?, ?, ?)",
		model.TypeSummaryEvent, eventUUID, time.Now().Unix(), model.NotificationDeliverySuccess)
}

func TestParticipationChangeAfterSummary(t *testing.T) {
	h.clearTables()
	memberToken := h.addAMember()
	h.addAnAdmin()
	start := futureEventStart()
	h.addEvent("deadbeef", "entrainement", start, start+3600)

	// Before the list is sent, answers come and go without emails.
	h.answerEvent(t, memberToken, "deadbeef", "yes")
	h.answerEvent(t, memberToken, "deadbeef", "no")
	if count := h.countNotifications(t, model.TypeParticipationChanged); count != 0 {
		t.Fatalf("Expected no notification before the summary. Got %d", count)
	}

	h.markSummarySent("deadbeef")
	// The same answer again is not a change.
	h.answerEvent(t, memberToken, "deadbeef", "no")
	if count := h.countNotifications(t, model.TypeParticipationChanged); count != 0 {
		t.Fatalf("Expected no notification when the answer does not change. Got %d", count)
	}
	h.answerEvent(t, memberToken, "deadbeef", "yes")
	if count := h.countNotifications(t, model.TypeParticipationChanged); count != 1 {
		t.Fatalf("Expected one notification after the change. Got %d", count)
	}

	// It is sent at once. Nobody is subscribed here: it succeeds without an email.
	controller.RunNotificationDeliveryOnce()
	delivered := -1
	db, err := sql.Open("sqlite3", testDbName)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT delivered FROM notifications WHERE notificationType = ?", model.TypeParticipationChanged).Scan(&delivered); err != nil {
		t.Fatal(err)
	}
	if delivered != model.NotificationDeliverySuccess {
		t.Errorf("Expected the notification to be delivered. Got %d", delivered)
	}
}

func TestNoParticipationChangeAfterEvent(t *testing.T) {
	h.clearTables()
	memberToken := h.addAMember()
	now := int(time.Now().Unix())
	h.addEvent("deadbeef", "entrainement", now-7200, now-3600)
	h.markSummarySent("deadbeef")
	h.answerEvent(t, memberToken, "deadbeef", "yes")
	if count := h.countNotifications(t, model.TypeParticipationChanged); count != 0 {
		t.Errorf("Expected no notification once the event is over. Got %d", count)
	}
}
