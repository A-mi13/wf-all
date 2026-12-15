package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/players/internal/domain"
)

// GetPlayerCard — GET /v1/players/{userId}: карточка для вошедшего (own, related, public, core); иначе единый 404.
func (h Handler) GetPlayerCard(ctx context.Context, req oapi.GetPlayerCardRequestObject) (oapi.GetPlayerCardResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.svc.Card(ctx, p.UserID, req.UserId, locale(req.Params.AcceptLanguage))
	if err != nil {
		return nil, err
	}
	k := c.Card
	body := oapi.PlayerCard{Access: oapi.PlayerCardAccess(c.Access), UserId: c.UserID, Nickname: k.Nickname,
		City: city(k.City), PrimaryPosition: position(k.Primary), SecondaryPosition: position(k.Secondary),
		ClaimedSkill: skill(k.Claimed), EffectiveSkill: skill(k.Effective), AgeYears: k.AgeYears,
		DisplayName: k.DisplayName, PreferredFoot: foot(k.Foot), HeightCm: k.HeightCM, ShirtNumber: k.ShirtNumber,
		FavouriteClub: k.Club, Motto: k.Motto, PreferredTimes: optTimes(k.Times)}
	return oapi.GetPlayerCard200JSONResponse{Body: body,
		Headers: oapi.GetPlayerCard200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// GetPublicPlayerCard — GET /v1/public/players/{nickname}: карточка гостя; иначе единый 404. Cache-Control: no-store
// (спека §6.2, ревью C1).
func (h Handler) GetPublicPlayerCard(ctx context.Context, req oapi.GetPublicPlayerCardRequestObject) (oapi.GetPublicPlayerCardResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	c, err := h.svc.PublicCard(ctx, req.Nickname, locale(req.Params.AcceptLanguage))
	if err != nil {
		return nil, err
	}
	k := c.Card
	body := oapi.PublicPlayerCard{Nickname: k.Nickname, ViaOldNickname: c.ViaOldNickname, City: city(k.City),
		SecondaryPosition: position(k.Secondary), ClaimedSkill: skill(k.Claimed), EffectiveSkill: skill(k.Effective),
		AgeYears: k.AgeYears, DisplayName: k.DisplayName, PreferredFoot: foot(k.Foot), HeightCm: k.HeightCM,
		ShirtNumber: k.ShirtNumber, FavouriteClub: k.Club, Motto: k.Motto, PreferredTimes: optTimes(k.Times)}
	// публичный профиль всегда заполнен (CHECK player_profiles_public_complete)
	if k.Primary != nil {
		body.PrimaryPosition = oapi.PlayerPosition(*k.Primary)
	}
	return oapi.GetPublicPlayerCard200JSONResponse{Body: body,
		Headers: oapi.GetPublicPlayerCard200ResponseHeaders{CacheControl: cacheNoStore}}, nil
}

func city(c *domain.CityRef) *oapi.PlayerCity {
	if c == nil {
		return nil
	}
	return &oapi.PlayerCity{Id: c.ID, Slug: c.Slug, Name: c.Name}
}

// optTimes — необязательное поле карточки: пусто или не видно — поля нет.
func optTimes(ts []domain.PlayTime) *[]oapi.PlayTime {
	if len(ts) == 0 {
		return nil
	}
	out := times(ts)
	return &out
}
