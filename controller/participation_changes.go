package controller

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/vilisseranen/castellers/common"
	"github.com/vilisseranen/castellers/mail"
	"github.com/vilisseranen/castellers/model"
)

// SummaryRecipients gives, among members, those who receive the list of the
// participants to an event: the admins and, for a rehearsal of the musicians,
// the leaders of the musicians. Only the members subscribed to the emails.
func SummaryRecipients(event model.Event, members []model.Member) []model.Member {
	recipients := []model.Member{}
	for _, member := range members {
		if member.Subscribed != 1 {
			continue
		}
		if member.Type == model.MEMBERSTYPEADMIN ||
			(event.Type == model.EVENTSTYPEMUSIC && member.MusicLead == 1) {
			recipients = append(recipients, member)
		}
	}
	return recipients
}

// ParticipationChangeRecipients gives, among members, those who are told that
// changed changed their answer to event after the list of the participants
// was sent: the admins and, when it concerns the musicians (a musician, or a
// rehearsal of the musicians), the leaders of the musicians. The author of
// the change already knows: they are not told. Only the members subscribed to
// the emails.
func ParticipationChangeRecipients(event model.Event, changed model.Member, authorUUID string, members []model.Member) []model.Member {
	concernsMusicians := changed.Musician == 1 || event.Type == model.EVENTSTYPEMUSIC
	recipients := []model.Member{}
	for _, member := range members {
		if member.Subscribed != 1 || member.UUID == authorUUID {
			continue
		}
		if member.Type == model.MEMBERSTYPEADMIN || (concernsMusicians && member.MusicLead == 1) {
			recipients = append(recipients, member)
		}
	}
	return recipients
}

// expectedAtEvent counts the members expected at an event, as in the list of
// the participants: those marked present, or who answered yes and were not
// marked absent.
func expectedAtEvent(ctx context.Context, eventUUID string) int {
	m := model.Member{}
	members, err := m.GetAll(ctx, []string{}, []string{})
	if err != nil {
		common.Warn("Error getting the members to count the participants: %s", err.Error())
		return 0
	}
	count := 0
	for _, member := range members {
		p := model.Participation{EventUUID: eventUUID, MemberUUID: member.UUID}
		if err := p.GetParticipation(ctx); err != nil {
			continue
		}
		if p.Presence == common.AnswerYes || (p.Presence != common.AnswerNo && p.Answer == common.AnswerYes) {
			count++
		}
	}
	return count
}

// queueParticipationChange queues the email telling that a member changed
// their answer, when the list of the participants was already sent and the
// event is not over. Best effort: a problem never prevents the answer from
// being saved.
func queueParticipationChange(ctx context.Context, event model.Event, memberUUID, authorUUID, before, after string) {
	if before == after || event.EndDate < uint(time.Now().Unix()) {
		return
	}
	sent, err := model.SummarySent(ctx, event.UUID)
	if err != nil {
		common.Warn("Error checking whether the summary of event %s was sent: %s", event.UUID, err.Error())
		return
	}
	if !sent {
		return
	}
	notification, err := model.NewParticipationChangedNotification(model.ParticipationChangedPayload{
		EventUUID:  event.UUID,
		MemberUUID: memberUUID,
		AuthorUUID: authorUUID,
		Before:     before,
		After:      after,
	})
	if err != nil {
		common.Warn("Error preparing the participation change notification: %s", err.Error())
		return
	}
	if err := notification.CreateNotification(ctx); err != nil {
		common.Warn("Error creating the participation change notification: %s", err.Error())
	}
}

// deliverParticipationChangedNotification sends the emails of a change of
// answer.
func deliverParticipationChangedNotification(ctx context.Context, notification *model.Notification) {
	fail := func() {
		notification.Delivered = model.NotificationDeliveryFailure
		notification.UpdateNotificationStatus(ctx)
	}
	var payload model.ParticipationChangedPayload
	if err := json.Unmarshal(notification.Payload, &payload); err != nil {
		common.Error("%v\n", err)
		fail()
		return
	}
	event := model.Event{UUID: payload.EventUUID}
	if err := event.Get(ctx); err != nil {
		if err == sql.ErrNoRows {
			// The event was deleted in the meantime.
			notification.Delivered = model.NotificationTooLate
			notification.UpdateNotificationStatus(ctx)
			return
		}
		common.Error("%v\n", err)
		fail()
		return
	}
	if event.Cancelled == 1 {
		notification.Delivered = model.NotificationTooLate
		notification.UpdateNotificationStatus(ctx)
		return
	}
	changed := model.Member{UUID: payload.MemberUUID}
	if err := changed.Get(ctx); err != nil {
		common.Error("Cannot get the member whose answer changed: %v\n", err)
		fail()
		return
	}
	author := model.Member{UUID: payload.AuthorUUID}
	if payload.AuthorUUID != "" && payload.AuthorUUID != payload.MemberUUID {
		if err := author.Get(ctx); err != nil {
			// The email still leaves, without the name of the author.
			author = model.Member{}
		}
	}
	m := model.Member{}
	members, err := m.GetAll(ctx, []string{}, []string{})
	if err != nil {
		common.Error("%v\n", err)
		fail()
		return
	}
	recipients := ParticipationChangeRecipients(event, changed, payload.AuthorUUID, members)
	registered := expectedAtEvent(ctx, event.UUID)
	failures := 0
	for _, recipient := range recipients {
		emailPayload := mail.EmailParticipationChangedPayload{
			Member:     recipient,
			Event:      event,
			Changed:    changed,
			Author:     author,
			Before:     payload.Before,
			After:      payload.After,
			Registered: registered,
		}
		if err := mail.SendParticipationChangedEmail(ctx, emailPayload); err != nil {
			common.Error("%v\n", err)
			failures++
		}
	}
	switch {
	case failures == 0:
		notification.Delivered = model.NotificationDeliverySuccess
	case failures == len(recipients):
		notification.Delivered = model.NotificationDeliveryFailure
	default:
		notification.Delivered = model.NotificationDeliveryPartialFailure
	}
	notification.UpdateNotificationStatus(ctx)
}
