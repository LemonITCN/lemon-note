package store

import (
	"context"
	"os"
	"testing"
)

// 已有数据的外部库升级：表里已有行时补加 NOT NULL 的新列（clk、crdt 等）。设置了外部库连接串才跑。
func TestMigrateAddColumnsExternal(t *testing.T) {
	for eng, env := range map[Engine]string{MySQL: "LEMON_NOTE_TEST_MYSQL_DSN", Postgres: "LEMON_NOTE_TEST_PG_DSN"} {
		dsn := os.Getenv(env)
		if dsn == "" {
			continue
		}
		t.Run(string(eng), func(t *testing.T) {
			ctx := context.Background()
			st, err := Open(ctx, Options{Engine: eng, DSN: dsn})
			if err != nil {
				t.Fatal(err)
			}
			q := func(s string) string { return quoteIdent(eng, s) }
			_, _ = st.W.ExecContext(ctx, "DELETE FROM "+q("blocks"))
			if _, err := st.W.ExecContext(ctx, st.Rebind("INSERT INTO "+q("blocks")+" (id, page_id, position, type, data, version, created_at, created_by, updated_at, updated_by, clk, crdt, seq) VALUES (?, ?, 'a0', 'paragraph', '{}', 1, 1, 'u', 1, 'u', '', '', 0)"), "b1", "p1"); err != nil {
				t.Fatal(err)
			}
			for _, c := range []string{"clk", "crdt", "seq"} {
				if _, err := st.W.ExecContext(ctx, "ALTER TABLE "+q("blocks")+" DROP COLUMN "+q(c)); err != nil {
					t.Fatal(err)
				}
			}
			st.Close()
			st, err = Open(ctx, Options{Engine: eng, DSN: dsn})
			if err != nil {
				t.Fatalf("补列失败：%v", err)
			}
			defer st.Close()
			rows, err := st.LoadRows(ctx, "blocks", "id = ?", "b1")
			if err != nil || len(rows) != 1 || rows[0]["clk"] != "" || rows[0]["seq"] != int64(0) {
				t.Fatalf("旧行读不对：%v %v", rows, err)
			}
			_, _ = st.W.ExecContext(ctx, "DELETE FROM "+q("blocks"))
		})
	}
}
