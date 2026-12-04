package tests

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/vilisseranen/castellers/model"
)

func (test *TestHelper) addTypedEvent(uuid, name, eventType string, startDate, cancelled int) {
	db, err := sql.Open("sqlite3", testDbName)
	if err != nil {
		tFatal(err)
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO events(uuid, name, startDate, endDate, type, description, locationName, lat, lng, cancelled) VALUES(?, ?, ?, ?, ?, '', '', 0.0, 0.0, ?)",
		uuid, name, startDate, startDate+7200, eventType, cancelled)
	tFatal(err)
}

func (test *TestHelper) addReportParticipation(eventUUID, memberUUID, answer, presence string) {
	db, err := sql.Open("sqlite3", testDbName)
	if err != nil {
		tFatal(err)
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO participation(event_uuid, member_uuid, answer, presence) VALUES(?, ?, ?, ?)",
		eventUUID, memberUUID, answer, presence)
	tFatal(err)
}

func TestLastPracticesReport(t *testing.T) {
	h.clearTables()
	adminToken := h.addAnAdmin() // deadfeed, Romà
	h.addAMember()               // deadbeef, Ramon
	h.addMember("cafecafe", "Anna", "Puig", "", "", "", "", "member", "anna@puig.ca", "")

	// 2024: the last practice has confirmed presences.
	h.addTypedEvent("a2024001", "Assaig de novembre", "practice", 1731283200, 0)
	h.addTypedEvent("a2024002", "Darrer assaig 2024", "practice", 1734307200, 0)
	h.addReportParticipation("a2024001", "cafecafe", "yes", "yes")
	h.addReportParticipation("a2024002", "deadbeef", "yes", "yes")
	h.addReportParticipation("a2024002", "cafecafe", "yes", "") // said yes, did not come
	h.addReportParticipation("a2024002", "deadfeed", "", "yes") // came without answering

	// 2025: an earlier practice with presences, then the last one (Dec 31 at
	// 22:00 in Montreal, already 2026 in UTC) with answers only. A later
	// presentation and a later cancelled practice do not count.
	h.addTypedEvent("a2025001", "Assaig de desembre", "practice", 1765756800, 0)
	h.addTypedEvent("a2025002", "Actuació", "presentation", 1766275200, 0)
	h.addTypedEvent("a2025003", "Assaig anul·lat", "practice", 1766361600, 1)
	h.addTypedEvent("a2025004", "Darrer assaig 2025", "practice", 1767236400, 0)
	h.addReportParticipation("a2025001", "deadfeed", "yes", "yes")
	h.addReportParticipation("a2025004", "deadbeef", "yes", "")
	h.addReportParticipation("a2025004", "cafecafe", "yes", "")
	h.addReportParticipation("a2025004", "deadfeed", "no", "")

	// A practice in the future is not part of the report.
	h.addTypedEvent("a2099001", "Futur", "practice", 4102444800, 0)

	req, _ := http.NewRequest("GET", "/api/v1/reports/last-practices", nil)
	req.Header.Add("Authorization", "Bearer "+adminToken)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Fatal(err)
	}

	var report []model.YearLastPractice
	if err := json.Unmarshal(response.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report) != 2 {
		t.Fatalf("Expected 2 years, got %d: %s", len(report), response.Body.String())
	}

	y2025 := report[0]
	if y2025.Year != 2025 || y2025.EventUUID != "a2025004" {
		t.Errorf("Expected the last practice of 2025 first, got %d %s", y2025.Year, y2025.EventUUID)
	}
	if y2025.Source != model.REPORTSOURCEANSWERS || y2025.Count != 2 {
		t.Errorf("Expected 2 members from the answers in 2025, got %d from %s", y2025.Count, y2025.Source)
	}
	if y2025.Count == 2 && (y2025.Members[0].FirstName != "Anna" || y2025.Members[1].FirstName != "Ramon") {
		t.Errorf("Expected Anna then Ramon in 2025, got %v", y2025.Members)
	}

	y2024 := report[1]
	if y2024.Year != 2024 || y2024.EventUUID != "a2024002" {
		t.Errorf("Expected the last practice of 2024, got %d %s", y2024.Year, y2024.EventUUID)
	}
	if y2024.Source != model.REPORTSOURCEPRESENCE || y2024.Count != 2 {
		t.Errorf("Expected 2 confirmed presences in 2024, got %d from %s", y2024.Count, y2024.Source)
	}
	for _, m := range y2024.Members {
		if m.UUID == "cafecafe" {
			t.Errorf("Anna said yes but was not present in 2024: she should not be listed")
		}
	}
}

