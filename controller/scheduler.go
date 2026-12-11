package controller

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/robfig/cron"

	"github.com/vilisseranen/castellers/common"
	"github.com/vilisseranen/castellers/mail"
	"github.com/vilisseranen/castellers/model"
)

type Scheduler struct {
	cron *cron.Cron
}

func (s *Scheduler) Start() {
	// The tasks at a given time of the day follow the time of the colla
	if location, err := time.LoadLocation("America/Montreal"); err == nil {
		s.cron = cron.NewWithLocation(location)
	} else {
		s.cron = cron.New()
	}

	// Send notifications when they are ready
	s.cron.AddFunc("@every 10s", checkAndSendNotification)

	// Look for upcoming events and generate reminder notifications
	s.cron.AddFunc("@every 10s", generateEventsNotificationsReminder)

	// Look for upcoming events and generate summary notifications
	s.cron.AddFunc("@every 10m", generateEventsNotificationsSummary)

	// Change status of member who have not participated in some time
	s.cron.AddFunc("@every 10m", pauseAbsentMembers)

	// Erase the personal data of the members deleted long ago
	s.cron.AddFunc("@every 1h", purgeDeletedMembers)

	// Plan the deletion of the members inactive for too long, then delete them
	s.cron.AddFunc("@every 1h", deleteInactiveMembers)

	// Tell the admins about the planned deletions and purges: Monday, 9:00
	s.cron.AddFunc("0 0 9 * * MON", sendDeletionDigest)

	s.cron.Start()
}

// RunNotificationDeliveryOnce processes all pending notifications (used by tests and cron).
func RunNotificationDeliveryOnce() {
	checkAndSendNotification()
}

// RunPauseAbsentMembersOnce runs the inactivity pause scan once (used by tests and cron).
func RunPauseAbsentMembersOnce() {
	pauseAbsentMembers()
}

// RunPurgeDeletedMembersOnce runs the purge of the deleted members once (used by tests and cron).
func RunPurgeDeletedMembersOnce() {
	purgeDeletedMembers()
}

