package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/pdheader"
)

// Поиск игрока по нику (спека players §7.2, findPlayerByNickname): ник — X-WF-Lookup-Nickname в percent-encoding,
// после декодирования не длиннее 64 символов (рун, не байт — ревью T1), без управляющих и невидимых; битая кодировка —
// 400, иначе 422 по полю заголовка. Форму ника решает normalize_text в базе: неверная форма — 404.

const (
	fieldLookupNickname = "header.X-WF-Lookup-Nickname"
	maxLookupNickname   = 64 // символов после декодирования
)

// FindPlayerByNickname — GET /v1/players/lookup.
func (h *Handler) FindPlayerByNickname(ctx context.Context, req oapi.FindPlayerByNicknameRequestObject) (oapi.FindPlayerByNicknameResponseObject, error) {
	if !h.ready() {
		return nil, errNotImplemented
	}
	if _, err := staffOf(ctx); err != nil {
		return nil, err
	}
	nick, err := pdheader.Lookup(req.Params.XWFLookupNickname, fieldLookupNickname, maxLookupNickname, pdheader.Runes)
	if err != nil {
		return nil, err
	}
	reason, err := pdheader.AccessReason(req.Params.XWFAccessReason)
	if err != nil {
		return nil, err
	}
	r, err := h.svc.LookupByNickname(ctx, nick, reason)
	if err != nil {
		return nil, err
	}
	return oapi.FindPlayerByNickname200JSONResponse{
		Body:    oapi.PlayerLookup{UserId: r.UserID, Nickname: r.Nickname, CityId: r.CityID, Status: r.Status},
		Headers: oapi.FindPlayerByNickname200ResponseHeaders{CacheControl: cachePrivate},
	}, nil
}
