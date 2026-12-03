package desktop

import (
	"strings"
	"testing"
)

// 客户端文案中英文键齐全，平台后缀键在对应平台覆盖通用键（§12.2）。
func TestStringsComplete(t *testing.T) {
	st := newStringTable(nil)
	zh, err := st.get("zh-CN", "macos")
	if err != nil {
		t.Fatal(err)
	}
	en, err := st.get("en", "windows")
	if err != nil {
		t.Fatal(err)
	}
	for k := range zh.Strings {
		if strings.HasPrefix(k, "desktop.") {
			if _, ok := en.Strings[k]; !ok {
				t.Errorf("英文缺 %s", k)
			}
		}
	}
	if zh.Strings["desktop.vault.reveal"] != "在访达中显示" || en.Strings["desktop.vault.reveal"] != "Show in Explorer" {
		t.Errorf("平台文案没有覆盖：%q %q", zh.Strings["desktop.vault.reveal"], en.Strings["desktop.vault.reveal"])
	}
	for _, code := range []string{CodeVaultLocked, CodeObsidianVault, CodeNotCached, CodeAuthRequired, CodeServerOffline, CodeUnsupported} {
		if zh.Strings["desktop.error."+code] == "" {
			t.Errorf("错误码 %s 没有文案", code)
		}
	}
	if zh.Strings["page.untitled"] == "" {
		t.Error("网页版词条没有合并进来")
	}
}
