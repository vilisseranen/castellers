package mail

import (
	"context"
	"fmt"
	"html/template"
	"time"

	"github.com/vilisseranen/castellers/common"
	"github.com/vilisseranen/castellers/model"
)

// EmailParticipationChangedPayload is the email telling an admin, or a leader
// of the musicians, that somebody changed their answer to an event after the
// list of the participants was sent.
type EmailParticipationChangedPayload struct {
	// Member receives the email.
	Member model.Member `json:"member"`
	Event  model.Event  `json:"event"`
	// Changed is the member whose answer changed, Author who changed it: the
	// member, a parent for a dependent, or an admin.
	Changed model.Member `json:"changed"`
	Author  model.Member `json:"author"`
	Before  string       `json:"before"`
	After   string       `json:"after"`
	// Registered is the number of members expected at the event after the
	// change, as in the list of the participants.
	Registered int `json:"registered"`
}

// participationAnswerLabel translates an answer; no answer, or "maybe", is
// written as no answer, as in the list of the participants.
func participationAnswerLabel(answer, language string) string {
	switch answer {
	case common.AnswerYes:
		return common.Translate("summary_participate_yes", language)
	case common.AnswerNo:
		return common.Translate("summary_participate_no", language)
	case common.AnswerMaybe:
		return common.Translate("participation_changed_maybe", language)
	}
	return common.Translate("summary_no_answer", language)
}

// participationChangedEmail builds the email of a changed answer.
func participationChangedEmail(payload EmailParticipationChangedPayload, location *time.Location, now time.Time) emailInfo {
	language := payload.Member.Language
	name := template.HTMLEscapeString(payload.Changed.FirstName + " " + payload.Changed.LastName)
	text := fmt.Sprintf("<strong>%s</strong> : %s → <strong>%s</strong>",
		name,
		participationAnswerLabel(payload.Before, language),
		participationAnswerLabel(payload.After, language))
	if payload.Author.UUID != "" && payload.Author.UUID != payload.Changed.UUID {
		author := template.HTMLEscapeString(payload.Author.FirstName + " " + payload.Author.LastName)
		text += "<br/>" + fmt.Sprintf(common.Translate("participation_changed_by", language), author)
	}
	email := emailInfo{}
	email.Header = emailHeader{Title: fmt.Sprintf(common.Translate("participation_changed_subject", language),
		payload.Changed.FirstName+" "+payload.Changed.LastName, payload.Event.Name)}
	email.Top = emailTop{
		Title:    common.Translate("greetings", language) + " " + payload.Member.FirstName,
		Subtitle: common.Translate("participation_changed_intro", language),
		To:       payload.Member.Email}
	email.MainSections = []emailMain{{
		Title:    payload.Event.Name,
		Subtitle: fmt.Sprintf(common.Translate("registeredForEvent", language), payload.Registered),
		Text:     formatWhen(payload.Event, location, now, language) + "<br/><br/>" + text}}
	email.Actions = []emailAction{{
		Title: common.Translate("participation_changed_action_title", language),
		Text:  common.Translate("participation_changed_action_text", language),
		Buttons: []Button{{
			Text: common.Translate("participation_changed_action_button", language),
			Link: common.GetConfigString("domain") + "/eventShow/" + payload.Event.UUID,
		}},
	}}
	email.Bottom = emailBottom{
		ProfileLink: common.GetConfigString("domain") + "/memberEdit/" + payload.Member.UUID,
		MyProfile:   common.Translate("email_my_profile", language),
		Suggestions: common.Translate("email_suggestions", language)}
	email.ImageSource = common.GetConfigString("cdn") + "/static/img/"
	return email
}

func SendParticipationChangedEmail(ctx context.Context, payload EmailParticipationChangedPayload) error {
	ctx, span := tracer.Start(ctx, "mail.SendParticipationChangedEmail")
	defer span.End()

	location, err := time.LoadLocation("America/Montreal")
	if err != nil {
		common.Error("%v\n", err)
		return err
	}
	if err = sendMail(ctx, participationChangedEmail(payload, location, time.Now())); err != nil {
		common.Error("Error sending Email: " + err.Error())
		return err
	}
	return nil
}
