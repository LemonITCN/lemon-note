package daily

import (
	"testing"
	"time"
)

func TestMomentFormat(t *testing.T) {
	tm := time.Date(2026, 12, 3, 9, 5, 7, 0, time.UTC)
	for layout, want := range map[string]string{
		"YYYY-MM-DD":           "2026-12-03",
		"YYYY年M月D日 dddd":       "2026年12月3日 星期四",
		"[第]W[周] ddd HH:mm":     "第49周 周四 09:05",
		"YY/MMM/Do A h:mm:ss":  "26/12月/3日 上午 9:05:07",
		"[Week] ww, Q[Q] DDDD": "Week 49, 4Q 337",
	} {
		if got := Format(tm, layout, "zh-CN"); got != want {
			t.Errorf("%s：%q want %q", layout, got, want)
		}
	}
	if got := Format(tm, "dddd, MMMM Do YYYY", "en"); got != "Thursday, December 3rd 2026" {
		t.Errorf("英文：%q", got)
	}
	d, ok := Parse("2026年12月3日 星期四", "YYYY年M月D日 dddd", time.UTC)
	if !ok || !d.Equal(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("解析不对：%v %v", d, ok)
	}
	if _, ok := Parse("随便写的", "YYYY-MM-DD", time.UTC); ok {
		t.Fatal("对不上格式应失败")
	}
}
