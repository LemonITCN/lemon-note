package client_test

import (
	"context"
	"testing"
)

func dumpDebug(t *testing.T, srv *server, r *replica) {
	ctx := context.Background()
	type row struct {
		ID   string `db:"id"`
		Data string `db:"data"`
		Seq  int64  `db:"seq"`
		Clk  string `db:"clk"`
		Len  int    `db:"l"`
	}
	var a, b []row
	_ = srv.st.Select(ctx, &a, "SELECT id, data, seq, clk, length(crdt) AS l FROM blocks")
	_ = r.st.Select(ctx, &b, "SELECT id, data, seq, clk, length(crdt) AS l FROM blocks")
	m := map[string]row{}
	for _, x := range a {
		m[x.ID] = x
	}
	for _, y := range b {
		x := m[y.ID]
		if x.Data != y.Data {
			t.Logf("块 %s\n 服务器 seq=%d len=%d clk=%s %s\n 副本   seq=%d len=%d clk=%s %s", y.ID, x.Seq, x.Len, x.Clk, x.Data, y.Seq, y.Len, y.Clk, y.Data)
		}
	}
}
