package desktop

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// agent.watch 逐字推送：引擎经进程内连接写出的每一条 SSE 事件（流式正文、思考的增量）一写出界面就收到，
// 不等后面的事件、不等运行结束。
func TestAgentStreamIncremental(t *testing.T) {
	step := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		for i, ev := range []string{`{"seq":1,"type":"reasoning","data":{"text":"想"}}`, `{"seq":2,"type":"text","data":{"text":"你"}}`, `{"seq":3,"type":"text","data":{"text":"好"}}`} {
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", i+1, ev)
			fl.Flush()
			<-step // 下一条要等测试确认上一条已经送到
		}
	})
	gate := &engineGate{}
	cl := &http.Client{Transport: &inprocTransport{handler: h, gate: gate}}
	resp, err := cl.Get("http://localhost/api/agent/runs/x/events")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan map[string]any, 8)
	go func() {
		relaySSE(resp.Body, func(ev map[string]any) { got <- ev })
		resp.Body.Close()
		close(got)
	}()
	for i, want := range []string{"reasoning", "text", "text"} {
		select {
		case ev := <-got:
			if ev["type"] != want {
				t.Fatalf("第 %d 条应为 %s：%v", i+1, want, ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("第 %d 条事件没有及时送到（被攒批了）", i+1)
		}
		if !gate.busy() {
			t.Fatal("事件流进行中，引擎的门应记着这个请求")
		}
		step <- struct{}{}
	}
	if _, ok := <-got; ok {
		t.Fatal("不应有多余事件")
	}
}
