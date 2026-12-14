package admin_test

// pendingTeams1 — операции части 1 модуля teams в админке, которые собранный сервер ещё не исполняет (план teams 1, R1;
// прецедент pitches R11): нулевой *teamsadmin.Handler отвечает 501 http.not_implemented. Реализовала задача операцию —
// убрать её отсюда (TestNoStubOperations: «реализована? убрать из списка»). Опустошает и удаляет (вместе с
// pendingTeams1AtFreeze) Task 10 плана teams 1. Срок списка — TestPendingTeamsExpire.
var pendingTeams1 = []string{"listTeams", "getTeam", "clearTeamDescription", "forceRenameTeam", "archiveTeam"}

// pendingTeams1AtFreezeSHA256 — SHA-256 pendingTeams1AtFreeze (TestPendingTeamsExpire).
const pendingTeams1AtFreezeSHA256 = "adbc0d123dc5c9034f8fed2346a4939d32c68f0d23282db1d7a93f2d297fea86"

// pendingTeams1AtFreeze — замороженное множество части 1 (по алфавиту): не меняется — SHA-256 сверяется с константой;
// уменьшается только pendingTeams1.
var pendingTeams1AtFreeze = []string{"archiveTeam", "clearTeamDescription", "forceRenameTeam", "getTeam", "listTeams"}
