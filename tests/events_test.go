package tests

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vilisseranen/castellers/model"
)

func TestCreateEvent(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	payload := []byte(`{"name":"diada","startDate":1527894960, "endDate":1528046040, "type":"presentation"}`)
	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))

	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Error(err)
	}

	var event model.Event
	json.Unmarshal(response.Body.Bytes(), &event)

	if event.Name != "diada" {
		t.Errorf("Expected event name to be 'diada'. Got '%v'", event.Name)
	}

	if event.StartDate != 1527894960 {
		t.Errorf("Expected event start date to be '1527894960'. Got '%v'", event.StartDate)
	}

	if event.EndDate != 1528046040 {
		t.Errorf("Expected event end date to be '1528046040'. Got '%v'", event.EndDate)
	}
	if event.Type != "presentation" {
		t.Errorf("Expected event type to be 'presentation'. Got '%v'", event.Type)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events/"+event.UUID, nil)
	response = h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}
}

func TestCreateEventNoDate(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	payload := []byte(`{"name":"diada","type":"presentation"}`)
	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))

	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Error(err)
	}

	var event model.Event
	json.Unmarshal(response.Body.Bytes(), &event)

	if event.Name != "diada" {
		t.Errorf("Expected event name to be 'diada'. Got '%v'", event.Name)
	}
	if event.Type != "presentation" {
		t.Errorf("Expected event type to be 'presentation'. Got '%v'", event.Type)
	}
}

func TestGetNonExistentEvent(t *testing.T) {
	h.clearTables()

	req, _ := http.NewRequest("GET", "/api/v1/events/deadbeef", nil)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusNotFound, response.Code); err != nil {
		t.Error(err)
	}
}

func TestCreateEventNonAdmin(t *testing.T) {
	h.clearTables()
	access_token := h.addAMember()

	payload := []byte(`{"name":"diada","startDate":"2018-06-01 23:16", "endDate":"2018-06-03 17:14"}`)

	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))
	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusUnauthorized, response.Code); err != nil {
		t.Error(err)
	}
	var m map[string]interface{}
	json.Unmarshal(response.Body.Bytes(), &m)

	if m["name"] != nil {
		t.Errorf("Expected event name to be ''. Got '%v'", m["name"])
	}

	if m["startDate"] != nil {
		t.Errorf("Expected event start date to be ''. Got '%v'", m["date"])
	}

	if m["endDate"] != nil {
		t.Errorf("Expected event end date to be '2018-06-03 17:14'. Got '%v'", m["date"])
	}
}

func TestCreateWeeklyEvent(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	startDate := time.Now().Unix() + 3600
	endDate := startDate + 3600
	until := startDate + 3600*24*7*6 + 3600 // the last 3600 is for the case when the first event is before winter time and the last event after

	payload := []byte(fmt.Sprintf(`{"name":"diada","startDate":%d, "endDate":%d, "recurring": {"interval": "1w", "until": %d}, "type":"practice"}`, startDate, endDate, until))

	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))
	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Error(err)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events?limit=10&page=0", nil)
	response = h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}
	var events = make([]model.Event, 0)
	json.Unmarshal(response.Body.Bytes(), &events)

	if len(events) != 7 {
		t.Errorf("Expected to have %v events. Got '%v'", 7, len(events))
	}

	var location, err = time.LoadLocation("America/Montreal")
	if err != nil {
		t.Error(err)
	}
	adjustedTimeStamp := uint(startDate)
	intervalSeconds := uint(60 * 60 * 24 * 7)

	for i, event := range events {
		if event.Name != "diada" {
			t.Errorf("Expected event name to be '%v'. Got '%v'", "diada", event.Name)
		}
		if event.StartDate != adjustedTimeStamp {
			t.Errorf("Expected event %v start date to be '%v'. Got '%v'", i, adjustedTimeStamp, event.StartDate)
		}
		if event.Type != "practice" {
			t.Errorf("Expected event %v type to be '%v'. Got '%v'", i, "practice", event.Type)
		}

		_, thisEventZoneOffset := time.Unix(int64(adjustedTimeStamp), 0).In(location).Zone()
		_, nextEventZoneOffset := time.Unix(int64(adjustedTimeStamp+intervalSeconds), 0).In(location).Zone()
		offset := thisEventZoneOffset - nextEventZoneOffset
		adjustedTimeStamp = uint(int(adjustedTimeStamp+intervalSeconds) + offset)
	}
}

