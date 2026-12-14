package public_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public"
	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/httpx"
)

// opRequest — запрос операции, годный по схеме контракта (валидатор стоит до хендлера).
type opRequest struct{ method, path, body string }

// opsBase — строка запроса на каждую операцию публичного контракта: операция без строки — падение
// TestNoStubOperations (новая операция не проходит мимо стража).
var opsBase = map[string]opRequest{
	"listCities":       {http.MethodGet, "/v1/cities?limit=1", ""},
	"findNearestCity":  {http.MethodGet, "/v1/cities/nearest?lat=45.0344&lon=41.9642", ""},
	"getCityBySlug":    {http.MethodGet, "/v1/cities/by-slug/stavropol", ""},
	"getCity":          {http.MethodGet, "/v1/cities/3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47", ""},
	"getAppMinVersion": {http.MethodGet, "/v1/app/min-version?platform=ios", ""},
	// identity — вход и регистрация, аккаунт, сессии (план I-1, Task 2)
	"checkNickname": {http.MethodGet, "/v1/nicknames/availability?nickname=kosta_10", ""},
	"startSignup": {http.MethodPost, "/v1/auth/signup", `{"email":"kosta.f@example.com","password":"Жёлтая карточка на 90-й",` +
		`"nickname":"kosta_10","birth_date":"1998-04-17","city_id":"3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47",` +
		`"accepted_documents":[{"document":"terms","version":"2026-11-01"},{"document":"privacy","version":"2026-11-01"}],` +
		`"locale":"ru","device":` + deviceJSON + `}`},
	"confirmSignup":      {http.MethodPost, "/v1/auth/signup/confirm", `{"code_id":"0193a1c3-1f2e-7d31-a4b5-6c7d8e9f0a12","code":"492817","device":` + deviceJSON + `}`},
	"resendAuthCode":     {http.MethodPost, "/v1/auth/codes/0193a1c3-1f2e-7d31-a4b5-6c7d8e9f0a12/resend", ""},
	"login":              {http.MethodPost, "/v1/auth/login", `{"email":"kosta.f@example.com","password":"Жёлтая карточка на 90-й","device":` + deviceJSON + `}`},
	"completeMfa":        {http.MethodPost, "/v1/auth/mfa", `{"mfa_token":"Qm9vdHN0cmFwLW1mYS10b2tlbi0yNTYtYml0cy1iYXNlNjR1","code":"492817"}`},
	"startPasswordReset": {http.MethodPost, "/v1/auth/password-reset", `{"email":"kosta.f@example.com"}`},
	"confirmPasswordReset": {http.MethodPost, "/v1/auth/password-reset/confirm", `{"code_id":"0193a1c3-1f2e-7d31-a4b5-6c7d8e9f0a12",` +
		`"code":"492817","new_password":"Свисток на 46-й минуте","mfa":{"recovery_code":"k7m2q-x6p4t"}}`},
	"refreshSession":        {http.MethodPost, "/v1/auth/refresh", `{"refresh_token":"Yx3kQp1bZt7Lm2Vb4Np8Rt1Zw6Yc0Hs5Ae9Df3Gh7Jk","install_id":"6F9619FF-8B86-4D01-B42D-00CF4FC964FF"}`},
	"cancelDeletion":        {http.MethodPost, "/v1/auth/deletion/cancel", `{"restore_token":"UmVzdG9yZS10b2tlbi0yNTYtYml0cy1iYXNlNjR1cmwtYWJj"}`},
	"getLegalDocuments":     {http.MethodGet, "/v1/legal/documents", ""},
	"createDeviceChallenge": {http.MethodPost, "/v1/devices/challenges", ""},
	"logout":                {http.MethodPost, "/v1/auth/logout", ""},
	"getMe":                 {http.MethodGet, "/v1/me", ""},
	"updateMe":              {http.MethodPatch, "/v1/me", `{"locale":"en"}`},
	"changeNickname":        {http.MethodPatch, "/v1/me/nickname", `{"nickname":"kosta_11"}`},
	"listMySessions":        {http.MethodGet, "/v1/me/sessions", ""},
	"revokeMySession":       {http.MethodDelete, "/v1/me/sessions/0193a1c2-7b3e-7c21-9d5e-3e8f1a2b4c70", ""},
	"revokeOtherSessions":   {http.MethodPost, "/v1/me/sessions/revoke-others", ""},
	"changePassword":        {http.MethodPost, "/v1/me/password", `{"new_password":"Свисток на 46-й минуте"}`},
	"startEmailChange":      {http.MethodPost, "/v1/me/email-change", `{"new_email":"kosta.new@example.com"}`},
	"confirmEmailChange":    {http.MethodPost, "/v1/me/email-change/confirm", `{"code_id":"0193a1c3-1f2e-7d31-a4b5-6c7d8e9f0a12","code":"492817"}`},
	"acceptDocuments":       {http.MethodPost, "/v1/me/documents", `{"accepted_documents":[{"document":"terms","version":"2026-11-01"}]}`},
	"deleteAccount":         {http.MethodPost, "/v1/me/delete", `{"confirm_nickname":"kosta_10"}`},
	// identity — 2FA, ключи доступа, соцвходы, способы входа, свежий вход (план I-1, Task 3)
	"getAuthMethods":           {http.MethodGet, "/v1/auth/methods", ""},
	"startMfaPasskey":          {http.MethodPost, "/v1/auth/mfa/passkey-options", `{"mfa_token":"Qm9vdHN0cmFwLW1mYS10b2tlbi0yNTYtYml0cy1iYXNlNjR1"}`},
	"createSocialNonce":        {http.MethodPost, "/v1/auth/social/nonces", `{"provider":"apple"}`},
	"socialLogin":              {http.MethodPost, "/v1/auth/social", `{"provider":"apple","nonce_id":"0193a1c6-4c5d-7a61-97e8-9f0a1b2c3d45",` + `"id_token":"` + providerJWT + `","apple":{"authorization_code":"c1a2b3d4e5f6.0.ab12.example-authorization-code"},"device":` + deviceJSON + `}`},
	"completeSocialSignup":     {http.MethodPost, "/v1/auth/social/signup", `{"signup_token":"signup-token-from-social-login",` + `"city_id":"3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47","birth_date":"1998-04-17","nickname":"kosta_10",` + `"accepted_documents":[{"document":"terms","version":"2026-11-01"}],"device":` + deviceJSON + `}`},
	"startPasskeyLogin":        {http.MethodPost, "/v1/auth/passkey/options", ""},
	"passkeyLogin":             {http.MethodPost, "/v1/auth/passkey", `{"challenge_id":"0193a1c5-3b4c-7f51-86d7-8e9f0a1b2c34","credential":` + credentialJSON + `,"device":` + deviceJSON + `}`},
	"reauthenticate":           {http.MethodPost, "/v1/me/reauth", `{"totp_code":"492817"}`},
	"startReauthPasskey":       {http.MethodPost, "/v1/me/reauth/passkey-options", ""},
	"listMyAuthMethods":        {http.MethodGet, "/v1/me/auth-methods", ""},
	"linkIdentity":             {http.MethodPost, "/v1/me/identities", `{"provider":"google","nonce_id":"0193a1c6-4c5d-7a61-97e8-9f0a1b2c3d45","id_token":"` + providerJWT + `"}`},
	"unlinkIdentity":           {http.MethodDelete, "/v1/me/identities/0193a1c7-5d6e-7b71-a8f9-0a1b2c3d4e56", ""},
	"getMyMfa":                 {http.MethodGet, "/v1/me/mfa", ""},
	"setupTotp":                {http.MethodPost, "/v1/me/mfa/totp/setup", ""},
	"confirmTotp":              {http.MethodPost, "/v1/me/mfa/totp/confirm", `{"code":"492817"}`},
	"disableTotp":              {http.MethodDelete, "/v1/me/mfa/totp", ""},
	"regenerateRecoveryCodes":  {http.MethodPost, "/v1/me/mfa/recovery-codes", ""},
	"startPasskeyRegistration": {http.MethodPost, "/v1/me/passkeys/registration-options", ""},
	"registerPasskey":          {http.MethodPost, "/v1/me/passkeys", `{"challenge_id":"0193a1c5-3b4c-7f51-86d7-8e9f0a1b2c34","credential":` + credentialJSON + `,"name":"iPhone"}`},
	"renamePasskey":            {http.MethodPatch, "/v1/me/passkeys/0193a1c8-6e7f-7c81-b90a-1b2c3d4e5f67", `{"name":"Рабочий ноутбук"}`},
	"deletePasskey":            {http.MethodDelete, "/v1/me/passkeys/0193a1c8-6e7f-7c81-b90a-1b2c3d4e5f67", ""},
	"cancelMyMfaReset":         {http.MethodDelete, "/v1/me/mfa-reset", ""},
	// identity — капитанство (план I-1, Task 4)
	"getMyCaptaincy":             {http.MethodGet, "/v1/me/captaincy", ""},
	"listMyCaptainApplications":  {http.MethodGet, "/v1/me/captain-applications?limit=20", ""},
	"submitCaptainApplication":   {http.MethodPost, "/v1/captain-applications", `{"proposed_format":"6×6 по средам","contact_link":"https://t.me/kosta_10","phone":"+79181234567"}`},
	"withdrawCaptainApplication": {http.MethodPost, "/v1/captain-applications/0193a1c9-7f80-7d91-8a1b-2c3d4e5f6a78/withdraw", ""},
	// players — свой профиль, видимость, карточки (план players)
	"getMyPlayerProfile":    {http.MethodGet, "/v1/me/player-profile", ""},
	"updateMyPlayerProfile": {http.MethodPatch, "/v1/me/player-profile", `{"primary_position":"MID","motto":null}`},
	"setMyPlayerVisibility": {http.MethodPut, "/v1/me/player-profile/visibility", `{"public":true,"consent_version":"2026-12-01","public_fields":["display_name","age"]}`},
	"getPlayerCard":         {http.MethodGet, "/v1/players/0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90", ""},
	"getPublicPlayerCard":   {http.MethodGet, "/v1/public/players/kosta_10", ""},
	// pitches — поля города, своё поле, предложения, фото (план pitches, Task 7; сервис — nostubPitches)
	"listCityPitches":           {http.MethodGet, "/v1/cities/3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47/pitches?limit=100&format=5x5&kind=outdoor", ``},
	"findNearbyPitches":         {http.MethodGet, "/v1/pitches/nearby?city_id=3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47&lat=45.04484&lon=41.96834", ``},
	"getPitch":                  {http.MethodGet, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91", ``},
	"createPitch":               {http.MethodPost, "/v1/pitches", `{"name":"Школа №25, коробка","address":"ул. Ленина, 25","location":{"lat":45.04484,"lon":41.96834},"city_id":"3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47","surface":"artificial","kind":"outdoor","formats":["5x5","6x6"]}`},
	"updateMyPendingPitch":      {http.MethodPatch, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91", `{"note":null,"has_lighting":true}`},
	"listMyPitches":             {http.MethodGet, "/v1/me/pitches?limit=20", ``},
	"proposePitchEdit":          {http.MethodPost, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91/edit-proposals", `{"changes":{"note":"Вход со стороны парка"}}`},
	"listMyPitchEditProposals":  {http.MethodGet, "/v1/me/pitch-edit-proposals", ``},
	"withdrawPitchEditProposal": {http.MethodPost, "/v1/pitch-edit-proposals/0193b2d5-7b2f-7d40-8c3e-5f6a7b8c9d02/withdraw", ``},
	"startPitchPhotoUpload":     {http.MethodPost, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91/photos/uploads", `{"content_type":"image/jpeg","bytes":2457600}`},
	"attachPitchPhoto":          {http.MethodPost, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91/photos", `{"upload_id":"019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42"}`},
	"deletePitchPhoto":          {http.MethodDelete, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91/photos/019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42", ``},
	"reportPitchPhoto":          {http.MethodPost, "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91/photos/019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42/reports", `{"reason_code":"people","comment":"На фото мой ребёнок"}`},
	// teams — команды, состав, обращения (часть 1) и капитанство (часть 2) — план teams 1, Task 2; тела — примеры контракта
	"createTeam":                 {http.MethodPost, "/v1/teams", `{"name":"Быки","primary_format":"6x6","roster_limit":14,"min_age":18,"description":"Играем по средам на «Динамо»","colors":{"primary":"red","secondary":"white"},"captain_visibility":{"visible":true,"text_version":"2026-12-09"}}`},
	"getTeam":                    {http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10", ``},
	"getTeamBySlug":              {http.MethodGet, "/v1/teams/by-slug/stavropol-byki", ``},
	"getTeamCaptainConsent":      {http.MethodGet, "/v1/teams/captain-consent", ``},
	"updateTeam":                 {http.MethodPut, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10", `{"version":3,"primary_format":"6x6","roster_limit":14,"min_age":18,"max_age":null,"description":null,"colors":null}`},
	"renameTeam":                 {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/rename", `{"name":"Быки-2","version":3}`},
	"disbandTeam":                {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/disband", `{"version":3,"confirm_name":"Быки"}`},
	"listCityTeams":              {http.MethodGet, "/v1/cities/3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47/teams?format=6x6&fits_my_age=true&recruiting=true&limit=20", ``},
	"listMyTeams":                {http.MethodGet, "/v1/me/teams", ``},
	"listMyTeamHistory":          {http.MethodGet, "/v1/me/team-history?limit=20", ``},
	"getTeamMembers":             {http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/members", ``},
	"setTeamCaptainVisibility":   {http.MethodPut, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/captain-visibility", `{"visible":true,"text_version":"2026-12-09"}`},
	"updateTeamMember":           {http.MethodPut, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/members/0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90", `{"position":"MID","shirt_number":10}`},
	"removeTeamMember":           {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/members/0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90/remove", `{"reason_code":"inactive"}`},
	"leaveTeam":                  {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/leave", ``},
	"setTeamViceCaptain":         {http.MethodPut, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/vice-captain", `{"user_id":"0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90","version":3}`},
	"issueTeamInviteLink":        {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/invite-link", `{"mode":"request"}`},
	"getTeamInviteLink":          {http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/invite-link", ``},
	"revokeTeamInviteLink":       {http.MethodDelete, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/invite-link", ``},
	"previewTeamInvite":          {http.MethodGet, "/v1/team-invites/preview", ``},
	"joinTeamByInvite":           {http.MethodPost, "/v1/team-invites/join", `{"code":"Qm9vdHN0cmFwLWNvZGUtMQ","message":"Играл в защите за «Факел»"}`},
	"inviteToTeam":               {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/invitations", `{"nickname":"kosta_10"}`},
	"listTeamInvitations":        {http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/invitations?status=pending&limit=20", ``},
	"cancelTeamInvitation":       {http.MethodPost, "/v1/team-invitations/0193c3e6-8c3f-7e52-ad4f-6a7b8c9d0e21/cancel", ``},
	"listMyTeamInvitations":      {http.MethodGet, "/v1/me/team-invitations?status=pending", ``},
	"acceptTeamInvitation":       {http.MethodPost, "/v1/team-invitations/0193c3e6-8c3f-7e52-ad4f-6a7b8c9d0e21/accept", ``},
	"declineTeamInvitation":      {http.MethodPost, "/v1/team-invitations/0193c3e6-8c3f-7e52-ad4f-6a7b8c9d0e21/decline", ``},
	"requestToJoinTeam":          {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/join-requests", `{"message":"Свободен по средам"}`},
	"listTeamJoinRequests":       {http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/join-requests?status=pending", ``},
	"acceptTeamJoinRequest":      {http.MethodPost, "/v1/team-join-requests/0193c3e7-9d40-7f63-be50-7b8c9d0e1f32/accept", ``},
	"declineTeamJoinRequest":     {http.MethodPost, "/v1/team-join-requests/0193c3e7-9d40-7f63-be50-7b8c9d0e1f32/decline", `{"reason_code":"roster_full"}`},
	"listMyTeamJoinRequests":     {http.MethodGet, "/v1/me/team-join-requests", ``},
	"withdrawTeamJoinRequest":    {http.MethodPost, "/v1/team-join-requests/0193c3e7-9d40-7f63-be50-7b8c9d0e1f32/withdraw", ``},
	"startCaptaincyTransfer":     {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/captaincy-transfers", `{"to_user_id":"0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90"}`},
	"cancelCaptaincyTransfer":    {http.MethodPost, "/v1/captaincy-transfers/0193c3e8-ae51-7074-8f61-8c9d0e1f2a43/cancel", ``},
	"acceptCaptaincyTransfer":    {http.MethodPost, "/v1/captaincy-transfers/0193c3e8-ae51-7074-8f61-8c9d0e1f2a43/accept", `{"captain_visibility":{"visible":false,"text_version":"2026-12-09"}}`},
	"declineCaptaincyTransfer":   {http.MethodPost, "/v1/captaincy-transfers/0193c3e8-ae51-7074-8f61-8c9d0e1f2a43/decline", ``},
	"getTeamCaptaincy":           {http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/captaincy", ``},
	"claimTeamCaptaincy":         {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/captaincy-claims", `{"reason_code":"captain_unreachable"}`},
	"withdrawTeamCaptaincyClaim": {http.MethodPost, "/v1/team-captaincy-claims/0193c3e9-bf62-7185-9072-9d0e1f2a3b54/withdraw", ``},
	"resumeTeam":                 {http.MethodPost, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10/resume", ``},
	"previewCityChange":          {http.MethodGet, "/v1/me/city-change-preview?city_id=7a1d4c2e-3b5f-4e6a-9c8d-1f2e3a4b5c6d", ``},
	"changeMyCity":               {http.MethodPatch, "/v1/me/city", `{"city_id":"7a1d4c2e-3b5f-4e6a-9c8d-1f2e3a4b5c6d","captaincy_choices":[{"team_id":"0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10","choice":"pause"}]}`},
}

// opsHeaders — заголовки запроса сверх общих (пары имя, значение): код ссылки превью — только заголовком (Р56), без него
// валидатор отвечает 400 до хендлера.
var opsHeaders = map[string][]string{
	"previewTeamInvite": {"X-WF-Invite-Code", "Qm9vdHN0cmFwLWNvZGUtMQ"},
}

// providerJWT — выдуманный id_token провайдера (форма JWT, подпись — слово signature).
const providerJWT = "eyJhbGciOiJFZERTQSIsImtpZCI6Ikh4M2s5UXBMIn0.eyJzdWIiOiIwMTkzMmYxYy03YTNlIn0.c2lnbmF0dXJl"

// credentialJSON — ответ платформенного API WebAuthn (сервер разбирает его сам; схема — свободный объект).
const credentialJSON = `{"id":"KbDl1lrv0Ue6hXXH3Z2E1g","rawId":"KbDl1lrv0Ue6hXXH3Z2E1g","type":"public-key",` +
	`"response":{"clientDataJSON":"eyJ0eXBlIjoid2ViYXV0aG4uZ2V0In0","signature":"MEUCIQDgYk0"}}`

// deviceJSON — годное по схеме DeviceInfo устройство мобильного клиента.
const deviceJSON = `{"platform":"ios","install_id":"6F9619FF-8B86-4D01-B42D-00CF4FC964FF","model":"iPhone15,2",` +
	`"os_version":"18.1","app_version":"1.4.0"}`

// pendingOps — операции контракта, которые собранный сервер ещё не исполняет: отвечают 501 http.not_implemented
// (контракт identity заморожен до кода, этапы спеки выкатываются по очереди — план I-1, R1, R2). Реализовали
// операцию — убрать её отсюда (TestNoStubOperations падает «убрать из pendingOps»). Части — по файлам-владельцам
// областей pending_<область>_test.go (план I-2, Task 8, R5): параллельные задачи правят только свой файл. После плана
// I-4 (Task 12, R1) непуст только pendingI3: pendingOps = pendingI3 ровно (TestCoreOpsNotStub). Список,
// pendingOpsAtFreeze и TestPendingOpsExpire удаляет последняя задача плана I-3.
var pendingOps = slices.Concat(pendingSignup, pendingLogin, pendingSessions, pendingPassword, pendingAccount,
	pendingDeletion, pendingMfa, pendingMfaReset, pendingI3)

// pendingOpsAtFreezeSHA256 — SHA-256 pendingOpsAtFreeze (TestPendingOpsExpire).
const pendingOpsAtFreezeSHA256 = "e7325137ad6accfe367f7e23094a8c5eab0080f12a0c2bfbcfb8bda1cbd1251e"

// pendingOpsAtFreeze — замороженное множество (R2, R17): после заморозки контракта identity (Task 5 плана I-1) не
// меняется — его SHA-256 сверяется с константой; уменьшается только pendingOps, его подмножество, поэтому операция
// другого модуля или новая операция без хендлера в список не прячется.
var pendingOpsAtFreeze = []string{
	// по алфавиту (TestPendingOpsExpire)
	"acceptDocuments", "cancelDeletion", "cancelMyMfaReset", "changeNickname", "changePassword", "checkNickname",
	"completeMfa", "completeSocialSignup", "confirmEmailChange", "confirmPasswordReset", "confirmSignup",
	"confirmTotp", "createDeviceChallenge", "createSocialNonce", "deleteAccount", "deletePasskey", "disableTotp",
	"getAuthMethods", "getLegalDocuments", "getMe", "getMyCaptaincy", "getMyMfa", "linkIdentity",
	"listMyAuthMethods", "listMyCaptainApplications", "listMySessions", "login", "logout", "passkeyLogin",
	"reauthenticate", "refreshSession", "regenerateRecoveryCodes", "registerPasskey", "renamePasskey",
	"resendAuthCode", "revokeMySession", "revokeOtherSessions", "setupTotp", "socialLogin", "startEmailChange",
	"startMfaPasskey", "startPasskeyLogin", "startPasskeyRegistration", "startPasswordReset", "startReauthPasskey",
	"startSignup", "submitCaptainApplication", "unlinkIdentity", "updateMe", "withdrawCaptainApplication",
}

// Страж «без заглушек» (план I-1, R2): собранный public.Server (подделки geo, версий и сессий) на каждой операции
// контракта: операция из pendingOps, pendingTeams1 или pendingTeams2 (план teams 1, R1) — ровно 501 http.not_implemented в формате Problem через весь конвейер; вне
// списка — не 501 и не 401 (запрос дошёл до хендлера). Операции с замком идут с access-токеном живой подделанной
// сессии, мутации — с новым Idempotency-Key.
func TestNoStubOperations(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	sessions := withFakeSession(t, &o)
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	// порядок детерминирован: обход map случаен, а настоящий logout гасит общую сессию подделки в базе — после него
	// операции со свежим входом честно отвечали бы 401; logout — последним
	var ops []*openapi3.Operation
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			ops = append(ops, op)
		}
	}
	slices.SortFunc(ops, func(a, b *openapi3.Operation) int {
		if (opID(a) == "logout") != (opID(b) == "logout") {
			if opID(a) == "logout" {
				return 1
			}
			return -1
		}
		return strings.Compare(opID(a), opID(b))
	})
	// временные списки заглушек: identity I-3 и teams — часть 1 до Task 9, часть 2 до плана teams-2 (план teams 1, R1)
	pending := slices.Concat(pendingOps, pendingTeams1, pendingTeams2)
	n := 0
	{
		for _, op := range ops {
			id := opID(op)
			req, ok := opsBase[id]
			if !ok {
				t.Errorf("%s: нет строки запроса (opsBase)", id)
				continue
			}
			n++
			r := httptest.NewRequestWithContext(context.Background(), req.method, req.path, strings.NewReader(req.body))
			if req.body != "" {
				r.Header.Set("Content-Type", "application/json")
			}
			if needsBearer(op) {
				r.Header.Set("Authorization", "Bearer "+sessions.token)
			}
			if req.method != http.MethodGet {
				r.Header.Set("Idempotency-Key", uuid.NewString())
			}
			hdr := opsHeaders[id]
			for i := 0; i+1 < len(hdr); i += 2 {
				r.Header.Set(hdr[i], hdr[i+1])
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			body := rec.Body.String()
			stub := rec.Code == http.StatusNotImplemented || strings.Contains(body, `"code":"`+httpx.CodeNotImplemented+`"`)
			switch {
			case slices.Contains(pending, id):
				if rec.Code != http.StatusNotImplemented || !strings.Contains(body, `"code":"`+httpx.CodeNotImplemented+`"`) ||
					!strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
					t.Errorf("%s: в pendingOps, pendingTeams1 или pendingTeams2, а ответ %d %s — реализована? убрать из списка", id, rec.Code, body)
				}
			case stub:
				t.Errorf("%s: заглушка вне pendingOps, pendingTeams1 и pendingTeams2 — %d %s", id, rec.Code, body)
			// 401 хендлера (identity.refresh_invalid, отозванная сессия под замком) — честный ответ; не дошёл — 401 края:
			// WWW-Authenticate ставят только auth.Middleware и валидатор, хендлеры — нет
			case rec.Code == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != "":
				t.Errorf("%s: не дошёл до хендлера — %d %s", id, rec.Code, body)
			}
		}
	}
	if n != len(opsBase) {
		t.Errorf("проверено %d операций, строк opsBase %d — лишние строки без операции", n, len(opsBase))
	}
}

// Срок временного списка (R2): (а) каждое имя pendingOps есть в контракте; (б) у операции тег identity;
// (в) список ⊆ pendingOpsAtFreeze; (г) pendingOpsAtFreeze по алфавиту и его SHA-256 = константа (R17). Пока списки
// пусты, проверка не вакуумна за счёт пробы на подставных списках.
func TestPendingOpsExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range pendingViolations(spec, pendingOps, pendingOpsAtFreeze) {
		t.Error(v)
	}
	// хэш замороженного множества (R17): вернуть операцию после отката реализации или дописать новую нельзя без
	// правки константы — то есть без контроллера плана; уменьшение pendingOps хэш не трогает
	if !slices.IsSorted(pendingOpsAtFreeze) {
		t.Error("pendingOpsAtFreeze: не по алфавиту")
	}
	if got := frozenSHA256(pendingOpsAtFreeze); got != pendingOpsAtFreezeSHA256 {
		t.Errorf("pendingOpsAtFreeze изменён (SHA-256 %s): замороженное множество правится только через контроллера плана "+
			"identity вместе с pendingOpsAtFreezeSHA256 (план I-1, R2, R17)", got)
	}
	for _, id := range pendingOpsAtFreeze {
		if !slices.Contains(opsIDs(spec), id) {
			t.Errorf("pendingOpsAtFreeze: %s — нет в контракте", id)
		}
	}
	// проба: операции нет в контракте, чужой тег, вне замороженного множества — каждое ловится
	got := pendingViolations(spec, []string{"getNothing", "listCities"}, []string{"listCities"})
	want := []string{
		"pendingOps: getNothing — нет в pendingOpsAtFreeze",
		"pendingOps: getNothing — нет в контракте",
		"pendingOps: listCities — тег [geo], а заглушки бывают только у identity",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// Срок временных списков teams (план teams 1, R1): (а) каждое имя pendingTeams1 и pendingTeams2 есть в контракте; (б) у
// операции тег teams; (в) список ⊆ своего замороженного множества; (г) списки не пересекаются; (д) замороженные
// множества по алфавиту, их SHA-256 = константы, их имена есть в контракте. Проба на подставных списках ловит каждое
// нарушение — страж не вакуумен и после опустошения списков.
func TestPendingTeamsExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	lists := []teamsPending{
		{"pendingTeams1", pendingTeams1, pendingTeams1AtFreeze},
		{"pendingTeams2", pendingTeams2, pendingTeams2AtFreeze},
	}
	for _, v := range teamsPendingViolations(spec, lists...) {
		t.Error(v)
	}
	for _, c := range []struct {
		name, sha string
		frozen    []string
	}{
		{"pendingTeams1AtFreeze", pendingTeams1AtFreezeSHA256, pendingTeams1AtFreeze},
		{"pendingTeams2AtFreeze", pendingTeams2AtFreezeSHA256, pendingTeams2AtFreeze},
	} {
		if !slices.IsSorted(c.frozen) {
			t.Errorf("%s: не по алфавиту", c.name)
		}
		if got := frozenSHA256(c.frozen); got != c.sha {
			t.Errorf("%s изменён (SHA-256 %s): замороженное множество правится только через контроллера плана teams "+
				"вместе с константой SHA-256 (план teams 1, R1)", c.name, got)
		}
		for _, id := range c.frozen {
			if !slices.Contains(opsIDs(spec), id) {
				t.Errorf("%s: %s — нет в контракте", c.name, id)
			}
		}
	}
	// проба: нет в контракте, чужой тег, вне замороженного множества, имя в обоих списках — каждое ловится
	got := teamsPendingViolations(spec,
		teamsPending{"a", []string{"getNothing", "listCities", "createTeam", "getTeam"}, []string{"listCities", "createTeam", "getTeam"}},
		teamsPending{"b", []string{"getTeam"}, []string{"getTeam"}})
	want := []string{
		"a: getNothing — нет в замороженном множестве",
		"a: getNothing — нет в контракте",
		"a: listCities — тег [geo], а в списках teams бывают только операции teams",
		"getTeam — в двух списках (a, b)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// teamsPending — временный список заглушек teams и его замороженное множество.
type teamsPending struct {
	name        string
	ops, frozen []string
}

// teamsPendingViolations — нарушения срока списков заглушек teams по алфавиту.
func teamsPendingViolations(spec *openapi3.T, lists ...teamsPending) []string {
	tags := map[string][]string{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			tags[opID(op)] = op.Tags
		}
	}
	var out []string
	owner := map[string]string{}
	for _, l := range lists {
		for _, id := range l.ops {
			tag, ok := tags[id]
			switch {
			case !ok:
				out = append(out, l.name+": "+id+" — нет в контракте")
			case !slices.Equal(tag, []string{"teams"}):
				out = append(out, l.name+": "+id+" — тег ["+strings.Join(tag, ",")+"], а в списках teams бывают только операции teams")
			}
			if !slices.Contains(l.frozen, id) {
				out = append(out, l.name+": "+id+" — нет в замороженном множестве")
			}
			if prev, ok := owner[id]; ok && prev != l.name {
				out = append(out, id+" — в двух списках ("+prev+", "+l.name+")")
			}
			owner[id] = l.name
		}
	}
	slices.Sort(out)
	return out
}

// pendingViolations — нарушения срока списка заглушек по алфавиту.
func pendingViolations(spec *openapi3.T, pending, frozen []string) []string {
	tags := map[string][]string{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			tags[opID(op)] = op.Tags
		}
	}
	var out []string
	for _, id := range pending {
		tag, ok := tags[id]
		switch {
		case !ok:
			out = append(out, "pendingOps: "+id+" — нет в контракте")
		case !slices.Equal(tag, []string{"identity"}):
			out = append(out, "pendingOps: "+id+" — тег ["+strings.Join(tag, ",")+"], а заглушки бывают только у identity")
		}
		if !slices.Contains(frozen, id) {
			out = append(out, "pendingOps: "+id+" — нет в pendingOpsAtFreeze")
		}
	}
	slices.Sort(out)
	return out
}

// opsIDs — operationId всех операций контракта.
func opsIDs(spec *openapi3.T) []string {
	var out []string
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			out = append(out, opID(op))
		}
	}
	return out
}

// needsBearer — операция требует или принимает access-токен (в security есть bearer).
func needsBearer(op *openapi3.Operation) bool {
	if op.Security == nil {
		return true // корневая security — bearer
	}
	for _, req := range *op.Security {
		if _, ok := req["bearer"]; ok {
			return true
		}
	}
	return false
}

// opID — operationId контракта (oapi-codegen вшивает его с заглавной буквы — имя метода; таблицы теста — как в
// контракте, lowerCamel).
func opID(op *openapi3.Operation) string {
	id := op.OperationID
	if id == "" {
		return id
	}
	return strings.ToLower(id[:1]) + id[1:]
}

// frozenSHA256 — SHA-256 списка, имена через перевод строки.
func frozenSHA256(ids []string) string {
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:])
}
