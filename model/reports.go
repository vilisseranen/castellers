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
