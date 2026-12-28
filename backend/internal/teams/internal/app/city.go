package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Сигнальные ошибки смены города (план teams 2, R19); корень переводит их в коды контракта.
var (
	ErrCityChangeNeedsChoices = errors.New("teams: ответов не на все команды игрока в текущем городе")
	ErrChoiceUnavailable      = errors.New("teams: передать команду вице нельзя")
	// ErrUserGone — аккаунта нет или он удалён (сессия ещё жива): как мёртвая сессия (401, правило identity).
	ErrUserGone = errors.New("teams: аккаунта игрока нет")
)

// Ответы по команде при смене города (TeamCaptaincyChoice).
const (
	ChoiceStayRemote     = "stay_remote"
	ChoiceTransferToVice = "transfer_to_vice"
	ChoicePause          = "pause"
)

const (
	fieldCityID           = "city_id"
	fieldCaptaincyChoices = "captaincy_choices"
)

// CityChangeTeam — команда, где игрок капитан в текущем городе (схема CityChangeTeam); Vice nil — вице нет или он в
// периоде удаления (Р48: в составе его не видит никто).
type CityChangeTeam struct {
	TeamID uuid.UUID
	Name   string
	Vice   *CityChangeVice
}

// CityChangeVice — вице команды: Available — может стать капитаном (Р53).
type CityChangeVice struct {
	UserID    uuid.UUID
	Available bool
}

// CityChangePreview — что нужно ответить при смене города (схема CityChangePreview).
type CityChangePreview struct {
	CaptainOf       []CityChangeTeam
	ChoicesRequired bool
}

// CityChoice — ответ по команде: stay_remote | transfer_to_vice | pause.
type CityChoice struct {
	TeamID uuid.UUID
	Choice string
}

// PreviewCityChange — команды, по которым ChangeCity потребует ответ (спека §3.14, R19): неархивные, где игрок капитан
// в текущем городе. Город не виден — FieldError city_id; тот же город — пусто.
func (a *App) PreviewCityChange(ctx context.Context, userID, cityID uuid.UUID, locale string) (CityChangePreview, error) {
	if err := a.targetCity(ctx, cityID, locale); err != nil {
		return CityChangePreview{}, err
	}
	q := teamsdb.New(a.d.DB)
	current, err := playerCity(ctx, q, userID)
	if err != nil {
		return CityChangePreview{}, err
	}
	out := CityChangePreview{CaptainOf: []CityChangeTeam{}}
	if current == nil || *current == cityID {
		return out, nil
	}
	ids, err := captainTeamsIn(ctx, q, userID, *current)
	if err != nil {
		return CityChangePreview{}, err
	}
	for _, teamID := range ids {
		st, err := q.TeamState(ctx, teamID)
		if err != nil {
			return CityChangePreview{}, fmt.Errorf("teams: команда: %w", err)
		}
		tm := CityChangeTeam{TeamID: teamID, Name: st.Name}
		if st.ViceCaptainID != nil {
			vice, err := q.UserFacts(ctx, *st.ViceCaptainID)
			if err != nil {
				return CityChangePreview{}, fmt.Errorf("teams: вице: %w", err)
			}
			if !vice.Hidden {
				ok, err := viceAvailable(ctx, q, st)
				if err != nil {
					return CityChangePreview{}, err
				}
				tm.Vice = &CityChangeVice{UserID: *st.ViceCaptainID, Available: ok}
			}
		}
		out.CaptainOf = append(out.CaptainOf, tm)
	}
	out.ChoicesRequired = len(out.CaptainOf) > 0
	return out, nil
}

// ChangeCity — смена города игроком с ответами по командам (спека §3.14, Р36, Р41, R19). До транзакции: город виден
// (иначе FieldError city_id). Одна db.InTx, всё или ничего: замки команд CityChangeTeams по возрастанию id → город
// игрока и его команды в нём перечитаны под замками → тот же город — ответы не нужны; иначе проверка всех ответов, затем
// записи (applyCityChoices) → identity ChangeCityInTx (users — после teams, §3.16). Передачу awaiting_permit к игроку и
// её заявку смена города не трогает (Р42), но замок её команды держит: ClearHandoverInTx (отмена, уход, роспуск) идёт
// под тем же замком и видит либо прежний город до отзыва заявок, либо уже новый.
func (a *App) ChangeCity(ctx context.Context, userID, cityID uuid.UUID, choices []CityChoice) error {
	if err := a.targetCity(ctx, cityID, ""); err != nil {
		return err
	}
	now := a.d.Clock.Now()
	return db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		ids, err := q.CityChangeTeams(ctx, userID)
		if err != nil {
			return fmt.Errorf("teams: команды смены города: %w", err)
		}
		a.hook(func(h *hooks) func() { return h.beforeCityLocks })
		locked := make(map[uuid.UUID]teamsdb.TeamStateRow, len(ids))
		for _, teamID := range ids {
			if locked[teamID], err = lockState(ctx, q, teamID); err != nil {
				return err
			}
		}
		current, err := playerCity(ctx, q, userID)
		if err != nil {
			return err
		}
		if current != nil && *current != cityID {
			mine, err := captainTeamsIn(ctx, q, userID, *current)
			if err != nil {
				return err
			}
			if err := a.applyCityChoices(ctx, tx, q, mine, locked, choices, now); err != nil {
				return err
			}
		}
		err = a.d.Identity.ChangeCityInTx(ctx, tx, userID, cityID)
		switch {
		case errors.Is(err, intx.ErrCityNotFound):
			return &domain.FieldError{Field: fieldCityID, Rule: domain.RuleEnum}
		case errors.Is(err, intx.ErrUserNotFound), errors.Is(err, intx.ErrUserDeleted):
			return ErrUserGone
		case err != nil:
			return fmt.Errorf("teams: смена города: %w", err)
		}
		return nil
	})
}

