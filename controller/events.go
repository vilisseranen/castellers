package controller

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"github.com/vilisseranen/castellers/common"
	"github.com/vilisseranen/castellers/mail"
	"github.com/vilisseranen/castellers/model"
)

const (
	ERROREVENTNOTFOUND        = "event not found"
	ERRORGETEVENT             = "error getting event"
	ERRORGETEVENTS            = "error getting events"
	ERRORGETPRESENCE          = "error getting presence"
	ERRORGETATTENDANCE        = "error getting attendance"
	ERRORCREATERECURRINGEVENT = "error creating recurring event"
	ERRORGETTINGTIMEZONE      = "error getting timezone"
	ERRORUPDATEEVENT          = "error updating event"
	ERRORDELETEEVENT          = "error deleting event"
)

// Regex to match any positive number followed by w (week) or d (days)
var intervalRegex = regexp.MustCompile(`^([1-9]\d*)(w|d)$`)

const intervalDaySecond = 60 * 60 * 24
const intervalWeekSecond = 60 * 60 * 24 * 7
const DEFAULT_LIMIT = 10
const MAX_LIMIT = 100

func GetEvent(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "GetEvent")
	defer span.End()

	vars := mux.Vars(r)
	UUID := vars["uuid"]
	e := model.Event{UUID: UUID}
	if err := e.Get(ctx); err != nil {
		switch err {
		case sql.ErrNoRows:
			common.Debug("Event not found: %s", err.Error())
			RespondWithError(w, http.StatusNotFound, ERROREVENTNOTFOUND)
		default:
			common.Warn("Error getting event: %s", err.Error())
			RespondWithError(w, http.StatusInternalServerError, ERRORGETEVENT)
		}
		return
	}
	if requestHasAuthorizationToken(ctx, r) {
		common.Debug("Request has authorization token")
		tokenAuth, err := ExtractToken(ctx, r)
		if errors.Is(err, ErrSessionCheck) {
			// The session store is unavailable: answer as for an anonymous request.
			common.Warn("Cannot check session, answering without participation: %s", err.Error())
			RespondWithJSON(w, http.StatusOK, e)
			return
		}
		if err != nil {
			RespondWithTokenError(w, err)
			return
		}
		p := model.Participation{EventUUID: e.UUID, MemberUUID: tokenAuth.UserId}
		common.Debug("Getting participation for User %s Event: %s", p.MemberUUID, p.EventUUID)
		if err := p.GetParticipation(r.Context()); err != nil {
			// the sql.ErrNoRows error is OK, it means the member has not yet given an answer for this event
			if err != sql.ErrNoRows {
				common.Warn("Error checking participation of member %s to event %s", tokenAuth.UserId, e.UUID)
				RespondWithError(w, http.StatusInternalServerError, ERRORGETPARTICIPATION)
				return
			}
		}
		common.Debug("Participation for User %s Event: %s is Answer: %s", p.MemberUUID, p.EventUUID, p.Answer)
		e.Participation = p.Answer
		if common.StringInSlice(model.MEMBERSTYPEADMIN, tokenAuth.Permissions) {
			if err := e.GetAttendance(ctx); err != nil {
				common.Warn("Error counting the number of people registered or the event: %s", err.Error())
				RespondWithError(w, http.StatusInternalServerError, ERRORGETPRESENCE)
				return
			}
		}
	}
	RespondWithJSON(w, http.StatusOK, e)
}

