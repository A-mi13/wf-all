// Package admin — ручки модуля matches в админке (тег matches контракта admin). Handler встраивается в
// internal/httpapi/admin.Server указателем: тег операции = модуль-реализатор (apitest.TagViolations).
package admin

// Handler — админские ручки matches. Операций в контракте ещё нет: методы и конструктор появятся вместе с ними.
type Handler struct{}
