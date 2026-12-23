package sqlguard

import "testing"

func TestReadsOnly(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"SELECT id::int AS id, name FROM users WHERE id = $1::bigint":                                    true,
		"select count(*), max(created_at) from orders where status in ('paid', 'sent');":                 true,
		"WITH recent AS (SELECT * FROM orders WHERE at > now() - interval '1 day') SELECT * FROM recent": true,
		"SELECT o.*, (SELECT count(*) FROM items i WHERE i.order_id = o.id) FROM orders o LIMIT 20":      true,
		"SELECT 'DELETE FROM users' AS text -- UPDATE":                                                   true,
		`SELECT "update" FROM "delete"`:                                                                  true,
		"SELECT coalesce(json_agg(t), '[]') FROM (SELECT 1 AS a) t":                                      true,
		"SELECT price::numeric(10,2) FROM products":                                                      true,
		"":                            false,
		"UPDATE users SET name = 'x'": false,
		"WITH s AS (UPDATE stock SET qty = qty - 1 RETURNING sku) SELECT * FROM s": false,
		"WITH s AS (INSERT INTO a VALUES (1) RETURNING id) SELECT * FROM s":        false,
		"WITH a AS (SELECT 1) DELETE FROM users":                                   false,
		"SELECT * INTO copy FROM users":                                            false,
		"SELECT * FROM jobs FOR UPDATE SKIP LOCKED":                                false,
		"SELECT * FROM jobs FOR SHARE":                                             false,
		"SELECT * FROM jobs FOR KEY SHARE":                                         false,
		"SELECT nextval('orders_id_seq')":                                          false,
		"SELECT pg_notify('channel', 'x')":                                         false,
		"SELECT set_config('app.user', '1', false)":                                false,
		"SELECT charge_card($1)":                                                   false,
		"SELECT billing.charge($1)":                                                false,
		"SELECT mine.lower('x')":                                                   false,
		"SELECT mine . lower ('x')":                                                false,
		`SELECT "charge"('x')`:                                                     false,
		`SELECT "mine".lower('x')`:                                                 false,
		`SELECT mine."lower"('x')`:                                                 false,
		"SELECT mine . /*x*/ lower('x')":                                           false,
		"SELECT mine.lower /*x*/ ('x')":                                            false,
		"SELECT mine. -- x\n lower('x')":                                           false,
		"SELECT charge/**/('x')":                                                   false,
		"SELECT * FROM charge('x') AS t":                                           false,
		"SELECT 1; DELETE FROM users":                                              false,
		`SELECT 'a\'; DELETE FROM users; --'`:                                      false,
		"SELECT pg_advisory_lock(1)":                                               false,
		"SELECT * FROM dblink('host=x', 'DELETE FROM a') AS t(id int)":             false,
		"TRUNCATE users":                                                           false,
		"EXPLAIN ANALYZE DELETE FROM users":                                        false,
		"CALL refund(1)":                                                           false,
		"VALUES (charge(1))":                                                       false,
	} {
		if got := ReadsOnly(text); got != want {
			t.Errorf("ReadsOnly(%q) = %v, want %v", text, got, want)
		}
	}
}
