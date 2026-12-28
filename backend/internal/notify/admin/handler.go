// Package admin — ручки модуля notify в админке (тег notify контракта admin). Handler встраивается в
// internal/httpapi/admin.Server указателем: тег операции = модуль-реализатор (apitest.TagViolations).
package admin

// Handler — админские ручки notify. Операций в контракте ещё нет: методы и конструктор появятся вместе с ними.
type Handler struct{}
