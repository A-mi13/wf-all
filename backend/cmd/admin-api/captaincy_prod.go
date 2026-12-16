//go:build !wf_e2e

package main

import (
	"wf/backend/internal/identity"
	playersmod "wf/backend/internal/players"
	"wf/backend/internal/teams"
)

// captainChecks — порты условий капитанства прод-сборки (спека identity §10.3, К1; спека players §10.2, план players R6):
// players.profile_complete — настоящая проверка players, teams.city_captaincy — настоящая проверка teams (спека teams
// §10.1: не капитан неархивной команды города, кроме паузы captain_permit_revoked); обе — в транзакции решения под
// ролью admin. Тестовые порты — только в сборке с тегом wf_e2e (captaincy_e2e.go); страж — TestCaptainChecksProdBuild.
func captainChecks() []identity.CaptainCheck {
	return []identity.CaptainCheck{playersmod.ProfileCompleteCheck(), teams.CityCaptaincyCheck()}
}