func checkAndSendNotification() {

	ctx, span := tracer.Start(context.Background(), "checkAndSendNotification")
	defer span.End()

	// Get notifications
	n := model.Notification{}
	notificationsToSend, err := n.GetNotificationsReady(ctx)
	if err != nil {
		common.Error("%v\n", err)
	}
	// Check all notifications that are ready
	for _, notification := range notificationsToSend {
		notification.Delivered = model.NotificationDeliveryInProgress
		notification.UpdateNotificationStatus(ctx)
		switch notificationType := notification.NotificationType; notificationType {
		case model.TypeMemberRegistration:
			// Send the email
			if common.GetConfigBool("smtp.enabled") {
				payload, err := RegistrationEmailPayload(ctx, notification)
				if err != nil {
					common.Warn("Cannot prepare registration email for notification %d: %s", notification.ID, err.Error())
					notification.Delivered = model.NotificationDeliveryFailure
					notification.UpdateNotificationStatus(ctx)
					continue
				}
				// Get a token to create credentials
				resetCredentialsToken, err := ResetCredentialsToken(ctx, payload.Member.UUID, payload.Member.Email, common.GetConfigInt("jwt.registration_ttl_minutes"))
				if err != nil {
					notification.Delivered = model.NotificationDeliveryFailure
					notification.UpdateNotificationStatus(ctx)
					continue
				}
				payload.Token = resetCredentialsToken
				if err := mail.SendRegistrationEmail(ctx, payload); err != nil {
					notification.Delivered = model.NotificationDeliveryFailure
					notification.UpdateNotificationStatus(ctx)
					continue
				}
			}
			notification.Delivered = model.NotificationDeliverySuccess
			notification.UpdateNotificationStatus(ctx)
		case model.TypeUpcomingEvent:
			m := model.Member{}
			members, err := m.GetAll(ctx, []string{model.MEMBERSSTATUSACTIVATED, model.MEMBERSSTATUSPAUSED}, []string{})
			if err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			deliverEventReminderNotification(ctx, &notification, members, true)
		case model.TypeManualEventReminder:
			var payload model.ManualReminderPayload
			if err := json.Unmarshal(notification.Payload, &payload); err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			event := model.Event{UUID: notification.ObjectUUID}
			members, err := resolveManualReminderRecipients(ctx, event, payload)
			if err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			// Members picked one by one by the admin all get the reminder.
			deliverEventReminderNotification(ctx, &notification, members, payload.Audience != model.ManualReminderAudienceMembers)
		case model.TypeSummaryEvent:
			event := model.Event{UUID: notification.ObjectUUID}
			err := event.Get(ctx)
			if err != nil {
				// Cannot get the event, complete failure
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			if event.StartDate < uint(time.Now().Unix()) {
				// Event has begun or is finished, we don't send the notification
				common.Info("Event %v has already started.\n", event.UUID)
				notification.Delivered = model.NotificationTooLate
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			if event.Cancelled == 1 {
				// No summary for a cancelled event
				common.Info("Event %v is cancelled.\n", event.UUID)
				notification.Delivered = model.NotificationTooLate
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			m := model.Member{}
			members, err := m.GetAll(ctx, []string{}, []string{})
			if err != nil {
				// Cannot get the members, complete failure
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			failures := 0
			// Get participation for all members
			for index, member := range members {
				p := model.Participation{EventUUID: notification.ObjectUUID, MemberUUID: member.UUID}
				if err := p.GetParticipation(ctx); err != nil {
					switch err {
					case sql.ErrNoRows:
						members[index].Participation = ""
					default:
						// Cannot get participation for user
						failures += 1
						continue
					}
				}
				members[index].Participation = p.Answer
				members[index].Presence = p.Presence
			}
			// Sort by FirstName then by Participation
			sort.Slice(members, func(i, j int) bool { return members[i].FirstName < members[j].FirstName })
			sort.Slice(members, func(i, j int) bool { return members[i].Participation > members[j].Participation })
			// Only show active members or members who have given a participation answer.
			// Long-paused members who never answered would otherwise clutter the summary.
			participantsForEmail := make([]model.Member, 0, len(members))
			// For a rehearsal of the musicians, the active members listed are the musicians.
			for _, member := range members {
				expected := member.Status == model.MEMBERSSTATUSACTIVATED &&
					(event.Type != model.EVENTSTYPEMUSIC || member.Musician == 1)
				if expected || member.Participation != "" {
					participantsForEmail = append(participantsForEmail, member)
				}
			}
			// Send the email to the admins and, for a rehearsal of the musicians,
			// to the leaders of the musicians.
			for _, member := range SummaryRecipients(event, members) {
				payload := mail.EmailSummaryPayload{Member: member, Event: event, Participants: participantsForEmail}
				if err := mail.SendSummaryEmail(ctx, payload); err != nil {
					common.Error("%v\n", err)
					failures += 1
					continue
				}
			}
			if failures == 0 {
				notification.Delivered = model.NotificationDeliverySuccess
			} else if failures == len(members) {
				notification.Delivered = model.NotificationDeliveryFailure
			} else {
				notification.Delivered = model.NotificationDeliveryPartialFailure
			}
			notification.UpdateNotificationStatus(ctx)
		case model.TypeForgotPassword:
			m := model.Member{UUID: notification.ObjectUUID}
			err := m.Get(ctx)
			if err != nil {
				common.Debug("Error getting member for reset password: %s", err.Error())
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			if common.GetConfigBool("smtp.enabled") {
				// Get a token to create credentials
				resetCredentialsToken, err := ResetCredentialsToken(ctx, m.UUID, m.Email, common.GetConfigInt("jwt.reset_ttl_minutes"))
				if err != nil {
					common.Debug("Error creating token for reset password: %s", err.Error())
					notification.Delivered = model.NotificationDeliveryFailure
					notification.UpdateNotificationStatus(ctx)
					continue
				}
				credentials := model.Credentials{UUID: m.UUID}
				err = credentials.GetCredentialsByUUID(ctx)
				if err != nil && err != sql.ErrNoRows {
					common.Debug("Error getting current credentials for reset password: %s", err.Error())
					notification.Delivered = model.NotificationDeliveryFailure
					notification.UpdateNotificationStatus(ctx)
					continue
				}
				payload := mail.EmailForgotPasswordPayload{Member: m, Token: resetCredentialsToken, Credentials: credentials}
				if err := mail.SendForgotPasswordEmail(ctx, payload); err != nil {
					common.Debug("Error sending email for reset password: %s", err.Error())
					notification.Delivered = model.NotificationDeliveryFailure
					notification.UpdateNotificationStatus(ctx)
					continue
				}
			}
			notification.Delivered = model.NotificationDeliverySuccess
			notification.UpdateNotificationStatus(ctx)
		case model.TypeEventDeleted:
			// Get All members
			m := model.Member{}
			members, err := m.GetAll(ctx, []string{model.MEMBERSSTATUSACTIVATED, model.MEMBERSSTATUSPAUSED}, []string{})
			if err != nil {
				// Cannot get the members, complete failure
				common.Error("Error getting members: %v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			// The payload is the same for everyone: read it once.
			var deletedPayload mail.EmailDeletedEventPayload
			if err := json.Unmarshal(notification.Payload, &deletedPayload); err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			members = EventAudience(deletedPayload.EventDeleted, members)
			failures := 0
			for _, member := range members {
				// Send the email
				if member.Subscribed == 1 {
					payload := deletedPayload
					payload.Member = member

					if err := mail.SendDeletedEventEmail(ctx, payload); err != nil {
						common.Error("%v\n", err)
						failures += 1
						continue
					}
				}
			}
			if failures == 0 {
				notification.Delivered = model.NotificationDeliverySuccess
			} else if failures == len(members) {
				notification.Delivered = model.NotificationDeliveryFailure
			} else {
				notification.Delivered = model.NotificationDeliveryPartialFailure
			}
			notification.UpdateNotificationStatus(ctx)
		case model.TypeParticipationChanged:
			deliverParticipationChangedNotification(ctx, &notification)
		case model.TypeEventCancelled, model.TypeEventRestored:
			deliverEventCancellationNotification(ctx, &notification)
		case model.TypeEventModified:
			// The payload is the same for everyone: read it once.
			var payload mail.EmailModifiedPayload
			if err := json.Unmarshal(notification.Payload, &payload); err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			payload.DuesBefore = duesOfModifiedEvent(ctx, payload.EventBeforeUpdate)
			payload.DuesAfter = duesOfModifiedEvent(ctx, payload.EventAfterUpdate)
			// When the date, the time or the place changed, each member is asked
			// to confirm their answer.
			needsAnswer := mail.ModifiedEventNeedsAnswer(payload.EventBeforeUpdate, payload.EventAfterUpdate)
			// Get All members
			m := model.Member{}
			members, err := m.GetAll(ctx, []string{model.MEMBERSSTATUSACTIVATED, model.MEMBERSSTATUSPAUSED}, []string{})
			if err != nil {
				// Cannot get the members, complete failure
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			members = ModifiedEventAudience(payload.EventBeforeUpdate, payload.EventAfterUpdate, members)
			failures := 0
			for _, member := range members {
				// Send the email
				if member.Subscribed == 1 {
					memberPayload := payload
					memberPayload.Member = member
					if needsAnswer {
						addAnswerToModifiedPayload(ctx, &memberPayload)
					}
					if err := mail.SendModifiedEventEmail(ctx, memberPayload); err != nil {
						common.Error("%v\n", err)
						failures += 1
						continue
					}
				}
			}
			if failures == 0 {
				notification.Delivered = model.NotificationDeliverySuccess
			} else if failures == len(members) {
				notification.Delivered = model.NotificationDeliveryFailure
			} else {
				notification.Delivered = model.NotificationDeliveryPartialFailure
			}
			notification.UpdateNotificationStatus(ctx)
		case model.TypeEventCreated:
			// Get All members
			m := model.Member{}
			members, err := m.GetAll(ctx, []string{model.MEMBERSSTATUSACTIVATED, model.MEMBERSSTATUSPAUSED}, []string{})
			if err != nil {
				// Cannot get the members, complete failure
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			// The payload is the same for everyone: read it once.
			var createdPayload mail.EmailCreateEventPayload
			if err := json.Unmarshal(notification.Payload, &createdPayload); err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			members = EventAudience(createdPayload.Event, members)
			failures := 0
			for _, member := range members {
				// Send the email
				if member.Subscribed == 1 {
					payload := createdPayload
					payload.Member = member
					if err := mail.SendCreateEventEmail(ctx, payload); err != nil {
						common.Error("%v\n", err)
						failures += 1
						continue
					}
				}
			}
			if failures == 0 {
				notification.Delivered = model.NotificationDeliverySuccess
			} else if failures == len(members) {
				notification.Delivered = model.NotificationDeliveryFailure
			} else {
				notification.Delivered = model.NotificationDeliveryPartialFailure
			}
			notification.UpdateNotificationStatus(ctx)
		case model.TypeBadgeAwarded:
			var payload model.BadgeAwardedPayload
			if err := json.Unmarshal(notification.Payload, &payload); err != nil {
				common.Error("%v\n", err)
				notification.Delivered = model.NotificationDeliveryFailure
				notification.UpdateNotificationStatus(ctx)
				continue
			}
			failures := 0
			attempted := 0
			for _, memberUUID := range payload.MemberUUIDs {
				member := model.Member{UUID: memberUUID}
				if err := member.Get(ctx); err != nil {
					common.Error("%v\n", err)
					failures++
					attempted++
					continue
				}
				if member.Subscribed != 1 {
					continue
				}
				attempted++
				emailPayload := mail.EmailBadgeAwardedPayload{
					Member:    member,
					BadgeCode: payload.BadgeCode,
				}
				if err := mail.SendBadgeAwardedEmail(ctx, emailPayload); err != nil {
					common.Error("%v\n", err)
					failures++
				}
			}
			if failures == 0 {
				notification.Delivered = model.NotificationDeliverySuccess
			} else if attempted > 0 && failures == attempted {
				notification.Delivered = model.NotificationDeliveryFailure
			} else {
				notification.Delivered = model.NotificationDeliveryPartialFailure
			}
			notification.UpdateNotificationStatus(ctx)
		}
	}
}

func generateEventsNotificationsReminder() {

	ctx, span := tracer.Start(context.Background(), "generateEventsNotificationsReminder")
	defer span.End()

	e := model.Event{}
	events, err := e.GetUpcomingEventsWithoutNotification(ctx, model.TypeUpcomingEvent)
	if err != nil {
		common.Error("Error generating event notifications.")
		return
	}
	n := model.Notification{NotificationType: model.TypeUpcomingEvent}
	for _, event := range events {
		if (event.StartDate - uint(time.Now().Unix())) < uint(common.GetConfigInt("reminder_time_before_event")) {
			n.ObjectUUID = event.UUID
			n.SendDate = int(time.Now().Unix())
			err = n.CreateNotification(ctx)
			if err != nil {
				common.Error("Error creating event notification for event: %v.", event.UUID)
			}
		} else {
			continue
		}
	}
}

func generateEventsNotificationsSummary() {

	ctx, span := tracer.Start(context.Background(), "generateEventsNotificationsSummary")
	defer span.End()

	e := model.Event{}
	events, err := e.GetUpcomingEventsWithoutNotification(ctx, model.TypeSummaryEvent)
	if err != nil {
		common.Error("Error generating event notifications.")
		return
	}
	n := model.Notification{NotificationType: model.TypeSummaryEvent}
	for _, event := range events {
		if (event.StartDate - uint(time.Now().Unix())) < uint(common.GetConfigInt("summary_time_before_event")) {
			n.ObjectUUID = event.UUID
			n.SendDate = int(time.Now().Unix())
			err = n.CreateNotification(ctx)
			if err != nil {
				common.Error("Error creating event notification for event: %v.", event.UUID)
			}
		} else {
			continue
		}
	}
}

func pauseAbsentMembers() {
	ctx, span := tracer.Start(context.Background(), "pauseMembers")
	defer span.End()

	m := model.Member{}
	members, err := m.GetAll(ctx, []string{model.MEMBERSSTATUSACTIVATED}, []string{})
	if err != nil {
		common.Error("%v\n", err)
	}
	for _, member := range members {
		// Get last participation
		lastEvent, err := member.GetMemberLastParticipation(ctx)
		if err != nil {
			common.Error("%v\n", err)
		}
		// A manual reactivation by an admin resets the inactivity counter, so we
		// keep the most recent of the last participated event and last_activity_date.
		lastActivityDate, err := member.GetLastActivityDate(ctx)
		if err != nil {
			common.Error("%v\n", err)
		}
		referenceDate := int64(lastEvent.StartDate)
		if lastActivityDate > referenceDate {
			referenceDate = lastActivityDate
		}
		if time.Now().Unix()-referenceDate > int64(common.GetConfigInt("inactive_delay_days"))*24*3600 {
			common.Debug("Setting member %v as %s", member, model.MEMBERSSTATUSPAUSED)
			member.SetStatus(ctx, model.MEMBERSSTATUSPAUSED)
		}
	}
}

// purgeDeletedMembers erases the personal data of the members who were deleted
// more than purge_delay_days ago. Until then, an admin can restore them.
func purgeDeletedMembers() {
	ctx, span := tracer.Start(context.Background(), "purgeDeletedMembers")
	defer span.End()

	uuids, err := model.GetMembersToPurge(ctx, time.Now().Unix()-model.PurgeDelay())
	if err != nil {
		common.Error("Cannot list the members to purge: %v", err)
		return
	}
	for _, uuid := range uuids {
		member := model.Member{UUID: uuid}
		purged, err := member.PurgeMember(ctx)
		if err != nil {
			common.Error("Cannot purge member %s: %v", uuid, err)
			continue
		}
		if !purged {
			continue
		}
		// Their sessions ended when they were deleted. Once more, to be sure.
		if err := revokeMemberSessions(ctx, uuid, ""); err != nil {
			common.Error("Cannot revoke the sessions of member %s: %s", uuid, err.Error())
		}
		common.Info("Member %s was purged", uuid)
	}
}

// RegistrationEmailPayload loads the member and the author referenced by a
// memberRegistration notification.
func RegistrationEmailPayload(ctx context.Context, notification model.Notification) (mail.EmailRegisterPayload, error) {
	var stored model.MemberRegistrationPayload
	if err := json.Unmarshal(notification.Payload, &stored); err != nil {
		return mail.EmailRegisterPayload{}, err
	}
	member := model.Member{UUID: stored.MemberUUID}
	if err := member.Get(ctx); err != nil {
		return mail.EmailRegisterPayload{}, fmt.Errorf("getting member %s: %w", stored.MemberUUID, err)
	}
	if member.Email == "" {
		// e.g. the member was turned into a guest after the email was queued.
		return mail.EmailRegisterPayload{}, fmt.Errorf("member %s has no email", stored.MemberUUID)
	}
	author := model.Member{UUID: stored.AuthorUUID}
	if err := author.Get(ctx); err != nil {
		if err != sql.ErrNoRows {
			return mail.EmailRegisterPayload{}, fmt.Errorf("getting author %s: %w", stored.AuthorUUID, err)
		}
		// The author was deleted since: send the email without their name.
		author = model.Member{UUID: stored.AuthorUUID}
	}
	return mail.EmailRegisterPayload{Member: member, Author: author}, nil
}

// duesOfModifiedEvent gives the dues collected at one version of a modified
// event, or nil when there are none. A problem with the dues must not prevent
// the email from leaving: it is then sent without them.
func duesOfModifiedEvent(ctx context.Context, event model.Event) *mail.DuesReminder {
	if event.DuesCollectionUUID == "" {
		return nil
	}
	collection, err := model.GetDuesCollection(ctx, event.DuesCollectionUUID)
	if err != nil {
		common.Warn("Error getting the dues of a modified event: %s", err.Error())
		return nil
	}
	return &mail.DuesReminder{Kind: collection.Kind, Amount: collection.Amount}
}

// addAnswerToModifiedPayload adds what the email needs to ask a member to
// confirm their answer: the answer they gave, a token for the answer buttons
// and their dependents. If any of it is missing, the email still leaves, only
// without the buttons.
func addAnswerToModifiedPayload(ctx context.Context, payload *mail.EmailModifiedPayload) {
	participation := model.Participation{EventUUID: payload.EventAfterUpdate.UUID, MemberUUID: payload.Member.UUID}
	if err := participation.GetParticipation(ctx); err != nil && err != sql.ErrNoRows {
		common.Warn("Error getting the answer of a member for a modified event: %s", err.Error())
		return
	}
	dependents, err := payload.Member.GetDependents(ctx)
	if err != nil {
		common.Warn("Error getting the dependents of a member for a modified event: %s", err.Error())
		return
	}
	token, err := ParticipateEventToken(ctx, payload.Member.UUID, common.GetConfigInt("jwt.participation_ttl_minutes"))
	if err != nil {
		common.Warn("Error creating the token to answer a modified event: %s", err.Error())
		return
	}
	payload.Participation = participation
	payload.Dependents = dependents
	payload.Token = token
}
