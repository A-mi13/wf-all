//go:build !wf_e2e

package main

import (
	"wf/backend/internal/identity"
	playersmod "wf/backend/internal/players"
)

// captainChecks — порты условий капитанства прод-сборки (спека identity §10.3, К1; спека players §10.2, план players R6):
// players.profile_complete — настоящая проверка players (транзакция решения, роль admin); teams.city_captaincy —
// «недоступно» до модуля teams, поэтому заявку по-прежнему не одобрить. Тестовые порты — только в сборке с тегом wf_e2e
// (captaincy_e2e.go); страж — TestCaptainChecksProdBuild.
func captainChecks() []identity.CaptainCheck {
	return []identity.CaptainCheck{playersmod.ProfileCompleteCheck(), identity.UnavailableCheck(identity.CheckCityCaptaincy)}
}
