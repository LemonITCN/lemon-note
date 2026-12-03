package mobilecore

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu    sync.Mutex
	lines []string
	ch    chan struct{}
}

func (r *recorder) OnMessage(line string) {
	r.mu.Lock()
	r.lines = append(r.lines, line)
	r.mu.Unlock()
	select {
	case r.ch <- struct{}{}:
	default:
	}
}

func (r *recorder) waitID(t *testing.T, id int) map[string]json.RawMessage {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		r.mu.Lock()
		for _, l := range r.lines {
			var m map[string]json.RawMessage
			if json.Unmarshal([]byte(l), &m) == nil && string(m["id"]) == strings.TrimSpace(jsonInt(id)) {
				r.mu.Unlock()
				return m
			}
		}
		r.mu.Unlock()
		select {
		case <-r.ch:
		case <-deadline:
			t.Fatalf("等不到 id=%d 的响应", id)
		}
	}
}

func jsonInt(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestMobileCore(t *testing.T) {
	r := &recorder{ch: make(chan struct{}, 1)}
	cfg, _ := json.Marshal(Config{DataDir: t.TempDir(), Lang: "zh-CN"})
	if err := Start(string(cfg), r); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	if err := Start(string(cfg), r); err == nil {
		t.Fatal("重复启动应报错")
	}
	Send(`{"id":1,"m":"core.hello","p":{"ui":"ios","lang":"zh-CN","theme":"light"}}`)
	m := r.waitID(t, 1)
	if _, ok := m["r"]; !ok {
		t.Fatalf("hello 失败：%s", m["e"])
	}
	var hello struct {
		Mobile bool `json:"mobile"`
	}
	_ = json.Unmarshal(m["r"], &hello)
	if !hello.Mobile {
		t.Fatal("hello 应报告移动模式")
	}
	Send(`{"id":2,"m":"ws.open_vault","p":{"path":"/tmp/x","create":true}}`)
	m = r.waitID(t, 2)
	if !strings.Contains(string(m["e"]), `"unsupported"`) {
		t.Fatalf("移动端打开本地仓库应回 unsupported：%s", m["e"])
	}
	Send(`{"id":3,"m":"core.trim_memory","p":{}}`)
	if m = r.waitID(t, 3); m["r"] == nil {
		t.Fatalf("trim_memory 失败：%s", m["e"])
	}
	Send(`{"id":4,"m":"sync.flush_all","p":{}}`)
	m = r.waitID(t, 4)
	if !strings.Contains(string(m["r"]), `"done":true`) {
		t.Fatalf("没有外箱时 flush_all 应 done：%s", m["r"])
	}
}