func TestCreateDailyEvent(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	startDate := time.Now().Unix() + 3600
	endDate := startDate + 3600
	until := startDate + 3600*24

	payload := []byte(fmt.Sprintf(`{"name":"diada","startDate":%d, "endDate":%d, "recurring": {"interval": "1d", "until": %d}, "type":"practice"}`, startDate, endDate, until))

	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))
	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Error(err)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events?limit=10&page=0", nil)
	response = h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	var events = make([]model.Event, 0)
	json.Unmarshal(response.Body.Bytes(), &events)

	if len(events) != 2 {
		t.Errorf("Expected to have %v events. Got '%v'", 2, len(events))
	}
	var location, err = time.LoadLocation("America/Montreal")
	if err != nil {
		t.Error(err)
	}
	adjustedTimeStamp := uint(startDate)
	intervalSeconds := uint(60 * 60 * 24)

	for i, event := range events {
		if event.Name != "diada" {
			t.Errorf("Expected event name to be '%v'. Got '%v'", "diada", event.Name)
		}
		if event.StartDate != adjustedTimeStamp {
			t.Errorf("Expected event %v start date to be '%v'. Got '%v'", i, adjustedTimeStamp, event.StartDate)
		}
		_, thisEventZoneOffset := time.Unix(int64(adjustedTimeStamp), 0).In(location).Zone()
		_, nextEventZoneOffset := time.Unix(int64(adjustedTimeStamp+intervalSeconds), 0).In(location).Zone()
		offset := thisEventZoneOffset - nextEventZoneOffset
		adjustedTimeStamp = uint(int(adjustedTimeStamp+intervalSeconds) + offset)
	}
}

func TestGetEvent(t *testing.T) {
	h.clearTables()
	h.addEvent("deadbeef", "An event", 1527894960, 1528046040)

	req, _ := http.NewRequest("GET", "/api/v1/events/deadbeef", nil)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	var m model.Event
	json.Unmarshal(response.Body.Bytes(), &m)

	if m.Name != "An event" {
		t.Errorf("Expected event name to be 'An event'. Got '%v'", m.Name)
	}

	if m.StartDate != 1527894960 {
		t.Errorf("Expected event start date to be '1527894960'. Got '%v'", m.StartDate)
	}

	if m.EndDate != 1528046040 {
		t.Errorf("Expected event end date to be '1528046040'. Got '%v'", m.EndDate)
	}
	if m.Type != "presentation" {
		t.Errorf("Expected event type to be 'presentation'. Got '%v'", m.Type)
	}
}

func TestGetEvents(t *testing.T) {

	startDate1 := int(time.Now().Unix() + 3600)
	endDate1 := int(startDate1 + 3600)
	startDate2 := startDate1 + (3660 * 24 * 7)
	endDate2 := endDate1 + (3660 * 24 * 7)

	h.clearTables()
	h.addEvent("deadbeef", "An event", startDate1, endDate1)
	h.addEvent("deadfeed", "Another event", startDate2, endDate2)

	req, _ := http.NewRequest("GET", "/api/v1/events?count=2&start=1", nil)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	var m [2]model.Event
	json.Unmarshal(response.Body.Bytes(), &m)

	if m[0].Name != "An event" {
		t.Errorf("Expected event name to be 'An event'. Got '%v'", m[0].Name)
	}

	if m[0].StartDate != uint(startDate1) {
		t.Errorf("Expected event start date to be '%d'. Got '%v'", startDate1, m[0].StartDate)
	}

	if m[0].EndDate != uint(endDate1) {
		t.Errorf("Expected event end date to be '%d'. Got '%v'", endDate1, m[0].EndDate)
	}

	if m[0].Type != "presentation" {
		t.Errorf("Expected event type to be 'presentation'. Got '%v'", m[0].Type)
	}

	if m[1].Name != "Another event" {
		t.Errorf("Expected event name to be 'Another event'. Got '%v'", m[1].Name)
	}

	if m[1].StartDate != uint(startDate2) {
		t.Errorf("Expected event start date to be '%d'. Got '%v'", startDate2, m[1].StartDate)
	}

	if m[1].EndDate != uint(endDate2) {
		t.Errorf("Expected event end date to be '%d'. Got '%v'", endDate2, m[1].EndDate)
	}

	if m[1].Type != "presentation" {
		t.Errorf("Expected event type to be 'presentation'. Got '%v'", m[1].Type)
	}
}

