package public

import (
	"context"

	geohttp "wf/backend/internal/geo/httpapi"
	"wf/backend/internal/httpapi/public/oapi"
	identityhttp "wf/backend/internal/identity/httpapi"
	matcheshttp "wf/backend/internal/matches/httpapi"
	notifyhttp "wf/backend/internal/notify/httpapi"
	pitcheshttp "wf/backend/internal/pitches/httpapi"
	"wf/backend/internal/platform/appversion"
	playershttp "wf/backend/internal/players/httpapi"
	teamshttp "wf/backend/internal/teams/httpapi"
)

// Server собирает публичный API: встраивает хендлеры модулей (internal/<модуль>/httpapi),
// операции платформы (тег platform) реализует сам. Компилятор ловит и нереализованную
// операцию, и реализованную двумя модулями (неоднозначный метод) — спека §8.2.
type Server struct {
	geohttp.Handler // тег geo: справочник городов, автоопределение
	// тег identity: вход, аккаунт, сессии; нулевое значение — 501 на каждую операцию (план I-1, R2)
	identityHandler
	// тег players: свой профиль, видимость, карточки; нулевое значение — 501 на каждую операцию (план players, Task 1)
	playersHandler
	// тег pitches: поля города, карточка, добавление, предложения, фото; нулевое значение — 501 на каждую операцию
	pitchesHandler
	// тег teams: команды, состав, обращения, капитанство, смена города; нулевое значение — 501 на каждую операцию
	teamsHandler
	// тег matches: лента, карточка, запись, решения ведущего; нулевое значение — 501 на каждую операцию (план matches 1,
	// Task 1а)
	matchesHandler
	// тег notify: уведомления; операций в контракте ещё нет (Шаг 0 плана matches 1)
	notifyHandler
	versions appversion.Reader
}

// identityHandler, playersHandler, pitchesHandler, teamsHandler, matchesHandler, notifyHandler — имена встроенных
// полей: хендлеры модулей называются одинаково (Handler), а второй встроенный Handler — ошибка компиляции
// «duplicate field». Модуль-реализатора apitest.Owners берёт из пакета типа.
type (
	identityHandler = identityhttp.Handler
	playersHandler  = playershttp.Handler
	pitchesHandler  = pitcheshttp.Handler
	teamsHandler    = teamshttp.Handler
	matchesHandler  = matcheshttp.Handler
	notifyHandler   = notifyhttp.Handler
)

var _ oapi.StrictServerInterface = Server{}

// ответ changeMyCity (teams) — Me обработчика identity того же процесса (план teams 2, R20)
var _ teamshttp.MeSource = identityhttp.Handler{}

// cacheMinVersion — min-version кэшируется на минуту (спека geo §4.2): смена версий в админке
// доходит до приложений не позже чем через минуту.
const cacheMinVersion = "public, max-age=60"

// GetAppMinVersion — GET /v1/app/min-version (тег platform). Незаведённая платформа — 200 с
// null-полями: приложение работает без проверки версии.
func (s Server) GetAppMinVersion(ctx context.Context, req oapi.GetAppMinVersionRequestObject) (oapi.GetAppMinVersionResponseObject, error) {
	// незнакомую платформу отверг валидатор контракта (400 enum); своей проверки нет — её нельзя
	// покрыть тестом, а пропущенное значение лишь не найдёт строку (CHECK таблицы) → null-поля
	p := req.Params.Platform
	v, ok, err := s.versions.Get(ctx, appversion.Platform(p))
	if err != nil {
		return nil, err
	}
	body := oapi.AppMinVersion{Platform: p}
	if ok {
		body.MinVersion, body.RecommendedVersion, body.StoreUrl = &v.Min, &v.Recommended, &v.StoreURL
	}
	return oapi.GetAppMinVersion200JSONResponse{Body: body,
		Headers: oapi.GetAppMinVersion200ResponseHeaders{CacheControl: cacheMinVersion}}, nil
}
