package domain

// Consent — последняя строка журнала team_captain_consents пары «команда — капитан» (Р43): выбор и версия текста.
type Consent struct {
	Visible     bool
	TextVersion string
}

// CaptainVisible — ник капитана показывается (R6, П7, Р43): капитан совершеннолетний, текущая версия текста задана и
// последняя строка журнала — показ с этой версией («живое согласие»). Несовершеннолетний скрыт всегда; пустая
// текущая версия (конфиг без текста) — скрыты все.
func CaptainVisible(adult bool, last *Consent, current string) bool {
	return adult && current != "" && last != nil && last.Visible && last.TextVersion == current
}

// CaptainVisibilityNeeded — капитана надо спросить о показе ника (captain_visibility_needed): взрослый без выбора по
// текущей версии текста — строк нет или последняя дана по другой версии (R6: «смена версии в конфиге — скрыт, needed»;
// и для выбора «не показывать» — текст поменялся, равные кнопки показываются заново). Несовершеннолетнему вопрос не
// задаётся; текущая версия пуста — false (выбор не записывается).
func CaptainVisibilityNeeded(adult bool, last *Consent, current string) bool {
	return adult && current != "" && (last == nil || last.TextVersion != current)
}