func TestUpdateEvent(t *testing.T) {
	h.clearTables()
	h.addEvent("deadbeef", "An event", 1528048800, 1528059600)
	access_token := h.addAnAdmin()

	req, _ := http.NewRequest("GET", "/api/v1/events/deadbeef", nil)
	response := h.executeRequest(req)

	var originalEvent model.Event
	json.Unmarshal(response.Body.Bytes(), &originalEvent)

	payload := []byte(`{"name": "test event - updated name", "startDate":1579218314,"endDate":1579228214,"recurring":{"interval":"1w","until":0},"type":"practice","location":{"lat":45.50073714334654,"lng":-73.6241186484186},"locationName":"Brébeuf","description":"new description"}`)

	req, _ = http.NewRequest("PUT", "/api/v1/events/deadbeef", bytes.NewBuffer(payload))
	req.Header.Add("Authorization", "Bearer "+access_token)
	response = h.executeRequest(req)

	// Make sure the update request is successful
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	// Make sure the event is returned properly
	req, _ = http.NewRequest("GET", "/api/v1/events/deadbeef", nil)
	response = h.executeRequest(req)

	var m model.Event
	json.Unmarshal(response.Body.Bytes(), &m)

	if m.Name != "test event - updated name" {
		t.Errorf("Expected the name to change from '%v' to '%v'. Got '%v'", originalEvent.Name, "test event - updated name", m.Name)
	}
	if m.StartDate != 1579218314 {
		t.Errorf("Expected the price to change from '%v' to '%v'. Got '%v'", originalEvent.StartDate, "1579218314", m.StartDate)
	}
	if m.EndDate != 1579228214 {
		t.Errorf("Expected the price to change from '%v' to '%v'. Got '%v'", originalEvent.EndDate, "1579228214", m.EndDate)
	}
	if m.Type != "practice" {
		t.Errorf("Expected the type to change from '%v' to '%v'. Got '%v'", originalEvent.Type, "practice", m.Type)
	}
	if m.Description != "new description" {
		t.Errorf("Expected the description to change from '%v' to '%v'. Got '%v'", originalEvent.Description, "new description", m.Description)
	}
}

func TestDeleteEvent(t *testing.T) {
	h.clearTables()
	h.addEvent("deadbeef", "An event", 1528048800, 1528059600)
	access_token := h.addAnAdmin()

	req, _ := http.NewRequest("GET", "/api/v1/events/deadbeef", nil)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	req, _ = http.NewRequest("DELETE", "/api/v1/events/deadbeef", nil)
	req.Header.Add("Authorization", "Bearer "+access_token)
	response = h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events/deadbeef", nil)
	response = h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusNotFound, response.Code); err != nil {
		t.Error(err)
	}
}

func TestCreateEventEndBeforeBeginning(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	payload := []byte(`{"name":"diada","startDate":1528046040, "endDate":1527894960}`)
	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))

	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusBadRequest, response.Code); err != nil {
		t.Error(err)
	}
}

func TestCreateEventEmptyName(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	payload := []byte(`{"name":"","startDate":1527894960, "endDate":1528046040}`)
	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))

	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusBadRequest, response.Code); err != nil {
		t.Error(err)
	}
}

func TestUpdateEventEndBeforeBeginning(t *testing.T) {
	h.clearTables()
	h.addEvent("deadbeef", "An event", 1528048800, 1528059600)
	access_token := h.addAnAdmin()

	payload := []byte(`{"name":"An event","startDate":1528052400, "endDate":1518063200}`)

	req, _ := http.NewRequest("PUT", "/api/v1/events/deadbeef", bytes.NewBuffer(payload))
	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusBadRequest, response.Code); err != nil {
		t.Error(err)
	}
}

