package vault

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 大仓库第一次打开：大文件的 sha256 放到后台算，不挡 Open 返回；后台登记后引用它的页面接上链接。
// 本机缓存丢了再打开：按「文件名 + 大小」先临时登记，页面链接直接对上，后台核对后文件不变。
// 缓存还在时再打开：记录都对得上，不再算任何文件。
func TestFirstOpenDefersHashing(t *testing.T) {
	ctx := context.Background()
	oldBudget := initialHashBudget
	initialHashBudget = 1000
	defer func() { initialHashBudget, beforeBackground = oldBudget, nil }()

	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	cache := filepath.Join(dir, "cache")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("测试图像数据"), 20000)
	write := func(rel string, b []byte) {
		if err := os.WriteFile(filepath.Join(root, rel), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("笔记.md", []byte("开头一段。\n\n![[大图.png]]\n"))
	write("大图.png", big)
	write("杂项.bin", append([]byte("杂项"), big...))
	write("小.txt", []byte("小文件"))

	release := make(chan struct{})
	beforeBackground = func() { <-release }
	v := openTest(t, root, cache)
	if _, ok := v.ix.get("大图.png"); ok {
		t.Fatal("超出预算的大文件不应在打开时登记")
	}
	if r, ok := v.ix.get("小.txt"); !ok || r.SHA256 == "" {
		t.Fatal("预算内的小文件应当场登记")
	}
	pageID := pageIDOf(t, v, "笔记.md")
	if !blocksContain(t, v, pageID, "lemon://unresolved/") {
		t.Fatal("后台登记前链接应是未解析")
	}
	close(release)
	v.WaitBackground()
	for _, rel := range []string{"大图.png", "杂项.bin"} {
		if r, ok := v.ix.get(rel); !ok || r.SHA256 == "" {
			t.Fatalf("后台应登记 %s", rel)
		}
	}
	if !blocksContain(t, v, pageID, "lemon://file/") {
		t.Fatal("后台登记后页面里的 ![[大图.png]] 应接上附件")
	}
	before := snapshotFiles(t, root)
	_ = v.Close(ctx)

	// 本机缓存丢了：按文件名 + 大小临时登记，链接直接对上
	_ = os.RemoveAll(cache)
	release = make(chan struct{})
	v2 := openTest(t, root, cache)
	if r, ok := v2.ix.get("大图.png"); !ok || r.MtimeNS != 0 {
		t.Fatal("缓存丢了重新打开时大文件应按文件名 + 大小临时登记")
	}
	if !blocksContain(t, v2, pageID, "lemon://file/") {
		t.Fatal("临时登记后链接应直接对上")
	}
	close(release)
	v2.WaitBackground()
	if r, _ := v2.ix.get("大图.png"); r.MtimeNS == 0 {
		t.Fatal("后台核对后应记下真实 mtime")
	}
	after := snapshotFiles(t, root)
	for p, b := range before {
		if after[p] != b {
			t.Errorf("重新打开改动了 %s", p)
		}
	}
	_ = v2.Close(ctx)

	// 缓存还在：不再算任何文件
	beforeBackground = nil
	v3 := openTest(t, root, cache)
	defer v3.Close(ctx)
	if v3.bgDone != nil {
		t.Fatal("记录都对得上时不应再有后台核对")
	}
}

func pageIDOf(t *testing.T, v *Vault, rel string) string {
	t.Helper()
	r, ok := v.ix.get(rel)
	if !ok {
		t.Fatalf("没有 %s 的记录", rel)
	}
	return r.PageID
}

func blocksContain(t *testing.T, v *Vault, pageID, s string) bool {
	t.Helper()
	bs, err := v.svc.Pages.Blocks(context.Background(), pageID)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bs {
		if strings.Contains(string(b.Data), s) {
			return true
		}
	}
	return false
}
