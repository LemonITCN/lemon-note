package icons

import "testing"

func TestAllIconsParse(t *testing.T) {
	all := All()
	if len(all) < 400 {
		t.Fatalf("图标太少：%d", len(all))
	}
	for _, n := range []string{"page", "database", "lucide:rocket", "file:pdf", "file:generic"} {
		ic, ok := all[n]
		if !ok || len(ic.Parts) == 0 {
			t.Errorf("缺图标 %s", n)
		}
	}
	if FileKind("报告.PDF") != "file:pdf" || FileKind("x.unknown") != "file:generic" {
		t.Error("FileKind 不对")
	}
}
