package admin_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/players"
	playersadmin "wf/backend/internal/players/admin"
	"wf/backend/internal/players/internal/domain"
)

// fakeAdmin — сервис-подделка: запоминает вход, отвечает заданным.
type fakeAdmin struct {
	nick, reason string
	actor        players.Actor
	clear        players.ClearInput
	calls        int
}

func (f *fakeAdmin) AdminProfile(_ context.Context, uid uuid.UUID, reason string) (players.AdminProfile, error) {
	f.calls++
	f.reason = reason
	return players.AdminProfile{UserID: uid}, nil
}

func (f *fakeAdmin) ClearFields(_ context.Context, a players.Actor, uid uuid.UUID, in players.ClearInput) (players.AdminProfile, error) {
	f.calls++
	f.actor, f.clear = a, in
	return players.AdminProfile{UserID: uid}, nil
}

func (f *fakeAdmin) LookupByNickname(_ context.Context, nick, reason string) (players.LookupResult, error) {
	f.calls++
	f.nick, f.reason = nick, reason
	return players.LookupResult{Nickname: nick}, nil
}

var member = &auth.Staff{StaffID: uuid.New(), Role: "owner", Stage: auth.StageActive, Version: 7}

func withStaff() context.Context { return auth.WithStaff(context.Background(), member) }

func problem(t *testing.T, err error) httpx.Problem {
	t.Helper()
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok {
		t.Fatalf("ошибка %v — не ProblemError", err)
	}
	return pe.Problem()
}

const reason = "%D0%BE%D0%B1%D1%80%D0%B0%D1%89%D0%B5%D0%BD%D0%B8%D0%B5%204812" // «обращение 4812»

// TestLookupNicknameHeader — ник поиска: 64 кириллических символа (128 байт) — до сервиса, 65 — 422 maxLength по
// header.X-WF-Lookup-Nickname (предел в рунах, ревью T1); битая кодировка — 400; причина разбирается pdheader; без
// сотрудника — 401; нулевой хендлер — 501. Сервис при отказе не зовётся.
func TestLookupNicknameHeader(t *testing.T) {
	t.Parallel()
	f := &fakeAdmin{}
	h := playersadmin.New(f)
	call := func(ctx context.Context, nick, why string) error {
		_, err := h.FindPlayerByNickname(ctx, oapi.FindPlayerByNicknameRequestObject{
			Params: oapi.FindPlayerByNicknameParams{XWFLookupNickname: nick, XWFAccessReason: why}})
		return err
	}
	if err := call(withStaff(), strings.Repeat("%D0%96", 64), reason); err != nil || f.nick != strings.Repeat("Ж", 64) ||
		f.reason != "обращение 4812" {
		t.Fatalf("64 символа: %v %q %q", err, f.nick, f.reason)
	}
	cases := []struct {
		name, nick, why string
		status          int
		field, rule     string
	}{
		{"65 символов", strings.Repeat("%D0%96", 65), reason, http.StatusUnprocessableEntity, "header.X-WF-Lookup-Nickname", "maxLength"},
		{"битая кодировка", "kosta%D0", reason, http.StatusBadRequest, "header.X-WF-Lookup-Nickname", "format"},
		{"невидимый", "kosta%E2%80%8B", reason, http.StatusUnprocessableEntity, "header.X-WF-Lookup-Nickname", "format"},
		{"короткая причина", "kosta_10", "ab", http.StatusUnprocessableEntity, "header.X-WF-Access-Reason", "minLength"},
	}
	for _, c := range cases {
		p := problem(t, call(withStaff(), c.nick, c.why))
		if p.Status != c.status || len(p.Errors) != 1 || p.Errors[0] != (httpx.FieldError{Field: c.field, Code: c.rule}) {
			t.Errorf("%s: %+v", c.name, p)
		}
	}
	if p := problem(t, call(context.Background(), "kosta_10", reason)); p.Status != http.StatusUnauthorized {
		t.Errorf("без сотрудника: %+v", p)
	}
	if f.calls != 1 {
		t.Fatalf("сервис вызван %d раз, ждали 1", f.calls)
	}
	var zero playersadmin.Handler
	if _, err := zero.FindPlayerByNickname(withStaff(), oapi.FindPlayerByNicknameRequestObject{}); problem(t, err).Status != http.StatusNotImplemented {
		t.Fatalf("нулевой хендлер: %v", err)
	}
}

// TestClearHandlerMapsInput — тело очистки и снимок сессии уходят в сервис как есть: поля, код, комментарий, id учётки
// и версия auth.Staff; причина профиля — декодированная.
func TestClearHandlerMapsInput(t *testing.T) {
	t.Parallel()
	f := &fakeAdmin{}
	h := playersadmin.New(f)
	comment := "ссылка в девизе"
	uid := uuid.New()
	if _, err := h.ClearPlayerProfileFields(withStaff(), oapi.ClearPlayerProfileFieldsRequestObject{UserId: uid,
		Body: &oapi.ClearPlayerFieldsRequest{Fields: []oapi.PlayerClearableField{"motto", "display_name"},
			ReasonCode: "other", Comment: &comment}}); err != nil {
		t.Fatal(err)
	}
	if f.actor != (players.Actor{StaffID: member.StaffID, Version: 7}) || f.clear.ReasonCode != "other" ||
		f.clear.Comment != comment ||
		!slices.Equal(f.clear.Fields, []domain.PublicField{domain.FieldMotto, domain.FieldDisplayName}) {
		t.Fatalf("вход сервиса: %+v %+v", f.actor, f.clear)
	}
	if _, err := h.GetPlayerProfileAdmin(withStaff(), oapi.GetPlayerProfileAdminRequestObject{UserId: uid,
		Params: oapi.GetPlayerProfileAdminParams{XWFAccessReason: reason}}); err != nil || f.reason != "обращение 4812" {
		t.Fatalf("профиль: %v %q", err, f.reason)
	}
}