func TestCreateEventWithLocationAndDescription(t *testing.T) {
	h.clearTables()
	access_token := h.addAnAdmin()

	payload := []byte(`{"name":"diada", "type":"presentation", "locationName": "Brébeuf", "location": {"lat": 45.50073714334654, "lng": -73.6241186484186}, "description": "First event description"}`)
	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))

	req.Header.Add("Authorization", "Bearer "+access_token)
	response := h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Error(err)
	}

	var event model.Event
	json.Unmarshal(response.Body.Bytes(), &event)

	if event.Location.Lat != 45.50073714334654 {
		t.Errorf("Expected lat to be '45.50073714334654'. Got '%v'", event.Location.Lat)
	}

	if event.Location.Lng != -73.6241186484186 {
		t.Errorf("Expected lng to be '-73.6241186484186'. Got '%v'", event.Location.Lng)
	}

	if event.LocationName != "Brébeuf" {
		t.Errorf("Expected event description to be 'Brébeuf'. Got '%v'", event.LocationName)
	}

	if event.Description != "First event description" {
		t.Errorf("Expected description to be 'First event description'. Got '%v'", event.Description)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events/"+event.UUID, nil)
	response = h.executeRequest(req)

	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

}

func TestCreateAndUpdateEventUniformRequired(t *testing.T) {
	h.clearTables()
	accessToken := h.addAnAdmin()

	payload := []byte(`{"name":"diada", "type":"presentation", "uniformRequired":1}`)
	req, _ := http.NewRequest("POST", "/api/v1/events", bytes.NewBuffer(payload))
	req.Header.Add("Authorization", "Bearer "+accessToken)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusCreated, response.Code); err != nil {
		t.Error(err)
	}

	var event model.Event
	json.Unmarshal(response.Body.Bytes(), &event)
	if event.UniformRequired != 1 {
		t.Errorf("Expected uniformRequired to be 1. Got '%v'", event.UniformRequired)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events/"+event.UUID, nil)
	response = h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}
	json.Unmarshal(response.Body.Bytes(), &event)
	if event.UniformRequired != 1 {
		t.Errorf("Expected uniformRequired to be 1 on GET. Got '%v'", event.UniformRequired)
	}

	updatePayload, _ := json.Marshal(map[string]interface{}{
		"name":            "diada",
		"type":            "presentation",
		"startDate":       event.StartDate,
		"endDate":         event.EndDate,
		"uniformRequired": 0,
	})
	req, _ = http.NewRequest("PUT", "/api/v1/events/"+event.UUID, bytes.NewBuffer(updatePayload))
	req.Header.Add("Authorization", "Bearer "+accessToken)
	response = h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Error(err)
	}

	req, _ = http.NewRequest("GET", "/api/v1/events/"+event.UUID, nil)
	response = h.executeRequest(req)
	json.Unmarshal(response.Body.Bytes(), &event)
	if event.UniformRequired != 0 {
		t.Errorf("Expected uniformRequired to be 0 after update. Got '%v'", event.UniformRequired)
	}
}

// Deleting an upcoming event tells the members, unless the admin asks not to.
func TestDeleteEventNotification(t *testing.T) {
	h.clearTables()
	accessToken := h.addAnAdmin()
	start := futureEventStart()
	h.addEvent("e1", "Told", start, start+7200)
	h.addEvent("e2", "Silent", start, start+7200)
	h.addEvent("e3", "Told again", start, start+7200)
	h.addEvent("e4", "Past", 1528048800, 1528059600)

	db, err := sql.Open("sqlite3", testDbName)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	notifications := func() int {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM notifications WHERE notificationType = ?", model.TypeEventDeleted).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	remove := func(url string) {
		req, _ := http.NewRequest("DELETE", "/api/v1"+url, nil)
		req.Header.Add("Authorization", "Bearer "+accessToken)
		if err := h.checkResponseCode(http.StatusOK, h.executeRequest(req).Code); err != nil {
			t.Fatal(err)
		}
		// The event is gone in every case.
		req, _ = http.NewRequest("GET", "/api/v1"+strings.Split(url, "?")[0], nil)
		if err := h.checkResponseCode(http.StatusNotFound, h.executeRequest(req).Code); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}

	remove("/events/e1")
	if count := notifications(); count != 1 {
		t.Errorf("Expected 1 notification after a plain delete. Got %d", count)
	}
	remove("/events/e2?notify=false")
	if count := notifications(); count != 1 {
		t.Errorf("Expected no new notification with notify=false. Got %d", count)
	}
	remove("/events/e3?notify=true")
	if count := notifications(); count != 2 {
		t.Errorf("Expected 2 notifications after notify=true. Got %d", count)
	}
	// A past event never sends one.
	remove("/events/e4")
	if count := notifications(); count != 2 {
		t.Errorf("Expected no notification for a past event. Got %d", count)
	}
}

