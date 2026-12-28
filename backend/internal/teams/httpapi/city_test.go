package httpapi_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/teams"
	teamshttp "wf/backend/internal/teams/httpapi"
)

func (f *fakeService) PreviewCityChange(_ context.Context, user, city uuid.UUID, locale string) (teams.CityChangePreview, error) {
	f.took("preview", user, city)
	f.locale = locale
	return f.cityView, f.err
}

func (f *fakeService) ChangeCity(_ context.Context, user, city uuid.UUID, choices []teams.CityChoice) error {
	f.took("change", user, city)
	f.choices = choices
	return f.err
}

// Превью: вице — id и доступность, вице нет — null; команд нет — пустой массив, не null.
func TestPreviewCityChange(t *testing.T) {
	t.Parallel()
	city := uuid.New()
	f := &fakeService{partTwo: partTwo{cityView: teams.CityChangePreview{ChoicesRequired: true, CaptainOf: []teams.CityChangeTeam{
		{TeamID: teamID, Name: "Быки", Vice: &teams.CityChangeVice{UserID: otherID, Available: true}},
		{TeamID: reqID, Name: "Волки"}}}}}
	h := teamshttp.New(f, fakeMe{})
	req := oapi.PreviewCityChangeRequestObject{Params: oapi.PreviewCityChangeParams{CityId: city}}
	resp, err := h.PreviewCityChange(signedIn(), req)
	want := oapi.PreviewCityChange200JSONResponse{Body: oapi.CityChangePreview{ChoicesRequired: true,
		CaptainOf: []oapi.CityChangeTeam{{TeamId: teamID, Name: "Быки", Vice: &oapi.CityChangeVice{UserId: otherID, Available: true}},
			{TeamId: reqID, Name: "Волки"}}}, Headers: oapi.PreviewCityChange200ResponseHeaders{CacheControl: "private, no-store"}}
	if err != nil || !reflect.DeepEqual(resp, want) || f.actor != userID || f.target != city {
		t.Fatalf("превью %+v %v", resp, err)
	}
	f.cityView = teams.CityChangePreview{}
	resp, err = h.PreviewCityChange(signedIn(), req)
	if b := resp.(oapi.PreviewCityChange200JSONResponse).Body; err != nil || b.CaptainOf == nil || b.ChoicesRequired {
		t.Fatalf("пустое превью: %+v %v", b, err)
	}
}

// Смена города: ответы — как в теле; Me читается только после успеха смены; отказ смены — её ошибка, Me не читается;
// Me не прочитан — его ошибка (город уже сменён).
func TestChangeMyCity(t *testing.T) {
	t.Parallel()
	city, meCalls := uuid.New(), 0
	req := oapi.ChangeMyCityRequestObject{Body: &oapi.ChangeMyCityJSONRequestBody{CityId: city,
		CaptaincyChoices: []oapi.CityChangeChoice{{TeamId: teamID, Choice: "pause"}, {TeamId: reqID, Choice: "stay_remote"}}}}
	f := &fakeService{err: teams.ErrCityChangeNeedsChoices}
	h := teamshttp.New(f, fakeMe{cityID: city, called: &meCalls})
	if resp, err := h.ChangeMyCity(signedIn(), req); !errors.Is(err, teams.ErrCityChangeNeedsChoices) || resp != nil || meCalls != 0 {
		t.Fatalf("отказ: %v %v, чтений Me %d", resp, err, meCalls)
	}
	f.err = nil
	resp, err := h.ChangeMyCity(signedIn(), req)
	if err != nil {
		t.Fatal(err)
	}
	r := resp.(oapi.ChangeMyCity200JSONResponse)
	if r.Body.CityId != city || r.Body.Id != userID || r.Headers.CacheControl != "private, no-store" || meCalls != 1 {
		t.Fatalf("ответ %+v, чтений Me %d", r, meCalls)
	}
	if want := []teams.CityChoice{{TeamID: teamID, Choice: "pause"}, {TeamID: reqID, Choice: "stay_remote"}}; !reflect.DeepEqual(f.choices, want) ||
		f.actor != userID || f.target != city {
		t.Fatalf("вход: %v от %v в %v", f.choices, f.actor, f.target)
	}
	broken := errors.New("сбой чтения Me")
	if resp, err := teamshttp.New(f, fakeMe{err: broken}).ChangeMyCity(signedIn(), req); !errors.Is(err, broken) || resp != nil {
		t.Fatalf("Me не прочитан: %v %v", resp, err)
	}
}

// meFunc — MeSource функцией.
type meFunc func(context.Context) (oapi.GetMeResponseObject, error)

func (f meFunc) GetMe(ctx context.Context, _ oapi.GetMeRequestObject) (oapi.GetMeResponseObject, error) {
	return f(ctx)
}

// Me после коммита читается на ctx без отмены запроса, но со своим сроком — не дольше 5 с; игрок — тот же.
func TestChangeMyCityReadsMeDetached(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(signedIn())
	cancel()
	me := meFunc(func(ctx context.Context) (oapi.GetMeResponseObject, error) {
		at, ok := ctx.Deadline()
		if left := time.Until(at); ctx.Err() != nil || !ok || left > 5*time.Second {
			t.Errorf("ctx чтения Me: ошибка %v, срок %v (осталось %v)", ctx.Err(), ok, left)
		}
		if p, _ := auth.From(ctx); p == nil || p.UserID != userID {
			t.Errorf("игрок чтения Me: %+v", p)
		}
		return oapi.GetMe200JSONResponse{Body: oapi.Me{Id: userID}}, nil
	})
	req := oapi.ChangeMyCityRequestObject{Body: &oapi.ChangeMyCityJSONRequestBody{CityId: uuid.New()}}
	if _, err := teamshttp.New(&fakeService{}, me).ChangeMyCity(ctx, req); err != nil {
		t.Fatal(err)
	}
}