func GetEvents(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "GetEvents")
	defer span.End()

	limit, _ := strconv.Atoi(r.FormValue("limit"))
	page, _ := strconv.Atoi(r.FormValue("page"))
	pastEvents := false
	if limit < 1 {
		limit = DEFAULT_LIMIT
	} else if limit > MAX_LIMIT {
		limit = MAX_LIMIT
	}
	if page < 0 {
		page = (page + 1) * -1
		pastEvents = true
	}
	e := model.Event{}
	events, err := e.GetAll(ctx, page, limit, pastEvents, eventTypeListFromQuery(r.FormValue("type")))
	if err != nil {
		common.Warn("Error getting events: %s", err.Error())
		RespondWithError(w, http.StatusInternalServerError, ERRORGETEVENTS)
		return
	}
	// if request is authenticated
	if requestHasAuthorizationToken(ctx, r) {
		tokenAuth, err := ExtractToken(ctx, r)
		if errors.Is(err, ErrSessionCheck) {
			// The session store is unavailable: answer as for an anonymous request.
			common.Warn("Cannot check session, answering without participation: %s", err.Error())
			RespondWithJSON(w, http.StatusOK, events)
			return
		} else if err != nil && IsTokenExpired(err) {
			common.Debug("Token expired, cannot get participation: %s", err.Error())
			RespondWithTokenExpired(w, ERRORTOKENEXPIRED)
			return
		} else if err != nil {
			common.Warn("Error reading token: %s", err.Error())
			RespondWithError(w, http.StatusInternalServerError, ERRORAUTHENTICATION)
			return
		} else {
			for index, event := range events {
				p := model.Participation{EventUUID: event.UUID, MemberUUID: tokenAuth.UserId}
				if err := p.GetParticipation(ctx); err != nil {
					switch err {
					case sql.ErrNoRows:
						common.Debug("No participation for member %s for event %s", tokenAuth.UserId, event.UUID)
						continue
					default:
						common.Warn("Error getting participation: %s", err.Error())
						RespondWithError(w, http.StatusInternalServerError, ERRORGETPARTICIPATION)
					}
				}
				events[index].Participation = p.Answer
			}
			// if token contain permission admin
			if common.StringInSlice(model.MEMBERSTYPEADMIN, tokenAuth.Permissions) {
				for index, event := range events {
					if err := event.GetAttendance(ctx); err != nil {
						common.Warn("Error getting attendance: %s", err.Error())
						RespondWithError(w, http.StatusInternalServerError, ERRORGETATTENDANCE)
						return
					}
					events[index].Attendance = event.Attendance
				}
			}
		}
	}
	RespondWithJSON(w, http.StatusOK, events)
}

func CreateEvent(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "CreateEvent")
	defer span.End()

	// Decode the event
	var event model.Event
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&event); err != nil {
		common.Debug("Invalid request payload: %s", err.Error())
		RespondWithError(w, http.StatusBadRequest, ERRORINVALIDPAYLOAD)
		return
	}
	defer r.Body.Close()
	common.Debug("Creating event: %s", event)

	// Validation on events data
	if !validEventData(ctx, event) {
		common.Debug("Invalid request payload: %s", event)
		RespondWithError(w, http.StatusBadRequest, ERRORINVALIDPAYLOAD)
		return
	}
	if !validDuesCollection(ctx, event.DuesCollectionUUID) {
		RespondWithError(w, http.StatusBadRequest, ERRORDUESCOLLECTIONNOTFOUND)
		return
	}

	// Compute all events
	var events = make([]model.Event, 0)
	if event.Recurring.Interval == "" || event.Recurring.Until == 0 {
		event.UUID = common.GenerateUUID()
		events = append(events, event)
	} else {
		interval := intervalRegex.FindStringSubmatch(event.Recurring.Interval)
		if len(interval) != 0 && event.Recurring.Until >= event.StartDate {
			inter, err := strconv.ParseUint(interval[1], 10, 32)
			intervalSeconds := uint(inter)
			if err != nil {
				common.Debug("Invalid request payload: %s", err.Error())
				RespondWithError(w, http.StatusBadRequest, ERRORINVALIDPAYLOAD)
			}
			switch interval[2] {
			case "d":
				intervalSeconds *= intervalDaySecond
			case "w":
				intervalSeconds *= intervalWeekSecond
			}
			// Create the recurringEvent
			var recurringEvent model.RecurringEvent
			recurringEvent.UUID = common.GenerateUUID()
			recurringEvent.Name = event.Name
			recurringEvent.Description = event.Description
			recurringEvent.Interval = event.Recurring.Interval
			if err := recurringEvent.CreateRecurringEvent(ctx); err != nil {
				common.Warn("Error creating recurring event: %s", err.Error())
				RespondWithError(w, http.StatusInternalServerError, ERRORCREATERECURRINGEVENT)
				return
			}
			// Compute the list of events
			for date := event.StartDate; date <= event.Recurring.Until; date += intervalSeconds {
				var anEvent model.Event

				anEvent.UUID = common.GenerateUUID()
				anEvent.Name = recurringEvent.Name
				anEvent.Description = recurringEvent.Description
				anEvent.StartDate = date
				anEvent.EndDate = date + event.EndDate - event.StartDate
				anEvent.RecurringEvent = recurringEvent.UUID
				anEvent.Type = event.Type
				anEvent.Location = event.Location
				anEvent.LocationName = event.LocationName
				anEvent.UniformRequired = event.UniformRequired
				// Dues are collected once: at the first event of the series.
				if len(events) == 0 {
					anEvent.DuesCollectionUUID = event.DuesCollectionUUID
				}
				events = append(events, anEvent)

				// Adjust for Daylight Saving Time
				var location, err = time.LoadLocation("America/Montreal")
				if err != nil {
					common.Warn("Error getting timezone data: %s", err.Error())
					RespondWithError(w, http.StatusInternalServerError, ERRORGETTINGTIMEZONE)
					return
				}
				// This gives the offset of the current Zone in Montreal
				// In daylight Saving Time or Standard time accord to the time of year
				_, thisEventZoneOffset := time.Unix(int64(date), 0).In(location).Zone()
				_, nextEventZoneOffset := time.Unix(int64(date+intervalSeconds), 0).In(location).Zone()
				// If the event switch between EST and EDT, offset will adjust the time
				// So that the end user see always the event at the same time of day
				offset := thisEventZoneOffset - nextEventZoneOffset
				date = uint(int(date) + offset)
			}
		} else {
			common.Debug("Invalid request payload")
			RespondWithError(w, http.StatusBadRequest, ERRORINVALIDPAYLOAD)
			return
		}
	}

	// Create the events
	for _, event := range events {
		if err := event.CreateEvent(ctx); err != nil {
			common.Warn("Error creating recurring event: %s", err.Error())
			RespondWithError(w, http.StatusInternalServerError, ERRORCREATERECURRINGEVENT)
			return
		}
	}

	// Send notification. Unlike an update or a deletion, a new event is only
	// announced to the members when the admin asks for it: ?notify=true.
	// Anything else, or nothing, creates the event without an email.
	if r.FormValue("notify") != "true" {
		common.Debug("Event %s created without notification", events[0].UUID)
	} else if event.StartDate > uint(time.Now().Unix()) { // Do not send emails for events in the past

		// Encode payload
		event.UUID = events[0].UUID
		payload := mail.EmailCreateEventPayload{Event: event}
		payloadBytes := new(bytes.Buffer)
		json.NewEncoder(payloadBytes).Encode(payload)

		n := model.Notification{NotificationType: model.TypeEventCreated, SendDate: int(time.Now().Unix()), Payload: payloadBytes.Bytes()}
		if err := n.CreateNotification(ctx); err != nil {
			common.Warn("Error creating notification: %s", err.Error())
			RespondWithError(w, http.StatusInternalServerError, ERRORNOTIFICATION)
			return
		}
	}
	RespondWithJSON(w, http.StatusCreated, event)
}