// Updating an upcoming event tells the members, unless the admin asks not to.
func TestUpdateEventNotification(t *testing.T) {
	h.clearTables()
	accessToken := h.addAnAdmin()
	start := futureEventStart()
	h.addEvent("e1", "Upcoming", start, start+7200)
	h.addEvent("e2", "Past", 1528048800, 1528059600)

	db, err := sql.Open("sqlite3", testDbName)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	notifications := func() int {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM notifications WHERE notificationType = ?", model.TypeEventModified).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	update := func(url, name string, startDate int) {
		payload := []byte(fmt.Sprintf(`{"name":%q,"startDate":%d,"endDate":%d,"type":"practice"}`, name, startDate, startDate+7200))
		req, _ := http.NewRequest("PUT", "/api/v1"+url, bytes.NewBuffer(payload))
		req.Header.Add("Authorization", "Bearer "+accessToken)
		if err := h.checkResponseCode(http.StatusOK, h.executeRequest(req).Code); err != nil {
			t.Fatal(err)
		}
		// The event is updated in every case.
		req, _ = http.NewRequest("GET", "/api/v1"+strings.Split(url, "?")[0], nil)
		var e model.Event
		json.Unmarshal(h.executeRequest(req).Body.Bytes(), &e)
		if e.Name != name {
			t.Errorf("%s: expected the name '%s'. Got '%s'", url, name, e.Name)
		}
	}

	update("/events/e1", "Told", start)
	if count := notifications(); count != 1 {
		t.Errorf("Expected 1 notification after a plain update. Got %d", count)
	}
	update("/events/e1?notify=false", "Silent", start)
	if count := notifications(); count != 1 {
		t.Errorf("Expected no new notification with notify=false. Got %d", count)
	}
	update("/events/e1?notify=true", "Told again", start)
	if count := notifications(); count != 2 {
		t.Errorf("Expected 2 notifications after notify=true. Got %d", count)
	}
	// Saving the event as it is tells nobody: nothing changed.
	update("/events/e1", "Told again", start)
	if count := notifications(); count != 2 {
		t.Errorf("Expected no notification when nothing changed. Got %d", count)
	}
	// A past event never sends one.
	update("/events/e2", "Still past", 1528048800)
	if count := notifications(); count != 2 {
		t.Errorf("Expected no notification for a past event. Got %d", count)
	}
}

// Creating an event only tells the members when the admin asks for it:
// ?notify=true. Without it, or with anything else, no email is queued.
func TestCreateEventNotification(t *testing.T) {
	h.clearTables()
	accessToken := h.addAnAdmin()
	start := futureEventStart()

	db, err := sql.Open("sqlite3", testDbName)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	notifications := func() int {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM notifications WHERE notificationType = ?", model.TypeEventCreated).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	create := func(query string, startDate int) {
		payload := []byte(fmt.Sprintf(`{"name":"pràctica","startDate":%d, "endDate":%d, "type":"practice"}`, startDate, startDate+7200))
		req, _ := http.NewRequest("POST", "/api/v1/events"+query, bytes.NewBuffer(payload))
		req.Header.Add("Authorization", "Bearer "+accessToken)
		if err := h.checkResponseCode(http.StatusCreated, h.executeRequest(req).Code); err != nil {
			t.Fatal(err)
		}
	}

	create("", start)
	if count := notifications(); count != 0 {
		t.Errorf("Expected no notification by default. Got %d", count)
	}
	create("?notify=false", start)
	if count := notifications(); count != 0 {
		t.Errorf("Expected no notification with notify=false. Got %d", count)
	}
	create("?notify=true", start)
	if count := notifications(); count != 1 {
		t.Errorf("Expected 1 notification with notify=true. Got %d", count)
	}
	// A past event never sends one, even when asked.
	create("?notify=true", 1528048800)
	if count := notifications(); count != 1 {
		t.Errorf("Expected no notification for a past event. Got %d", count)
	}
}
