//go:build !wf_e2e

package main

import (
	"wf/backend/internal/identity"
	"wf/backend/internal/players"
	"wf/backend/internal/teams"
)

// captainChecks — порты условий капитанства прод-сборки (спека players §10.2, спека teams §10.1, план teams Task 8):
// players.profile_complete — заполненность профиля, teams.city_captaincy — не капитан неархивной команды города (кроме
// паузы captain_permit_revoked); обе — в транзакции заявки под ролью api. Тестовые порты — только в сборке с тегом
// wf_e2e (captaincy_e2e.go); страж — TestCaptainChecksProdBuild.
func captainChecks() []identity.CaptainCheck {
	return []identity.CaptainCheck{players.ProfileCompleteCheck(), teams.CityCaptaincyCheck()}
}