func UpdateEvent(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "UpdateEvent")
	defer span.End()

	vars := mux.Vars(r)
	UUID := vars["uuid"]
	var e model.Event
	eventBeforeUpdate := model.Event{UUID: UUID}
	if err := eventBeforeUpdate.Get(ctx); err != nil {
		common.Warn("Error getting event before update: %s", err.Error())
		RespondWithError(w, http.StatusInternalServerError, ERRORUPDATEEVENT)
		return
	}
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&e); err != nil {
		common.Debug("Invalid request payload: %s", err.Error())
		RespondWithError(w, http.StatusBadRequest, ERRORINVALIDPAYLOAD)
		return
	}
	defer r.Body.Close()

	// Validation on events data
	if !validEventData(ctx, e) {
		common.Debug("Invalid request payload: %s", e)
		RespondWithError(w, http.StatusBadRequest, ERRORINVALIDPAYLOAD)
		return
	}
	if !validDuesCollection(ctx, e.DuesCollectionUUID) {
		RespondWithError(w, http.StatusBadRequest, ERRORDUESCOLLECTIONNOTFOUND)
		return
	}
	e.UUID = UUID

	if err := e.UpdateEvent(ctx); err != nil {
		common.Warn("Error updating event: %s", err.Error())
		RespondWithError(w, http.StatusInternalServerError, ERRORUPDATEEVENT)
		return
	}
	// An update does not cancel nor restore an event: see CancelEvent.
	e.Cancelled = eventBeforeUpdate.Cancelled
	e.CancelReason = eventBeforeUpdate.CancelReason
	e.CancelNote = eventBeforeUpdate.CancelNote

	// Send notification. As for a deletion, the admin can ask not to tell the
	// members: ?notify=false. Anything else, or nothing, keeps the notification.
	if r.FormValue("notify") == "false" {
		common.Debug("Event %s updated without notification, as requested", e.UUID)
	} else if e.Cancelled == 1 {
		// The members were told it does not take place.
		common.Debug("Event %s is cancelled, not sending the notification", e.UUID)
	} else if !mail.ModifiedEventHasChanges(eventBeforeUpdate, e) {
		// Saved as it was: there is nothing to tell the members.
		common.Debug("Event %s updated without visible change, not sending the notification", e.UUID)
	} else if e.StartDate > uint(time.Now().Unix()) { // Do not send emails for events in the past

		// Encode payload
		payload := mail.EmailModifiedPayload{EventBeforeUpdate: eventBeforeUpdate, EventAfterUpdate: e}
		payloadBytes := new(bytes.Buffer)
		json.NewEncoder(payloadBytes).Encode(payload)

		n := model.Notification{NotificationType: model.TypeEventModified, SendDate: int(time.Now().Unix()), Payload: payloadBytes.Bytes()}
		if err := n.CreateNotification(ctx); err != nil {
			common.Warn("Error creating notification: %s", err.Error())
			RespondWithError(w, http.StatusInternalServerError, ERRORNOTIFICATION)
			return
		}
	} else {
		common.Debug("Event %s is in the past, not sending the notification", e.UUID)
	}
	RespondWithJSON(w, http.StatusOK, e)
}

