package teamstest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// WantRecipients — получатели решений в outbox: каждое событие teams.transfer_decided, teams.claim_decided и
// teams.invitation_decided несёт from_user_id и to_user_id, claimant_id или invited_by своей строки базы; want —
// «событие решение» («teams.transfer_decided cancelled»), которые тест обязан был опубликовать (иначе проверка
// вхолостую).
func WantRecipients(t testing.TB, pool *pgxpool.Pool, want ...string) {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT what, payload @> expected, payload::text, expected::text
		  FROM (SELECT o.event_type || ' ' || coalesce(o.payload->>'decision', o.payload->>'status') AS what, o.payload,
		               CASE o.event_type
		                 WHEN 'teams.transfer_decided' THEN (SELECT jsonb_build_object('from_user_id', x.from_user_id,
		                      'to_user_id', x.to_user_id) FROM captaincy_transfers x WHERE x.id::text = o.payload->>'transfer_id')
		                 WHEN 'teams.claim_decided' THEN (SELECT jsonb_build_object('claimant_id', x.claimant_id)
		                      FROM team_captaincy_claims x WHERE x.id::text = o.payload->>'claim_id')
		                 ELSE (SELECT jsonb_build_object('invited_by', x.invited_by)
		                      FROM team_join_requests x WHERE x.id::text = o.payload->>'invitation_id')
		               END AS expected
		          FROM outbox o
		         WHERE o.event_type IN ('teams.transfer_decided', 'teams.claim_decided', 'teams.invitation_decided')) e`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var what, payload string
		var ok *bool
		var expected *string
		if err := rows.Scan(&what, &ok, &payload, &expected); err != nil {
			t.Fatal(err)
		}
		seen[what] = true
		switch {
		case expected == nil:
			t.Errorf("%s: строки базы нет: %s", what, payload)
		case ok == nil || !*ok:
			t.Errorf("%s: получатели не те: %s, ждали %s", what, payload, *expected)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !seen[w] {
			t.Errorf("события «%s» нет", w)
		}
	}
}
