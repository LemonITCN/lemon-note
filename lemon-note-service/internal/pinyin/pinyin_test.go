package pinyin

import "testing"

func TestInitials(t *testing.T) {
	for in, want := range map[string]string{"项目 A": "xma", "柠檬笔记": "nmbj", "日记 2026": "rj2026", "会议纪要": "hyjy", "Hello 世界": "hellosj"} {
		if got := Initials(in); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
}

func TestScore(t *testing.T) {
	if !(Score("会议纪要", "会议纪要") > Score("会议纪要汇总", "会议纪要")) {
		t.Fatal("完全相等应高于前缀")
	}
	if !(Score("会议纪要汇总", "会议") > Score("周会议程", "会议")) {
		t.Fatal("前缀应高于子串")
	}
	if Score("project alpha", "pja") == 0 || Score("abc", "x") != 0 {
		t.Fatal("子序列匹配不对")
	}
}