// applyCityChoices — ответы по командам mine (игрок капитан в текущем городе, прочитано под замками locked): сначала
// проверка всех, затем записи в порядке id. Команда без ответа или без замка (капитаном стал между чтением набора и
// замками; ревью плана m9) — ErrCityChangeNeedsChoices; лишний или повторный team_id — FieldError captaincy_choices;
// transfer_to_vice без вице, который может стать капитаном, — ErrChoiceUnavailable.
func (a *App) applyCityChoices(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, mine []uuid.UUID,
	locked map[uuid.UUID]teamsdb.TeamStateRow, choices []CityChoice, now time.Time,
) error {
	byTeam := make(map[uuid.UUID]string, len(choices))
	for _, c := range choices {
		byTeam[c.TeamID] = c.Choice
	}
	for _, teamID := range mine {
		_, answered := byTeam[teamID]
		if _, held := locked[teamID]; !answered || !held {
			return ErrCityChangeNeedsChoices
		}
	}
	// ответ есть на каждую из mine: лишних и повторов нет, только если ответов ровно столько же
	if len(choices) != len(mine) {
		return &domain.FieldError{Field: fieldCaptaincyChoices, Rule: domain.RuleConflict}
	}
	for _, teamID := range mine {
		switch byTeam[teamID] {
		case ChoiceStayRemote, ChoicePause:
		case ChoiceTransferToVice:
			ok, err := viceAvailable(ctx, q, locked[teamID])
			if err != nil {
				return err
			}
			if !ok {
				return ErrChoiceUnavailable
			}
		default:
			return &domain.FieldError{Field: fieldCaptaincyChoices, Rule: domain.RuleEnum}
		}
	}
	for _, teamID := range mine {
		st := locked[teamID]
		switch byTeam[teamID] {
		case ChoiceTransferToVice:
			if err := a.handToVice(ctx, tx, q, st, now); err != nil {
				return err
			}
		case ChoicePause:
			if err := q.SetAway(ctx, teamsdb.SetAwayParams{Now: now, ID: teamID}); err != nil {
				return fmt.Errorf("teams: пауза при смене города: %w", err)
			}
			if _, err := recomputeLocked(ctx, tx, q, st, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// handToVice — капитаном становится вице команды st без записи передачи и выбора о нике (Р43): открытые передачи
// команды — cancelled, затем completeTransferLocked. 23505 (вице между проверкой и записью стал капитаном другой команды
// города) — ErrChoiceUnavailable.
func (a *App) handToVice(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	now time.Time,
) error {
	if err := cancelTransfersOfTeam(ctx, tx, q, st, now); err != nil {
		return err
	}
	a.hook(func(h *hooks) func() { return h.beforeComplete })
	err := completeTransferLocked(ctx, tx, q, st, teamsdb.CaptaincyTransfer{TeamID: st.ID, FromUserID: st.CaptainID,
		ToUserID: *st.ViceCaptainID}, now, ViaCityChange)
	if errors.Is(err, errCaptainElsewhere) {
		return ErrChoiceUnavailable
	}
	return err
}

// viceAvailable — вице команды st есть и может стать её капитаном (candidacy без причин, Р53).
func viceAvailable(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow) (bool, error) {
	if st.ViceCaptainID == nil {
		return false, nil
	}
	reasons, err := candidacy(ctx, q, st, *st.ViceCaptainID)
	return err == nil && len(reasons) == 0, err
}

// targetCity — новый город виден (страна включена), иначе FieldError city_id: свой код identity.city_not_found операции
// teams не отдают.
func (a *App) targetCity(ctx context.Context, cityID uuid.UUID, locale string) error {
	_, err := a.d.Geo.City(ctx, cityID, locale)
	if errors.Is(err, geo.ErrCityNotFound) {
		return &domain.FieldError{Field: fieldCityID, Rule: domain.RuleEnum}
	}
	if err != nil {
		return fmt.Errorf("teams: город %s: %w", cityID, err)
	}
	return nil
}

// playerCity — текущий город игрока (nil — города нет); аккаунта нет — ErrUserGone.
func playerCity(ctx context.Context, q *teamsdb.Queries, userID uuid.UUID) (*uuid.UUID, error) {
	u, err := q.UserFacts(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserGone
	}
	if err != nil {
		return nil, fmt.Errorf("teams: город игрока: %w", err)
	}
	return u.CityID, nil
}

// captainTeamsIn — неархивные команды города, где игрок капитан, по id.
func captainTeamsIn(ctx context.Context, q *teamsdb.Queries, userID, cityID uuid.UUID) ([]uuid.UUID, error) {
	ids, err := q.CaptainTeamsInCity(ctx, teamsdb.CaptainTeamsInCityParams{UserID: userID, CityID: cityID})
	if err != nil {
		return nil, fmt.Errorf("teams: команды капитана в городе: %w", err)
	}
	return ids, nil
}
