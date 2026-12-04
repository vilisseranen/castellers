package controller

import (
	"net/http"
	"strconv"
	"time"

	"github.com/vilisseranen/castellers/common"
	"github.com/vilisseranen/castellers/model"
)

const (
	ERRORGETREPORT           = "error getting report"
	ERRORINVALIDREPORTPERIOD = "invalid report period"
)

// GetLastPracticesReport lists, for every year, who came to the last practice
// of the year (admins only).
func GetLastPracticesReport(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "GetLastPracticesReport")
	defer span.End()

	report, err := model.GetLastPracticeAttendance(ctx, time.Now())
	if err != nil {
		common.Warn("Error getting the last practices report: %s", err.Error())
		RespondWithError(w, http.StatusInternalServerError, ERRORGETREPORT)
		return
	}
	RespondWithJSON(w, http.StatusOK, report)
}

// GetReportData returns the raw data the reports are computed from (admins
// only). The period is given by the query parameters from and to (Unix
// seconds, to excluded); by default, everything up to a year from now.
func GetReportData(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "GetReportData")
	defer span.End()

	now := time.Now()
	from := int64(0)
	to := now.AddDate(1, 0, 0).Unix()
	if v := r.URL.Query().Get("from"); v != "" {
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			RespondWithError(w, http.StatusBadRequest, ERRORINVALIDREPORTPERIOD)
			return
		}
		from = parsed
	}
	if v := r.URL.Query().Get("to"); v != "" {
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			RespondWithError(w, http.StatusBadRequest, ERRORINVALIDREPORTPERIOD)
			return
		}
		to = parsed
	}
	if to <= from {
		RespondWithError(w, http.StatusBadRequest, ERRORINVALIDREPORTPERIOD)
		return
	}

	data, err := model.GetReportData(ctx, from, to)
	if err != nil {
		common.Warn("Error getting the report data: %s", err.Error())
		RespondWithError(w, http.StatusInternalServerError, ERRORGETREPORT)
		return
	}
	RespondWithJSON(w, http.StatusOK, data)
}
