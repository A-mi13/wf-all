package public_test

// pendingTeams2 — операции части 2 модуля teams (капитанство: передача, «капитан пропал», пауза, смена города) — в
// контракте с плана teams 1 (П5: нативщик строит экраны на моках), исполняются планом teams-2 (R1): до него нулевой
// teamshttp.Handler отвечает 501 http.not_implemented. Реализовала задача операцию — убрать её отсюда; список,
// pendingTeams2AtFreeze и их проверку в TestPendingTeamsExpire удаляет последняя задача плана teams-2.
var pendingTeams2 = []string{"startCaptaincyTransfer", "cancelCaptaincyTransfer", "acceptCaptaincyTransfer",
	"declineCaptaincyTransfer", "getTeamCaptaincy", "claimTeamCaptaincy", "withdrawTeamCaptaincyClaim", "resumeTeam",
	"previewCityChange", "changeMyCity"}

// pendingTeams2AtFreezeSHA256 — SHA-256 pendingTeams2AtFreeze (TestPendingTeamsExpire).
const pendingTeams2AtFreezeSHA256 = "bbbdb38646ebf01d7b61ef302de2a5b5c761cfe7343c229f1dbbddcc0d007e7e"

// pendingTeams2AtFreeze — замороженное множество части 2: не меняется (SHA-256 — константа выше), уменьшается только
// pendingTeams2.
var pendingTeams2AtFreeze = []string{
	// по алфавиту (TestPendingTeamsExpire)
	"acceptCaptaincyTransfer", "cancelCaptaincyTransfer", "changeMyCity", "claimTeamCaptaincy",
	"declineCaptaincyTransfer", "getTeamCaptaincy", "previewCityChange", "resumeTeam", "startCaptaincyTransfer",
	"withdrawTeamCaptaincyClaim",
}
