package admin_test

// pendingTeams2 — операции части 2 модуля teams в админке (запросы «капитан пропал») — в контракте с плана teams 1 (П5),
// исполняются планом teams-2 (R1): до него нулевой *teamsadmin.Handler отвечает 501 http.not_implemented. Список,
// pendingTeams2AtFreeze и их проверку в TestPendingTeamsExpire удаляет последняя задача плана teams-2.
var pendingTeams2 = []string{"listCaptaincyClaims", "approveCaptaincyClaim", "rejectCaptaincyClaim"}

// pendingTeams2AtFreezeSHA256 — SHA-256 pendingTeams2AtFreeze (TestPendingTeamsExpire).
const pendingTeams2AtFreezeSHA256 = "b12aeb869e28b102585c6b2ac2c9298566f24aec5af76a30ff6fe17b079c0bbe"

// pendingTeams2AtFreeze — замороженное множество части 2 (по алфавиту): не меняется, уменьшается только pendingTeams2.
var pendingTeams2AtFreeze = []string{"approveCaptaincyClaim", "listCaptaincyClaims", "rejectCaptaincyClaim"}
