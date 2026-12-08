package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// Валюта города в карточке и предложении (доработка по ревью Task 12, отклонение 5) и код «город поля недоступен» у
// принятия предложения (ревью Task 9, m2).

// contractJSON — тело ответа, разобранное и сверенное со схемой контракта admin.
func contractJSON(t *testing.T, schema string, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
	if err := spec.Components.Schemas[schema].Value.VisitJSON(v); err != nil {
		t.Fatalf("ответ нарушает %s: %v\n%s", schema, err, rec.Body.String())
	}
	m, _ := v.(map[string]any)
	return m
}

// TestCardCityCurrency — city_currency — валюта страны города, а не цены поля: у бесплатного поля без цены currency
// null, city_currency есть; у поля с ценой в другой валюте — каждая своя; страна сменила валюту — в карточке новая
// city_currency, цена поля осталась со своей currency; страна выключена — city_currency прежняя (карточка открыта,
// geo.City её уже не видит). Предложение несёт ту же city_currency. Ответы сверяются со схемами контракта.
func TestCardCityCurrency(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	city, err := pitchestest.SeedCity(ctx, e.owner, pitchestest.City{Code: "XK", Currency: "KZT", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	by, err := pitchestest.SeedUser(ctx, e.owner, "cc_author")
	if err != nil {
		t.Fatal(err)
	}
	free, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Status: "published",
		Free: true, Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	price := int64(250000)
	priced, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Status: "published",
		Price: &price, Currency: "RUB", Lat: 45.01, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	sctx := auth.WithStaff(ctx, staffAs(perm.Moderator, city))
	card := func(id uuid.UUID) map[string]any {
		t.Helper()
		resp, err := e.h.GetPitchAdmin(sctx, oapi.GetPitchAdminRequestObject{PitchId: id})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		if err := resp.VisitGetPitchAdminResponse(rec); err != nil {
			t.Fatal(err)
		}
		return contractJSON(t, "AdminPitch", rec)
	}
	want := func(name string, m map[string]any, cityCur string, cur any, minor any) {
		t.Helper()
		if m["city_currency"] != cityCur || m["currency"] != cur || m["price_per_hour_minor"] != minor {
			t.Errorf("%s: city_currency %v, currency %v, цена %v; ждали %s, %v, %v", name, m["city_currency"],
				m["currency"], m["price_per_hour_minor"], cityCur, cur, minor)
		}
	}
	want("бесплатное", card(free), "KZT", nil, nil)
	want("с ценой", card(priced), "KZT", "RUB", float64(250000))

	e.exec(t, `UPDATE countries SET currency = 'USD' WHERE code = 'XK'`)
	want("валюта страны сменилась", card(priced), "USD", "RUB", float64(250000))

	prop := uuid.Must(uuid.NewV7())
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, version, created_at,
		updated_at) VALUES ($1, $2, $3, '{"price_per_hour_minor": 300000}', 'pending', 1, $4, $4)`, prop, priced, by,
		testNow)
	presp, err := e.h.GetPitchEditProposalAdmin(sctx, oapi.GetPitchEditProposalAdminRequestObject{ProposalId: prop})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := presp.VisitGetPitchEditProposalAdminResponse(rec); err != nil {
		t.Fatal(err)
	}
	if m := contractJSON(t, "AdminPitchEditProposal", rec); m["city_currency"] != "USD" {
		t.Errorf("предложение: city_currency %v", m["city_currency"])
	}

	e.exec(t, `UPDATE countries SET is_enabled = false WHERE code = 'XK'`)
	want("страна выключена", card(free), "USD", nil, nil)
}

// TestAcceptCityUnavailableCodeDocumented — страна города выключена, предложение меняет цену: принятие отвечает
// pitches.not_found (валюте новой цены неоткуда взяться, mergeChecked), и этот код объявлен в x-error-codes операции.
func TestAcceptCityUnavailableCodeDocumented(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	city, err := pitchestest.SeedCity(ctx, e.owner, pitchestest.City{Code: "XL", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	by, err := pitchestest.SeedUser(ctx, e.owner, "cu_author")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Status: "published",
		Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	prop := uuid.Must(uuid.NewV7())
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, version, created_at,
		updated_at) VALUES ($1, $2, $3, '{"price_per_hour_minor": 300000}', 'pending', 1, $4, $4)`, prop, pid, by, testNow)
	e.exec(t, `UPDATE countries SET is_enabled = false WHERE code = 'XL'`)
	_, err = e.h.AcceptPitchEditProposal(auth.WithStaff(ctx, staffAs(perm.Moderator, city)),
		oapi.AcceptPitchEditProposalRequestObject{ProposalId: prop, Body: &oapi.PitchEditAcceptRequest{PitchVersion: 1}})
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok {
		t.Fatalf("ждали ошибку клиенту, получили %v", err)
	}
	code := pe.Problem().Code
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, item := range spec.Paths.Map() {
		// встроенная спека oapi-codegen — с operationId в PascalCase
		if op := item.Post; op != nil && strings.EqualFold(op.OperationID, "acceptPitchEditProposal") {
			raw, _ := op.Extensions["x-error-codes"].([]any)
			for _, c := range raw {
				s, _ := c.(string)
				listed = append(listed, s)
			}
		}
	}
	if code != "pitches.not_found" || !slices.Contains(listed, code) {
		t.Fatalf("код %s; x-error-codes acceptPitchEditProposal: %v", code, listed)
	}
}
