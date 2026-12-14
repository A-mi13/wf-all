package public_test

// pendingTeams1 — операции части 1 модуля teams, которые собранный сервер ещё не исполняет (план teams 1, R1; прецедент
// pitches R11): нулевой teamshttp.Handler отвечает 501 http.not_implemented. Реализовала задача операцию — убрать её
// отсюда (TestNoStubOperations: «реализована? убрать из списка»). Опустошает и удаляет (вместе с pendingTeams1AtFreeze)
// Task 9 плана teams 1. Срок списка — TestPendingTeamsExpire.
var pendingTeams1 = []string{"createTeam", "getTeam", "getTeamBySlug", "getTeamCaptainConsent", "updateTeam",
	"renameTeam", "disbandTeam", "listCityTeams", "listMyTeams", "listMyTeamHistory", "getTeamMembers",
	"setTeamCaptainVisibility", "updateTeamMember", "removeTeamMember", "leaveTeam", "setTeamViceCaptain",
	"issueTeamInviteLink", "getTeamInviteLink", "revokeTeamInviteLink", "previewTeamInvite", "joinTeamByInvite",
	"inviteToTeam", "listTeamInvitations", "cancelTeamInvitation", "listMyTeamInvitations", "acceptTeamInvitation",
	"declineTeamInvitation", "requestToJoinTeam", "listTeamJoinRequests", "acceptTeamJoinRequest",
	"declineTeamJoinRequest", "listMyTeamJoinRequests", "withdrawTeamJoinRequest"}

// pendingTeams1AtFreezeSHA256 — SHA-256 pendingTeams1AtFreeze (TestPendingTeamsExpire).
const pendingTeams1AtFreezeSHA256 = "e5265d662178ec9368ffe5b008e6a05d459bead4a8edf6a51760bb8679ffb991"

// pendingTeams1AtFreeze — замороженное множество части 1 (контракт teams заморожен Task 2): не меняется — его SHA-256
// сверяется с константой; уменьшается только pendingTeams1, его подмножество, поэтому операция другого модуля или новая
// операция без хендлера в список не прячется.
var pendingTeams1AtFreeze = []string{
	// по алфавиту (TestPendingTeamsExpire)
	"acceptTeamInvitation", "acceptTeamJoinRequest", "cancelTeamInvitation", "createTeam", "declineTeamInvitation",
	"declineTeamJoinRequest", "disbandTeam", "getTeam", "getTeamBySlug", "getTeamCaptainConsent", "getTeamInviteLink",
	"getTeamMembers", "inviteToTeam", "issueTeamInviteLink", "joinTeamByInvite", "leaveTeam", "listCityTeams",
	"listMyTeamHistory", "listMyTeamInvitations", "listMyTeamJoinRequests", "listMyTeams", "listTeamInvitations",
	"listTeamJoinRequests", "previewTeamInvite", "removeTeamMember", "renameTeam", "requestToJoinTeam",
	"revokeTeamInviteLink", "setTeamCaptainVisibility", "setTeamViceCaptain", "updateTeam", "updateTeamMember",
	"withdrawTeamJoinRequest",
}
