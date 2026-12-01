package domain

import "wf/backend/internal/platform/displayname"

// DisplayNameOK — отображаемое имя сотрудника без управляющих, форматирующих (bidi, ZWSP, мягкий перенос, BOM),
// разделителей строк и невидимых «пустых» символов; невидимые допустимы только внутри эмодзи; хотя бы один видимый
// символ (M-3 финального ревью, волна 2 m1). Правило — platform/displayname.OK (общее с карточкой игрока, план
// players R3), поведение прежнее. Длину и крайние пробелы проверяет вызывающий.
func DisplayNameOK(name string) bool { return displayname.OK(name) }
