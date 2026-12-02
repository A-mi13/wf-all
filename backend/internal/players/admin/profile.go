package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/pdheader"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
)

// Профиль игрока для сотрудника (спека players §7.2, getPlayerProfileAdmin): причина обязательна всем (имя игрока —
// тоже ПД); без почты, телефона, даты рождения и возраста.

// GetPlayerProfileAdmin — GET /v1/players/profiles/{userId}.
func (h *Handler) GetPlayerProfileAdmin(ctx context.Context, req oapi.GetPlayerProfileAdminRequestObject) (oapi.GetPlayerProfileAdminResponseObject, error) {
	if !h.ready() {
		return nil, errNotImplemented
	}
	if _, err := staffOf(ctx); err != nil {
		return nil, err
	}
	reason, err := pdheader.AccessReason(req.Params.XWFAccessReason)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.AdminProfile(ctx, req.UserId, reason)
	if err != nil {
		return nil, err
	}
	return oapi.GetPlayerProfileAdmin200JSONResponse{Body: adminProfile(p),
		Headers: oapi.GetPlayerProfileAdmin200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// adminProfile — AdminPlayerProfile контракта; avatar до economy — null.
func adminProfile(p players.AdminProfile) oapi.AdminPlayerProfile {
	out := oapi.AdminPlayerProfile{
		UserId: p.UserID, Nickname: p.Nickname, CityId: p.CityID, Status: p.Status, Adult: p.Adult,
		PrimaryPosition: enumPtr[oapi.PlayerPosition](p.PrimaryPosition), SecondaryPosition: enumPtr[oapi.PlayerPosition](p.SecondaryPosition),
		ClaimedSkill: enumPtr[oapi.SkillLevel](p.ClaimedSkill), ConfirmedSkill: enumPtr[oapi.SkillLevel](p.ConfirmedSkill),
		EffectiveSkill: enumPtr[oapi.SkillLevel](p.EffectiveSkill), ConfirmedSkillMatches: p.ConfirmedSkillMatches,
		DisplayName: p.DisplayName, ShowAge: p.ShowAge, PreferredFoot: enumPtr[oapi.PreferredFoot](p.PreferredFoot),
		HeightCm: p.HeightCM, ShirtNumber: p.ShirtNumber, FavouriteClub: p.FavouriteClub, Motto: p.Motto,
		PreferredTimes: enums[oapi.PlayTime](p.PreferredTimes), ProfileComplete: p.ProfileComplete,
		Visibility: oapi.AdminPlayerVisibility{Public: p.Visibility.Public, Effective: p.Visibility.Effective,
			PublicFields: publicFields(p.Visibility.PublicFields), PublicSince: utc(p.Visibility.PublicSince),
			ConsentVersion: p.Visibility.ConsentVersion},
		Consents: make([]oapi.AdminPlayerConsent, 0, len(p.Consents)),
	}
	for _, c := range p.Consents {
		out.Consents = append(out.Consents, oapi.AdminPlayerConsent{Action: oapi.PlayerConsentAction(c.Action),
			ConsentVersion: c.ConsentVersion, PublicFields: publicFields(c.PublicFields),
			ClientKind: oapi.PlayerClientKind(c.ClientKind), CreatedAt: c.CreatedAt.UTC()})
	}
	return out
}

// enumPtr — строковое значение домена в тип перечисления контракта (nil — null).
func enumPtr[T ~string, S ~string](v *S) *T {
	if v == nil {
		return nil
	}
	out := T(*v)
	return &out
}

// enums — срез значений домена в срез перечисления контракта (пустой — [], не null).
func enums[T ~string, S ~string](vs []S) []T {
	out := make([]T, 0, len(vs))
	for _, v := range vs {
		out = append(out, T(v))
	}
	return out
}

func publicFields(fs []domain.PublicField) []oapi.PublicField { return enums[oapi.PublicField](fs) }