func DeleteEvent(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "DeleteEvent")
	defer span.End()

	vars := mux.Vars(r)
	UUID := vars["uuid"]
	e := model.Event{UUID: UUID}
	if err := e.Get(ctx); err != nil {
		common.Warn("Error getting event to delete: %s")
		RespondWithError(w, http.StatusInternalServerError, ERRORDELETEEVENT)
		return
	}
	if err := e.DeleteEvent(ctx); err != nil {
		common.Warn("Error deleting event to delete: %s")
		RespondWithError(w, http.StatusInternalServerError, ERRORDELETEEVENT)
		return
	}
	// The admin can ask not to tell the members: ?notify=false. Anything else,
	// or nothing, keeps the notification.
	if r.FormValue("notify") == "false" {
		common.Debug("Event %s deleted without notification, as requested", e.UUID)
	} else if e.Cancelled == 1 {
		// The members were already told it does not take place.
		common.Debug("Event %s was cancelled, not sending the notification", e.UUID)
	} else if e.StartDate > uint(time.Now().Unix()) { // Do not send emails for events in the past
		payload := mail.EmailDeletedEventPayload{EventDeleted: e}
		payloadBytes := new(bytes.Buffer)
		json.NewEncoder(payloadBytes).Encode(payload)
		n := model.Notification{NotificationType: model.TypeEventDeleted, SendDate: int(time.Now().Unix()), Payload: payloadBytes.Bytes()}
		if err := n.CreateNotification(ctx); err != nil {
			common.Warn("Error creating notification: %s", err.Error())
			RespondWithError(w, http.StatusInternalServerError, ERRORNOTIFICATION)
			return
		}
	} else {
		common.Debug("Event %s is in the past, not sending the notification", e.UUID)
	}
	RespondWithJSON(w, http.StatusOK, nil)
}

// eventTypeListFromQuery reads the types of events to list: ?type=practice,music.
// Unknown types are ignored. Without any valid type, all the events are listed.
func eventTypeListFromQuery(queryParam string) []string {
	eventTypeList := []string{}
	for _, eventType := range strings.Split(queryParam, ",") {
		if eventType != "" && common.StringInSlice(eventType, model.ValidEventTypes) &&
			!common.StringInSlice(eventType, eventTypeList) {
			eventTypeList = append(eventTypeList, eventType)
		}
	}
	return eventTypeList
}

// EventAudience gives, among members, those who are told about an event by
// email: everybody, except for a rehearsal of the musicians, which only
// concerns the musicians.
func EventAudience(event model.Event, members []model.Member) []model.Member {
	if event.Type != model.EVENTSTYPEMUSIC {
		return members
	}
	audience := []model.Member{}
	for _, member := range members {
		if member.Musician == 1 {
			audience = append(audience, member)
		}
	}
	return audience
}

// ModifiedEventAudience is EventAudience for a modified event. An event that
// was, or becomes, something else than a rehearsal of the musicians concerns
// everybody: all the members are told about the change.
func ModifiedEventAudience(before, after model.Event, members []model.Member) []model.Member {
	if before.Type != model.EVENTSTYPEMUSIC {
		return members
	}
	return EventAudience(after, members)
}

func validEventData(ctx context.Context, event model.Event) bool {
	_, span := tracer.Start(ctx, "validEventData")
	defer span.End()

	var valid = true
	var validType = false
	if event.StartDate > event.EndDate ||
		event.Name == "" {
		valid = false
	}
	for _, eventType := range model.ValidEventTypes {
		if event.Type == eventType {
			validType = true
		}
	}
	return (valid && validType)
}
