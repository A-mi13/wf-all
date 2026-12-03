package httpapi

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
)

func ptr[T any](v T) *T { return &v }

// Разбор тела PATCH в трёх состояниях (план R1): отсутствует — не Set; null — Set+Null (show_age: null — как false по
// контракту); значение — Set+V.
func TestParsePatch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		body string
		want domain.Patch
	}{
		{"только присланное", `{"primary_position":"MID"}`,
			domain.Patch{Primary: domain.Opt[domain.Position]{Set: true, V: domain.PositionMID}}},
		{"null очищает", `{"motto":null,"height_cm":null,"secondary_position":null}`,
			domain.Patch{Motto: domain.Opt[string]{Set: true, Null: true}, HeightCM: domain.Opt[int]{Set: true, Null: true},
				Secondary: domain.Opt[domain.Position]{Set: true, Null: true}}},
		{"show_age null — как false", `{"show_age":null}`, domain.Patch{ShowAge: domain.Opt[bool]{Set: true}}},
		{"preferred_times null — пусто", `{"preferred_times":null}`,
			domain.Patch{Times: domain.Opt[[]domain.PlayTime]{Set: true, Null: true}}},
		{"все поля", `{"primary_position":"DEF","secondary_position":"GK","claimed_skill":"amateur","display_name":"Костя",
			"show_age":true,"preferred_foot":"left","height_cm":181,"shirt_number":10,"favourite_club":"Динамо",
			"motto":"До свистка","preferred_times":["weekend_day","weekday_morning"]}`,
			domain.Patch{Primary: domain.Opt[domain.Position]{Set: true, V: domain.PositionDEF},
				Secondary:   domain.Opt[domain.Position]{Set: true, V: domain.PositionGK},
				Claimed:     domain.Opt[domain.Skill]{Set: true, V: domain.SkillAmateur},
				DisplayName: domain.Opt[string]{Set: true, V: "Костя"}, ShowAge: domain.Opt[bool]{Set: true, V: true},
				Foot:     domain.Opt[domain.Foot]{Set: true, V: domain.FootLeft},
				HeightCM: domain.Opt[int]{Set: true, V: 181}, ShirtNumber: domain.Opt[int]{Set: true, V: 10},
				Club: domain.Opt[string]{Set: true, V: "Динамо"}, Motto: domain.Opt[string]{Set: true, V: "До свистка"},
				Times: domain.Opt[[]domain.PlayTime]{Set: true,
					V: []domain.PlayTime{domain.PlayTimeWeekendDay, domain.PlayTimeWeekdayMorning}}}},
	} {
		got, err := parsePatch([]byte(c.body))
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v\nждали %+v", c.name, got, err, c.want)
		}
	}
	// тип не тот (валидатор контракта отверг бы раньше) — 400 по полю, без значения в ошибке
	_, err := parsePatch([]byte(`{"height_cm":"сто"}`))
	if e, ok := errors.AsType[*httpx.Error](err); !ok || e.Problem().Status != http.StatusBadRequest {
		t.Fatalf("тип не тот: %v", err)
	}
}

// Каждое свойство PlayerProfileUpdate контракта разбирается (patchFields): новое поле контракта без разбора молча
// игнорировалось бы — 200 без изменения.
func TestPatchFieldsMatchContract(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	s := spec.Components.Schemas["PlayerProfileUpdate"]
	if s == nil || s.Value == nil || len(s.Value.Properties) == 0 {
		t.Fatal("нет схемы PlayerProfileUpdate")
	}
	var contract []string
	for name := range s.Value.Properties {
		contract = append(contract, name)
	}
	slices.Sort(contract)
	got := slices.Sorted(slices.Values(patchFields))
	if !slices.Equal(got, contract) {
		t.Fatalf("разбор PATCH %v, контракт %v", got, contract)
	}
}

// fakeService — сервис, который не должен быть вызван.
type fakeService struct {
	players.Service
	called bool
}

func (f *fakeService) UpdateMyProfile(context.Context, uuid.UUID, domain.Patch) (players.Profile, error) {
	f.called = true
	return players.Profile{}, nil
}

// Сырого тела в ctx нет (RawBody не подключён к сборке) — сбой 500, а не «ничего не прислано» и 200 без изменений.
func TestUpdateWithoutRawBody(t *testing.T) {
	t.Parallel()
	svc := &fakeService{}
	ctx := auth.With(context.Background(), &auth.Principal{UserID: uuid.New(), SessionID: uuid.New()})
	_, err := New(svc).UpdateMyPlayerProfile(ctx, oapi.UpdateMyPlayerProfileRequestObject{Body: &oapi.PlayerProfileUpdate{
		Motto: ptr("x")}})
	if err == nil || svc.called {
		t.Fatalf("err = %v, сервис вызван: %v", err, svc.called)
	}
	if _, ok := errors.AsType[*httpx.Error](err); ok {
		t.Fatalf("ответ клиенту вместо сбоя сборки: %v", err)
	}
}

// Нулевое значение Handler — 501 http.not_implemented на каждой операции (как identity, R2 плана I-1).
func TestZeroHandler501(t *testing.T) {
	t.Parallel()
	var h Handler
	ctx := context.Background()
	errs := []error{}
	_, err := h.GetMyPlayerProfile(ctx, oapi.GetMyPlayerProfileRequestObject{})
	errs = append(errs, err)
	_, err = h.UpdateMyPlayerProfile(ctx, oapi.UpdateMyPlayerProfileRequestObject{})
	errs = append(errs, err)
	_, err = h.SetMyPlayerVisibility(ctx, oapi.SetMyPlayerVisibilityRequestObject{})
	errs = append(errs, err)
	_, err = h.GetPlayerCard(ctx, oapi.GetPlayerCardRequestObject{})
	errs = append(errs, err)
	_, err = h.GetPublicPlayerCard(ctx, oapi.GetPublicPlayerCardRequestObject{})
	errs = append(errs, err)
	for i, err := range errs {
		e, ok := errors.AsType[*httpx.Error](err)
		if !ok || e.Problem().Status != http.StatusNotImplemented || e.Problem().Code != httpx.CodeNotImplemented {
			t.Errorf("операция %d: %v", i, err)
		}
	}
}
