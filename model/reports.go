package model

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/vilisseranen/castellers/common"
)

// Where the attendance of a report comes from.
const (
	// REPORTSOURCEPRESENCE: the presences confirmed by an admin.
	REPORTSOURCEPRESENCE = "presence"
	// REPORTSOURCEANSWERS: nobody was marked present, so the members who
	// answered "yes" are assumed to have come.
	REPORTSOURCEANSWERS = "answers"
	// REPORTSOURCENONE: neither presences nor answers were recorded.
	REPORTSOURCENONE = "none"
)

// ReportMember is a member listed in a report. A purged member has no name
// left: they are listed with their UUID and type only.
type ReportMember struct {
	UUID      string `json:"uuid"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Type      string `json:"type"`
	Status    string `json:"status"`
}

// YearLastPractice is the attendance at the last practice of a year.
type YearLastPractice struct {
	Year      int            `json:"year"`
	EventUUID string         `json:"eventUuid"`
	EventName string         `json:"eventName"`
	StartDate uint           `json:"startDate"`
	Source    string         `json:"source"`
	Count     int            `json:"count"`
	Members   []ReportMember `json:"members"`
}

func reportLocation() *time.Location {
	location, err := time.LoadLocation("America/Montreal")
	if err != nil {
		common.Warn("Cannot load America/Montreal, using UTC: %s", err.Error())
		return time.UTC
	}
	return location
}

// GetLastPracticeAttendance returns, for every year (Montreal time) with at
// least one practice that already started before now, who came to the last
// practice of that year. Deleted and cancelled events are skipped. When no
// presence was confirmed at that practice, the members who answered "yes"
// are counted instead. Years are sorted from the most recent.
func GetLastPracticeAttendance(ctx context.Context, now time.Time) ([]YearLastPractice, error) {
	ctx, span := tracer.Start(ctx, "GetLastPracticeAttendance")
	defer span.End()

	location := reportLocation()

	rows, err := db.QueryContext(ctx, fmt.Sprintf(
		"SELECT uuid, name, startDate FROM %s WHERE type = ? AND deleted = 0 AND cancelled = 0 AND startDate <= ? ORDER BY startDate ASC",
		EVENTS_TABLE), "practice", now.Unix())
	if err != nil {
		return nil, err
	}
	lastByYear := map[int]YearLastPractice{}
	for rows.Next() {
		var y YearLastPractice
		if err := rows.Scan(&y.EventUUID, &y.EventName, &y.StartDate); err != nil {
			rows.Close()
			return nil, err
		}
		y.Year = time.Unix(int64(y.StartDate), 0).In(location).Year()
		// Sorted by date: the last one of the year wins.
		lastByYear[y.Year] = y
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	if len(lastByYear) == 0 {
		return []YearLastPractice{}, nil
	}

	// Every member, former ones included: who came years ago may have left.
	m := Member{}
	members, err := m.GetAll(ctx, []string{
		MEMBERSSTATUSCREATED, MEMBERSSTATUSACTIVATED, MEMBERSSTATUSPAUSED,
		MEMBERSSTATUSDELETED, MEMBERSSTATUSPURGED}, []string{})
	if err != nil {
		return nil, err
	}
	membersByUUID := map[string]Member{}
	for _, member := range members {
		membersByUUID[member.UUID] = member
	}

	report := []YearLastPractice{}
	for _, y := range lastByYear {
		uuids, err := eventMembersWith(ctx, y.EventUUID, "presence")
		if err != nil {
			return nil, err
		}
		y.Source = REPORTSOURCEPRESENCE
		if len(uuids) == 0 {
			uuids, err = eventMembersWith(ctx, y.EventUUID, "answer")
			if err != nil {
				return nil, err
			}
			y.Source = REPORTSOURCEANSWERS
		}
		if len(uuids) == 0 {
			y.Source = REPORTSOURCENONE
		}
		y.Members = []ReportMember{}
		for _, uuid := range uuids {
			member, ok := membersByUUID[uuid]
			if !ok {
				// The member row is gone: nothing to show.
				continue
			}
			y.Members = append(y.Members, ReportMember{
				UUID:      member.UUID,
				FirstName: member.FirstName,
				LastName:  member.LastName,
				Type:      member.Type,
				Status:    member.Status,
			})
		}
		sort.SliceStable(y.Members, func(i, j int) bool {
			a, b := y.Members[i], y.Members[j]
			// Purged members (no name) at the end.
			if (a.FirstName == "") != (b.FirstName == "") {
				return a.FirstName != ""
			}
			if a.FirstName != b.FirstName {
				return a.FirstName < b.FirstName
			}
			return a.LastName < b.LastName
		})
		y.Count = len(y.Members)
		report = append(report, y)
	}
	sort.Slice(report, func(i, j int) bool { return report[i].Year > report[j].Year })
	return report, nil
}

// eventMembersWith returns the members whose column ("presence" or "answer")
// is "yes" for an event.
func eventMembersWith(ctx context.Context, eventUUID, column string) ([]string, error) {
	if column != "presence" && column != "answer" {
		return nil, fmt.Errorf("invalid participation column %q", column)
	}
	rows, err := db.QueryContext(ctx, fmt.Sprintf(
		"SELECT member_uuid FROM %s WHERE event_uuid = ? AND %s = ?",
		PARTICIPATION_TABLE, column), eventUUID, common.AnswerYes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	uuids := []string{}
	for rows.Next() {
		var uuid string
		if err := rows.Scan(&uuid); err != nil {
			return nil, err
		}
		uuids = append(uuids, uuid)
	}
	return uuids, rows.Err()
}

// ReportEvent is an event in the raw data of the reports.
type ReportEvent struct {
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	StartDate    uint   `json:"startDate"`
	Type         string `json:"type"`
	LocationName string `json:"locationName"`
}

// ReportParticipation is the answer and the presence of a member at an event.
type ReportParticipation struct {
	EventUUID  string `json:"eventUuid"`
	MemberUUID string `json:"memberUuid"`
	Answer     string `json:"answer"`
	Presence   string `json:"presence"`
}

// ReportDataMember is a member in the raw data of the reports: only what the
// reports need, no contact information.
type ReportDataMember struct {
	UUID       string `json:"uuid"`
	FirstName  string `json:"firstName"`
	LastName   string `json:"lastName"`
	Type       string `json:"type"`
	Status     string `json:"status"`
	CreatedAt  int64  `json:"createdAt"`
	Musician   int    `json:"musician"`
	ShirtSize  int    `json:"shirtSize"`
	ShirtSince string `json:"shirtSince"`
}

// ReportData is everything the reports are computed from, for a period.
type ReportData struct {
	From           int64                 `json:"from"`
	To             int64                 `json:"to"`
	Events         []ReportEvent         `json:"events"`
	Participation  []ReportParticipation `json:"participation"`
	Members        []ReportDataMember    `json:"members"`
	DuesCollection []DuesCollection      `json:"duesCollections"`
	DuesStates     []DuesState           `json:"duesStates"`
}

// GetReportData returns the events that started in [from, to) (Unix seconds),
// without deleted and cancelled ones, the answers and presences at those
// events, every member (former ones included) and all the dues collections
// with the state of each member. The reports are computed from it.
func GetReportData(ctx context.Context, from, to int64) (ReportData, error) {
	ctx, span := tracer.Start(ctx, "GetReportData")
	defer span.End()

	data := ReportData{From: from, To: to, Events: []ReportEvent{}, Participation: []ReportParticipation{}, Members: []ReportDataMember{}}

	rows, err := db.QueryContext(ctx, fmt.Sprintf(
		"SELECT uuid, name, startDate, type, COALESCE(locationName, '') FROM %s WHERE deleted = 0 AND cancelled = 0 AND startDate >= ? AND startDate < ? ORDER BY startDate ASC",
		EVENTS_TABLE), from, to)
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var e ReportEvent
		if err := rows.Scan(&e.UUID, &e.Name, &e.StartDate, &e.Type, &e.LocationName); err != nil {
			rows.Close()
			return data, err
		}
		data.Events = append(data.Events, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return data, err
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, fmt.Sprintf(
		"SELECT p.event_uuid, p.member_uuid, COALESCE(p.answer, ''), COALESCE(p.presence, '') FROM %s p "+
			"JOIN %s e ON e.uuid = p.event_uuid "+
			"WHERE e.deleted = 0 AND e.cancelled = 0 AND e.startDate >= ? AND e.startDate < ?",
		PARTICIPATION_TABLE, EVENTS_TABLE), from, to)
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var p ReportParticipation
		if err := rows.Scan(&p.EventUUID, &p.MemberUUID, &p.Answer, &p.Presence); err != nil {
			rows.Close()
			return data, err
		}
		data.Participation = append(data.Participation, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return data, err
	}
	rows.Close()

	m := Member{}
	members, err := m.GetAll(ctx, []string{
		MEMBERSSTATUSCREATED, MEMBERSSTATUSACTIVATED, MEMBERSSTATUSPAUSED,
		MEMBERSSTATUSDELETED, MEMBERSSTATUSPURGED}, []string{})
	if err != nil {
		return data, err
	}
	for _, member := range members {
		data.Members = append(data.Members, ReportDataMember{
			UUID:       member.UUID,
			FirstName:  member.FirstName,
			LastName:   member.LastName,
			Type:       member.Type,
			Status:     member.Status,
			CreatedAt:  member.CreatedAt,
			Musician:   member.Musician,
			ShirtSize:  member.ShirtSize,
			ShirtSince: member.ShirtSince,
		})
	}

	if data.DuesCollection, err = GetDuesCollections(ctx, 0); err != nil {
		return data, err
	}
	if data.DuesStates, err = GetDuesStates(ctx, 0, ""); err != nil {
		return data, err
	}
	return data, nil
}
