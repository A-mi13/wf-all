package domain

import "time"

// Сроки капитанства (спека §11.1): передача ждёт принимающего 7 дней (pending; у awaiting_permit срока нет); капитан
// «пропал» — последняя активность старше 60 дней.
const (
	TransferTTL   = 7 * 24 * time.Hour
	InactiveAfter = 60 * 24 * time.Hour
)

// CaptainFacts — что статус команды знает о её капитане (R13 плана 2): удалён, в периоде удаления (Hidden), живая
// строка бана login (Banned; без срока — BannedForever), живой допуск в городе команды, живое ограничение captain,
// флаг «пропал» (teams.away_since).
type CaptainFacts struct {
	Deleted, Hidden, Banned, BannedForever, PermitLive, CaptainRestricted, Away bool
}

// PauseReason — причина паузы команды по фактам капитана (R13, Р49); "" — команда активна. Порядок: удалён или в
// периоде удаления → бан → нет допуска или ограничение captain → «пропал».
func PauseReason(f CaptainFacts) string {
	switch {
	case f.Deleted || f.Hidden:
		return PauseCaptainDeleted
	case f.Banned:
		return PauseCaptainBanned
	case !f.PermitLive || f.CaptainRestricted:
		return PauseCaptainPermitRevoked
	case f.Away:
		return PauseCaptainAway
	}
	return ""
}

// Abandoned — команда брошена (П9): капитан удалён или забанен бессрочно и других активных не скрытых членов нет.
// Период удаления (Hidden без Deleted) — нет: отмена удаления вернёт капитана.
func Abandoned(f CaptainFacts, othersActive int) bool {
	return (f.Deleted || f.BannedForever) && othersActive == 0
}

// Причины, по которым игрок не может стать капитаном команды (Р53; передача, подписчик, смена города, превью).
const (
	CandidacyNotMember        = "not_member"
	CandidacyBanned           = "banned"
	CandidacyRestricted       = "restricted"
	CandidacyCaptainElsewhere = "captain_elsewhere_in_city"
	CandidacyNoPermit         = "no_permit"
)

// CandidateFacts — факты кандидата в капитаны команды: активный член, в периоде удаления, живая строка бана login,
// живое ограничение captain, живой допуск в городе команды, капитан другой неархивной команды города (включая
// приостановленную — Р53).
type CandidateFacts struct {
	ActiveMember, Hidden, Banned, CaptainRestricted, PermitLive, CaptainElsewhere bool
}

// CaptainCandidacy — причины в порядке not_member (не активный член или скрыт — в составе не считается), banned,
// restricted, captain_elsewhere_in_city, no_permit; пусто — может.
func CaptainCandidacy(f CandidateFacts) []string {
	var out []string
	if !f.ActiveMember || f.Hidden {
		out = append(out, CandidacyNotMember)
	}
	if f.Banned {
		out = append(out, CandidacyBanned)
	}
	if f.CaptainRestricted {
		out = append(out, CandidacyRestricted)
	}
	if f.CaptainElsewhere {
		out = append(out, CandidacyCaptainElsewhere)
	}
	if !f.PermitLive {
		out = append(out, CandidacyNoPermit)
	}
	return out
}

// Основание запроса «капитан пропал» (R16).
const (
	ClaimBasisTeamPaused      = "team_paused"
	ClaimBasisCaptainInactive = "captain_inactive"
)

// ClaimBasis — основание запроса «пропал» (R16): пауза без капитана (captain_banned, captain_deleted,
// captain_permit_revoked) — team_paused; иначе captain_inactive ровно с availableAt — начала суток UTC, следующих за
// днём lastActiveOn + 60 дней (Р59: точность до суток, подсказка и граница совпадают; ревью плана I7). Нельзя — basis
// "" и availableAt. lastActiveOn — день активности (время внутри дня отбрасывается).
func ClaimBasis(pauseReason string, lastActiveOn, now time.Time) (basis string, availableAt time.Time) {
	switch pauseReason {
	case PauseCaptainBanned, PauseCaptainDeleted, PauseCaptainPermitRevoked:
		return ClaimBasisTeamPaused, time.Time{}
	}
	d := lastActiveOn.UTC()
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	availableAt = day.AddDate(0, 0, int(InactiveAfter/(24*time.Hour))+1)
	if now.Before(availableAt) {
		return "", availableAt
	}
	return ClaimBasisCaptainInactive, availableAt
}
