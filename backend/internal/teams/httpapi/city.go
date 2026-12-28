package httpapi

import (
	"context"
	"fmt"
	"time"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/teams"
)

// PreviewCityChange — GET /v1/me/city-change-preview: команды, где игрок капитан в текущем городе (по ним changeMyCity
// ждёт ответ); вице нет или он скрыт — vice null.
func (h Handler) PreviewCityChange(ctx context.Context, req oapi.PreviewCityChangeRequestObject) (oapi.PreviewCityChangeResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.PreviewCityChange(ctx, p.UserID, req.Params.CityId, countryLocale)
	if err != nil {
		return nil, err
	}
	body := oapi.CityChangePreview{CaptainOf: make([]oapi.CityChangeTeam, 0, len(out.CaptainOf)),
		ChoicesRequired: out.ChoicesRequired}
	for _, t := range out.CaptainOf {
		team := oapi.CityChangeTeam{TeamId: t.TeamID, Name: t.Name}
		if t.Vice != nil {
			team.Vice = &oapi.CityChangeVice{UserId: t.Vice.UserID, Available: t.Vice.Available}
		}
		body.CaptainOf = append(body.CaptainOf, team)
	}
	return oapi.PreviewCityChange200JSONResponse{Body: body,
		Headers: oapi.PreviewCityChange200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// rereadTimeout — срок чтения Me после коммита смены города.
const rereadTimeout = 5 * time.Second

// ChangeMyCity — PATCH /v1/me/city: новый город и ответы по командам; ответ — Me ручки getMe identity, прочитанный
// после коммита (R20) на ctx без отмены: обрыв клиента или срок запроса сразу после коммита не теряет ответ, и повтор
// с тем же ключом его отдаёт. WithoutCancel снимает и срок запроса — взамен свой короткий. Сбой самого чтения — ошибка
// при уже сменённом городе: повтор с тем же ключом — 409 idempotency.replay_unavailable, состояние — getMe.
func (h Handler) ChangeMyCity(ctx context.Context, req oapi.ChangeMyCityRequestObject) (oapi.ChangeMyCityResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	choices := make([]teams.CityChoice, 0, len(req.Body.CaptaincyChoices))
	for _, c := range req.Body.CaptaincyChoices {
		choices = append(choices, teams.CityChoice{TeamID: c.TeamId, Choice: string(c.Choice)})
	}
	if err := h.svc.ChangeCity(ctx, p.UserID, req.Body.CityId, choices); err != nil {
		return nil, err
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rereadTimeout)
	defer cancel()
	resp, err := h.me.GetMe(rctx, oapi.GetMeRequestObject{})
	if err != nil {
		return nil, err
	}
	me, ok := resp.(oapi.GetMe200JSONResponse)
	if !ok {
		return nil, fmt.Errorf("teams: смена города: ответ getMe — %T", resp)
	}
	return oapi.ChangeMyCity200JSONResponse{Body: me.Body,
		Headers: oapi.ChangeMyCity200ResponseHeaders{CacheControl: cachePrivate}}, nil
}
