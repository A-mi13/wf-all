// Package rekey — сборщик команды api teams rekey (спека teams §11.1a, план teams 1, R18): перешифровка кодов ссылок
// team_invite_links текущим ключом кольца API_TEAMS_INVITE_KEYS под ролью api. Пакет под teams/, а не в корне модуля:
// корень ему не нужен, а сценарии — internal. Код ссылки и его hash в журнал не попадают — только team_id и key_id.
package rekey

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/platform/keys"
	"wf/backend/internal/teams/internal/app"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// batch — строк за один запрос пачки.
const batch = 100

// Deps — пул роли api, кольцо кодов ссылок (текущий ключ первым), журнал (nil — без журнала).
type Deps struct {
	Pool *pgxpool.Pool
	Ring *keys.Ring
	Log  *slog.Logger
}

// Report — итог: Scanned — строк под ключом не текущим; Resealed — перешифровано; Skipped — строку перевыпустили, пока
// шла перешифровка (новый код не затирается, ревью плана I7); Failed — не открывается кольцом (ключ ушёл или
// шифротекст битый). Старый ключ можно убирать из окружения, когда повтор даёт Scanned 0.
type Report struct{ Scanned, Resealed, Skipped, Failed int }

// Run — один проход по строкам с key_id ≠ текущего, пачками по team_id: Open старым ключом → Seal текущим → условный
// UPDATE (hash и ключ те же, что прочитаны; 0 строк — Skipped). dryRun — только счёт и пробное открытие, без записи
// (Resealed 0). Ошибка ключа строки — Failed и запись журнала (team_id, key_id), остальные строки идут дальше.
func Run(ctx context.Context, d Deps, dryRun bool) (Report, error) {
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	q := teamsdb.New(d.Pool)
	current := d.Ring.CurrentID()
	var rep Report
	after := uuid.Nil
	for {
		rows, err := q.StaleLinks(ctx, teamsdb.StaleLinksParams{CurrentKey: current, AfterTeam: after, RowLimit: batch})
		if err != nil {
			return rep, fmt.Errorf("teams/rekey: строки ссылок: %w", err)
		}
		for _, r := range rows {
			rep.Scanned++
			code, err := d.Ring.Open(r.CodeEnc, r.KeyID, app.LinkAAD(r.TeamID))
			if err != nil {
				rep.Failed++
				log.WarnContext(ctx, "teams: код ссылки не открывается кольцом", "team_id", r.TeamID.String(),
					"key_id", r.KeyID, "error", err.Error())
				continue
			}
			if dryRun {
				continue
			}
			enc, keyID, err := d.Ring.Seal(code, app.LinkAAD(r.TeamID))
			if err != nil {
				return rep, fmt.Errorf("teams/rekey: шифрование: %w", err)
			}
			n, err := q.ResealLink(ctx, teamsdb.ResealLinkParams{CodeEnc: enc, KeyID: keyID, TeamID: r.TeamID,
				OldHash: r.CodeHash, OldKey: r.KeyID})
			if err != nil {
				return rep, fmt.Errorf("teams/rekey: перешифровка %s: %w", r.TeamID, err)
			}
			if n == 0 {
				rep.Skipped++
				continue
			}
			rep.Resealed++
		}
		if len(rows) < batch {
			return rep, nil
		}
		after = rows[len(rows)-1].TeamID
	}
}
