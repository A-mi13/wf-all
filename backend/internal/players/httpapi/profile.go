package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
)

// GetMyPlayerProfile — GET /v1/me/player-profile: свой профиль (строки нет — умолчания).
func (h Handler) GetMyPlayerProfile(ctx context.Context, _ oapi.GetMyPlayerProfileRequestObject) (oapi.GetMyPlayerProfileResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.MyProfile(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	return oapi.GetMyPlayerProfile200JSONResponse{Body: profile(out),
		Headers: oapi.GetMyPlayerProfile200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// UpdateMyPlayerProfile — PATCH /v1/me/player-profile: частичная правка (тело — из ctx, RawBody; R1).
func (h Handler) UpdateMyPlayerProfile(ctx context.Context, _ oapi.UpdateMyPlayerProfileRequestObject) (oapi.UpdateMyPlayerProfileResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := rawBody(ctx)
	if err != nil {
		return nil, err
	}
	patch, err := parsePatch(raw)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.UpdateMyProfile(ctx, p.UserID, patch)
	if err != nil {
		return nil, err
	}
	return oapi.UpdateMyPlayerProfile200JSONResponse{Body: profile(out),
		Headers: oapi.UpdateMyPlayerProfile200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// SetMyPlayerVisibility — PUT /v1/me/player-profile/visibility: показ всем и журнал согласий (client_kind — по peer).
func (h Handler) SetMyPlayerVisibility(ctx context.Context, req oapi.SetMyPlayerVisibilityRequestObject) (oapi.SetMyPlayerVisibilityResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	in := players.VisibilityInput{Client: clientKind(ctx)}
	if b := req.Body; b != nil {
		in.Public = b.Public
		if b.ConsentVersion != nil {
			in.ConsentVersion = *b.ConsentVersion
		}
		in.Fields = make([]domain.PublicField, 0, len(b.PublicFields))
		for _, f := range b.PublicFields {
			in.Fields = append(in.Fields, domain.PublicField(f))
		}
	}
	out, err := h.svc.SetVisibility(ctx, p.UserID, in)
	if err != nil {
		return nil, err
	}
	return oapi.SetMyPlayerVisibility200JSONResponse{Body: profile(out),
		Headers: oapi.SetMyPlayerVisibility200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// profile — свой профиль в схему PlayerProfile; avatar до economy — null (спека §3.5).
func profile(p players.Profile) oapi.PlayerProfile {
	v := p.Visibility
	out := oapi.PlayerProfile{
		AgeYears: p.AgeYears, ClaimedSkill: skill(p.ClaimedSkill), ConfirmedSkill: skill(p.ConfirmedSkill),
		ConfirmedSkillMatches: p.ConfirmedSkillMatches, DisplayName: p.DisplayName, EffectiveSkill: skill(p.EffectiveSkill),
		FavouriteClub: p.FavouriteClub, HeightCm: p.HeightCM, Motto: p.Motto, PreferredFoot: foot(p.PreferredFoot),
		PreferredTimes: times(p.PreferredTimes), PrimaryPosition: position(p.PrimaryPosition),
		ProfileComplete: p.ProfileComplete, SecondaryPosition: position(p.SecondaryPosition), ShareUrl: p.ShareURL,
		ShirtNumber: p.ShirtNumber, ShowAge: p.ShowAge, Version: p.Version,
		Visibility: oapi.PlayerVisibility{
			Consent: oapi.PlayerConsent{AcceptedVersion: v.Consent.AcceptedVersion,
				CurrentVersion: v.Consent.CurrentVersion, Url: v.Consent.URL},
			Effective: v.Effective, Public: v.Public, PublicAllowed: v.PublicAllowed,
			PublicConsentOutdated: v.PublicConsentOutdated, PublicSince: v.PublicSince,
			PublicFields: make([]oapi.PublicField, 0, len(v.PublicFields)),
		},
	}
	for _, f := range v.PublicFields {
		out.Visibility.PublicFields = append(out.Visibility.PublicFields, oapi.PublicField(f))
	}
	return out
}

func skill(s *domain.Skill) *oapi.SkillLevel {
	if s == nil {
		return nil
	}
	v := oapi.SkillLevel(*s)
	return &v
}

func position(p *domain.Position) *oapi.PlayerPosition {
	if p == nil {
		return nil
	}
	v := oapi.PlayerPosition(*p)
	return &v
}

func foot(f *domain.Foot) *oapi.PreferredFoot {
	if f == nil {
		return nil
	}
	v := oapi.PreferredFoot(*f)
	return &v
}

// times — набор времени; всегда не nil (в схеме — массив, «не указано» — пустой).
func times(ts []domain.PlayTime) []oapi.PlayTime {
	out := make([]oapi.PlayTime, 0, len(ts))
	for _, t := range ts {
		out = append(out, oapi.PlayTime(t))
	}
	return out
}
