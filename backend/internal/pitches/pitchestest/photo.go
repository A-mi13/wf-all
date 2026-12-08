package pitchestest

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/platform/id"
)

// SeedPhoto — фото поля pitchID от игрока by: объект media цели pitch_photo в состоянии st (публичный, владелец —
// поле; у ready — вариант thumb) и строка pitch_photos (время — at); id объекта. Посев прямым SQL владельцем базы по
// CHECK 0028 (как mediatest.SeedObject — его модулю импортировать нельзя, archtest).
func SeedPhoto(ctx context.Context, db Execer, pitchID, by uuid.UUID, st media.State, at time.Time) (uuid.UUID, error) {
	oid := id.New()
	var ready, ended, reject any
	switch st {
	case media.StateReady:
		ready = at
	case media.StateRejected:
		ended, reject = at, string(media.RejectCorrupt)
	case media.StateDetached, media.StateTakenDown:
		ended = at
	}
	if _, err := db.Exec(ctx, `INSERT INTO media_objects (id, purpose, visibility, state, owner_type, owner_id,
		uploaded_by_user, declared_type, declared_bytes, created_at, uploaded_at, ready_at, ended_at, reject_code)
		VALUES ($1, 'pitch_photo', 'public', $2, $3, $4, $5, 'image/png', 10, $6, $6, $7, $8, $9)`,
		oid, string(st), pitches.PhotoOwnerType, pitchID, by, at, ready, ended, reject); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: объект фото: %w", err)
	}
	if st == media.StateReady {
		if _, err := db.Exec(ctx, `INSERT INTO media_variants (object_id, name, blob_key, content_type, width, height,
			bytes) VALUES ($1, 'thumb', $2, 'image/webp', 10, 8, 100)`, oid, oid.String()+"/thumb.webp"); err != nil {
			return uuid.Nil, fmt.Errorf("pitchestest: вариант фото: %w", err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO pitch_photos (object_id, pitch_id, added_by_user, created_at)
		VALUES ($1, $2, $3, $4)`, oid, pitchID, by, at); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: строка фото: %w", err)
	}
	return oid, nil
}