func TestLastPracticesReportNobodyRecorded(t *testing.T) {
	h.clearTables()
	adminToken := h.addAnAdmin()
	h.addTypedEvent("a2024002", "Darrer assaig 2024", "practice", 1734307200, 0)

	req, _ := http.NewRequest("GET", "/api/v1/reports/last-practices", nil)
	req.Header.Add("Authorization", "Bearer "+adminToken)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Fatal(err)
	}
	var report []model.YearLastPractice
	json.Unmarshal(response.Body.Bytes(), &report)
	if len(report) != 1 || report[0].Source != model.REPORTSOURCENONE || report[0].Count != 0 || report[0].Members == nil {
		t.Errorf("Expected one year with nobody recorded, got %s", response.Body.String())
	}
}

func TestLastPracticesReportAdminsOnly(t *testing.T) {
	h.clearTables()
	memberToken := h.addAMember()

	req, _ := http.NewRequest("GET", "/api/v1/reports/last-practices", nil)
	req.Header.Add("Authorization", "Bearer "+memberToken)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusUnauthorized, response.Code); err != nil {
		t.Error(err)
	}
}

func TestReportData(t *testing.T) {
	h.clearTables()
	adminToken := h.addAnAdmin()
	h.addAMember()

	h.addTypedEvent("b0000001", "Assaig TOHU", "practice", 1734307200, 0)
	h.addTypedEvent("b0000002", "Actuació", "presentation", 1734393600, 0)
	h.addTypedEvent("b0000003", "Anul·lat", "practice", 1734480000, 1)
	h.addTypedEvent("b0000004", "Massa tard", "practice", 1767236400, 0)
	h.addReportParticipation("b0000001", "deadbeef", "yes", "yes")
	h.addReportParticipation("b0000002", "deadfeed", "yes", "")
	h.addReportParticipation("b0000003", "deadbeef", "yes", "")

	req, _ := http.NewRequest("GET", "/api/v1/reports/data?from=1730000000&to=1760000000", nil)
	req.Header.Add("Authorization", "Bearer "+adminToken)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusOK, response.Code); err != nil {
		t.Fatal(err)
	}
	var data model.ReportData
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Events) != 2 || data.Events[0].UUID != "b0000001" || data.Events[1].UUID != "b0000002" {
		t.Errorf("Expected the 2 events of the period that are not cancelled, got %v", data.Events)
	}
	if len(data.Participation) != 2 {
		t.Errorf("Expected 2 participations, got %v", data.Participation)
	}
	if len(data.Members) != 2 {
		t.Errorf("Expected 2 members, got %v", data.Members)
	}

	req, _ = http.NewRequest("GET", "/api/v1/reports/data?from=10&to=5", nil)
	req.Header.Add("Authorization", "Bearer "+adminToken)
	response = h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusBadRequest, response.Code); err != nil {
		t.Error(err)
	}
}

func TestReportDataAdminsOnly(t *testing.T) {
	h.clearTables()
	memberToken := h.addAMember()
	req, _ := http.NewRequest("GET", "/api/v1/reports/data", nil)
	req.Header.Add("Authorization", "Bearer "+memberToken)
	response := h.executeRequest(req)
	if err := h.checkResponseCode(http.StatusUnauthorized, response.Code); err != nil {
		t.Error(err)
	}
}
