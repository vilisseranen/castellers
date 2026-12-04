package controller

import (
	"net/http"
	"time"

	"github.com/vilisseranen/castellers/common"
	"github.com/vilisseranen/castellers/model"
)

const ERRORGETREPORT = "error getting report"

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
