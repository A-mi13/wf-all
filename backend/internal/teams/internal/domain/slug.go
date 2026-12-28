package domain

import (
	"encoding/binary"
	"iter"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// SlugBase — базовый slug команды (Р18, R8): <slug города>-<Translit(name)>; транслит пуст (название из письменностей
// без таблицы, одни эмодзи) — <slug города>-team-<6 знаков base36 из id>; длиннее SlugMax — обрезка по границе части.
// citySlug — slug города в форме CHECK cities_slug_format. Результат проходит ValidSlug.
func SlugBase(citySlug, name string, teamID uuid.UUID) string {
	t := Translit(name)
	if t == "" {
		t = "team-" + idTail(teamID)
	}
	return cutSlug(citySlug+"-"+t, SlugMax)
}

// SlugFallback — запасной slug, когда кандидаты SlugCandidates исчерпаны (F4 плана 2): <base>-<6 знаков base36 из id>
// (тот же хвост, что у пустого транслита); база обрезается под суффикс.
func SlugFallback(base string, teamID uuid.UUID) string {
	tail := idTail(teamID)
	return cutSlug(base, SlugMax-len(tail)-1) + "-" + tail
}

// idTail — 6 знаков base36 из последних 8 байт id: у UUIDv7 начало — время (команды одной миллисекунды совпали бы),
// хвост — случайные биты.
func idTail(id uuid.UUID) string {
	s := strconv.FormatUint(binary.BigEndian.Uint64(id[8:]), 36)
	if len(s) < 6 {
		s = strings.Repeat("0", 6-len(s)) + s
	}
	return s[len(s)-6:]
}

// SlugCandidates — бесконечная последовательность кандидатов slug по порядку попыток (Р18, R8): base, base-2,
// base-3 … Под каждый суффикс база обрезается (cutSlug), чтобы кандидат влез в SlugMax без «--» и хвостового «-».
// Пустая base — пустая последовательность. Сколько попыток — решает вызывающий.
func SlugCandidates(base string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if base == "" {
			return
		}
		if !yield(cutSlug(base, SlugMax)) {
			return
		}
		for i := 2; ; i++ {
			suffix := "-" + strconv.Itoa(i)
			b := cutSlug(base, SlugMax-len(suffix))
			if b == "" {
				return // суффикс номера длиннее предела — недостижимо на практике
			}
			if !yield(b + suffix) {
				return
			}
		}
	}
}

// cutSlug — slug s (ASCII в форме ValidSlug), обрезанный до limit байт: по границе части (последний дефис до
// предела), если разрез пришёлся внутрь части и граница есть; иначе — жёстко. Хвостовые дефисы снимаются. Та же
// обрезка, что у geo (geo/internal/domain недоступен из teams).
func cutSlug(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	if limit <= 0 {
		return ""
	}
	cut := s[:limit]
	if s[limit] != '-' {
		if i := strings.LastIndexByte(cut, '-'); i > 0 {
			cut = cut[:i]
		}
	}
	return strings.TrimRight(cut, "-")
}

// ValidSlug — формат CHECK teams_slug_format и team_slug_history_slug_format (0032): [a-z0-9] частями через одиночный
// дефис, без дефиса по краям, 1..SlugMax символов.
func ValidSlug(s string) bool {
	if s == "" || len(s) > SlugMax || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && s[i-1] != '-':
		default:
			return false
		}
	}
	return true
}
