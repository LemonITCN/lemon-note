package desktop

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/gofrs/flock"
)

func TestUpdatePackageName(t *testing.T) {
	cases := []struct{ kind, arch, want string }{
		{installAppBundle, "arm64", "LemonNote-Desktop-0.3.0-macos-universal.dmg"},
		{installAppBundle, "amd64", "LemonNote-Desktop-0.3.0-macos-universal.dmg"},
		{installInstaller, "amd64", "LemonNote-Desktop-0.3.0-windows-x64-setup.exe"},
		{installInstaller, "arm64", "LemonNote-Desktop-0.3.0-windows-arm64-setup.exe"},
		{installPortable, "amd64", "LemonNote-Desktop-0.3.0-windows-x64-portable.zip"},
		{installPortable, "arm64", "LemonNote-Desktop-0.3.0-windows-arm64-portable.zip"},
		{installDeb, "amd64", "LemonNote-Desktop-0.3.0-linux-x86_64.deb"},
		{installDeb, "arm64", "LemonNote-Desktop-0.3.0-linux-aarch64.deb"},
		{installRPM, "amd64", "LemonNote-Desktop-0.3.0-linux-x86_64.rpm"},
		{installRPM, "arm64", "LemonNote-Desktop-0.3.0-linux-aarch64.rpm"},
		{installTarball, "amd64", "LemonNote-Desktop-0.3.0-linux-x86_64.tar.gz"},
		{installTarball, "arm64", "LemonNote-Desktop-0.3.0-linux-aarch64.tar.gz"},
		{installAppImage, "amd64", "LemonNote-Desktop-0.3.0-linux-x86_64.AppImage"},
		{installAppImage, "arm64", "LemonNote-Desktop-0.3.0-linux-aarch64.AppImage"},
		{installAppImage, "riscv64", ""},
		{"unknown", "amd64", ""},
	}
	for _, c := range cases {
		if got := updatePackageName(c.kind, "v0.3.0", c.arch); got != c.want {
			t.Errorf("%s/%s：%q，应为 %q", c.kind, c.arch, got, c.want)
		}
	}
	if updatePackageName(installAppImage, "", "amd64") != "" {
		t.Error("没有版本号时不应有包名")
	}
	// CI 的构建号版本原样进文件名（scripts/version.sh）
	if got := updatePackageName(installDeb, "0.1.0.42", "amd64"); got != "LemonNote-Desktop-0.1.0.42-linux-x86_64.deb" {
		t.Errorf("构建号版本：%q", got)
	}
	// 同一个 Release 里客户端安装包不能与命令行版的包只差大小写（不区分大小写的文件系统上会互相覆盖）
	for kind := range installKinds {
		for _, arch := range []string{"amd64", "arm64"} {
			c := updatePackageName(kind, "0.3.0", arch)
			for _, s := range []string{"lemon-note-0.3.0-windows-" + arch + ".zip", "lemon-note-0.3.0-linux-" + arch + ".tar.gz",
				"lemon-note-0.3.0-macos-universal.tar.gz"} {
				if c != "" && strings.EqualFold(c, s) {
					t.Errorf("客户端安装包 %s 与命令行版的 %s 只差大小写", c, s)
				}
			}
		}
	}
	for kind, oses := range map[string][]string{installAppBundle: {"darwin"}, installInstaller: {"windows"}, installPortable: {"windows"},
		installDeb: {"linux"}, installRPM: {"linux"}, installTarball: {"linux"}, installAppImage: {"linux"}} {
		for _, goos := range []string{"darwin", "windows", "linux", "freebsd"} {
			if want := goos == oses[0]; kindFits(kind, goos) != want {
				t.Errorf("kindFits(%s, %s) 应为 %v", kind, goos, want)
			}
		}
	}
}

func TestInstallerArgs(t *testing.T) {
	log := `C:\Users\a b\AppData\Local\LemonNoteDesktop\logs\update-setup.log`
	want := []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS", "/SP-", "/LOG=" + log}
	if got := installerArgs(log); !reflect.DeepEqual(got, want) {
		t.Fatalf("安装程序参数：%q", got)
	}
}

func TestHelperArgs(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	p := helperParams{data: "/d", kind: installAppImage, pkg: "/d/update/LemonNote-Desktop-0.3.0-linux-x86_64.AppImage", sum: sum, ver: "0.3.0",
		target: "/opt/LemonNote.AppImage", relaunch: "/opt/LemonNote.AppImage", core: "usr/bin/lemon-note-core", pids: []int{100, 200}}
	want := []string{"desktop-update", "--data", "/d", "--kind", "appimage", "--package", "/d/update/LemonNote-Desktop-0.3.0-linux-x86_64.AppImage",
		"--sha256", sum, "--version", "0.3.0", "--target", "/opt/LemonNote.AppImage", "--core", "usr/bin/lemon-note-core",
		"--wait-pid", "100", "--wait-pid", "200", "--relaunch", "/opt/LemonNote.AppImage"}
	args := helperArgs(p)
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("替换程序参数：%q", args)
	}
	if runtime.GOOS == "windows" {
		return // 下面用的是 Unix 绝对路径
	}
	h, err := parseHelperArgs(args[1:])
	if err != nil {
		t.Fatal(err)
	}
	if h.data != p.data || h.kind != p.kind || h.pkg != p.pkg || h.sum != sum || h.ver != "0.3.0" || h.target != p.target ||
		h.relaunch != p.relaunch || h.core != p.core || !reflect.DeepEqual([]int(h.pids), p.pids) {
		t.Fatalf("解析回来不一致：%+v", h)
	}
	p.relaunch, p.pids, p.core = "", nil, ""
	if h, err := parseHelperArgs(helperArgs(p)[1:]); err != nil || h.relaunch != "" || len(h.pids) != 0 || h.core != "" {
		t.Fatalf("不重新打开、不等进程：%+v %v", h, err)
	}
	for _, bad := range [][]string{
		{"--data", "/d"},
		{"--data", "rel", "--kind", "portable", "--package", "/p", "--sha256", sum, "--version", "1", "--target", "/t"},
		{"--data", "/d", "--kind", "portable", "--package", "/p", "--sha256", sum, "--version", "1", "--target", "/t", "--wait-pid", "x"},
		{"--data", "/d", "--kind", "portable", "--package", "/p", "--sha256", sum, "--version", "1", "--target", "/t", "extra"},
		{"--data", "/d", "--kind", "portable", "--package", "/p", "--sha256", sum, "--version", "1", "--target", "/t", "--relaunch", "rel"},
	} {
		if _, err := parseHelperArgs(bad); err == nil {
			t.Errorf("应拒绝：%q", bad)
		}
	}
}

func TestParseDesignatedRequirement(t *testing.T) {
	cases := map[string]string{
		"# designated => cdhash H\"12\" or cdhash H\"34\"\n":                                                                        `cdhash H"12" or cdhash H"34"`,
		"Executable=/A.app/Contents/MacOS/LemonNote\ndesignated => identifier \"cn.lemonit.note\" and certificate leaf = H\"ab\"\n": `identifier "cn.lemonit.note" and certificate leaf = H"ab"`,
		"":              "",
		"designated =>": "",
	}
	for in, want := range cases {
		if got := parseDesignatedRequirement(in); got != want {
			t.Errorf("%q → %q，应为 %q", in, got, want)
		}
	}
}

func TestManualInstallCommand(t *testing.T) {
	p := "/home/a/.local/share/lemon-note-desktop/update/it's LemonNote-Desktop-0.3.0-linux-x86_64.deb"
	q := shellQuote(p)
	if q != `'/home/a/.local/share/lemon-note-desktop/update/it'\''s LemonNote-Desktop-0.3.0-linux-x86_64.deb'` {
		t.Fatalf("引号：%s", q)
	}
	for _, kind := range []string{installDeb, installRPM} {
		cmd := manualInstallCommand(kind, p)
		if !strings.HasPrefix(cmd, "sudo ") || !strings.HasSuffix(cmd, " "+q) {
			t.Errorf("%s 的命令：%s", kind, cmd)
		}
	}
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestExtractZip(t *testing.T) {
	dir := t.TempDir()
	// Windows 上打的包用反斜杠、不带权限
	good := filepath.Join(dir, "good.zip")
	_ = os.WriteFile(good, zipBytes(t, map[string]string{`LemonNote-0.3.0-windows-amd64\LemonNote.exe`: "ui",
		`LemonNote-0.3.0-windows-amd64\lemon-note-core.exe`: "core", `LemonNote-0.3.0-windows-amd64\Resources\strings\a.json`: "{}"}), 0o644)
	out := filepath.Join(dir, "out")
	if err := extractArchive(good, true, out); err != nil {
		t.Fatal(err)
	}
	root := singleRoot(out)
	if filepath.Base(root) != "LemonNote-0.3.0-windows-amd64" {
		t.Fatalf("应去掉一层同名目录：%s", root)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "lemon-note-core.exe")); string(b) != "core" {
		t.Fatal("反斜杠路径的 zip 应正常解压")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "Resources", "strings", "a.json")); string(b) != "{}" {
		t.Fatal("子目录里的文件")
	}

	for i, name := range []string{`..\evil.exe`, `C:\evil.exe`, "/evil.exe", "a/../../evil.exe"} {
		p := filepath.Join(dir, "bad.zip")
		_ = os.WriteFile(p, zipBytes(t, map[string]string{name: "x"}), 0o644)
		if err := extractArchive(p, true, filepath.Join(dir, "badzip", strings.Repeat("z", i+1))); err == nil {
			t.Errorf("zip 应拒绝 %s", name)
		}
	}
	// 链接
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "a/link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ := zw.CreateHeader(h)
	_, _ = w.Write([]byte("/etc/passwd"))
	_ = zw.Close()
	p := filepath.Join(dir, "link.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o644)
	if err := extractArchive(p, true, filepath.Join(dir, "linkout")); err == nil {
		t.Error("zip 应拒绝链接")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.exe")); err == nil {
		t.Fatal("文件跑到了解压目录外面")
	}
}

func TestSwapIn(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "LemonNote")
	_ = os.MkdirAll(target, 0o755)
	_ = os.WriteFile(filepath.Join(target, "v"), []byte("1"), 0o644)
	stage := filepath.Join(parent, stagePrefix+"x")
	newDir := filepath.Join(stage, "new")
	_ = os.MkdirAll(newDir, 0o755)
	_ = os.WriteFile(filepath.Join(newDir, "v"), []byte("2"), 0o644)
	stranded, err := swapIn(newDir, target)
	if err != nil || stranded != "" {
		t.Fatal(err, stranded)
	}
	if b, _ := os.ReadFile(filepath.Join(target, "v")); string(b) != "2" {
		t.Fatal("应换成新的")
	}
	// 换下来的旧版本留在临时目录里（随临时目录删除）
	found := false
	_ = filepath.Walk(stage, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			if b, _ := os.ReadFile(p); string(b) == "1" {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Fatal("旧版本应在临时目录里")
	}
}

// TestHelperRefuses 替换程序自己也不接受降级、同版本与被改动过的安装包，并把原因写进 last.json。
func TestHelperRefuses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用的是 Unix 路径")
	}
	data := t.TempDir()
	pkg := filepath.Join(data, "update", "LemonNote-Desktop-9.9.9-windows-x64-portable.zip")
	_ = os.MkdirAll(filepath.Dir(pkg), 0o700)
	_ = os.WriteFile(pkg, []byte("pkg"), 0o600)
	sum, _, _ := sha256File(pkg)
	target := filepath.Join(data, "app")
	_ = os.MkdirAll(target, 0o755)
	run := func(ver, sum string) (updateResult, error) {
		err := RunUpdateHelper([]string{"--data", data, "--kind", installPortable, "--package", pkg, "--sha256", sum, "--version", ver, "--target", target})
		var r updateResult
		b, _ := os.ReadFile(filepath.Join(data, updateDirName, updateResultName))
		_ = json.Unmarshal(b, &r)
		return r, err
	}
	for _, ver := range []string{"0.0.1", "0.1.0-dev"} {
		r, err := run(ver, sum)
		if err == nil || !strings.Contains(err.Error(), "降级") || r.OK || r.To != ver || !strings.Contains(r.Message, "降级") {
			t.Fatalf("%s：%v %+v", ver, err, r)
		}
	}
	if r, err := run("99.0.0", strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256") || r.OK {
		t.Fatalf("哈希不对：%v %+v", err, r)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("原来的程序目录不能动")
	}
	if b, _ := os.ReadFile(filepath.Join(data, logsDirName, "update.log")); !bytes.Contains(b, []byte("没有安装")) {
		t.Fatalf("应写日志：%s", b)
	}
	// AppImage 的核心路径不安全：拒绝
	err := RunUpdateHelper([]string{"--data", data, "--kind", installAppImage, "--package", pkg, "--sha256", sum, "--version", "99.0.0",
		"--target", filepath.Join(data, "LemonNote.AppImage"), "--core", "../../bin/sh"})
	if err == nil || !strings.Contains(err.Error(), "路径不正确") {
		t.Fatalf("不安全的核心路径应拒绝：%v", err)
	}
	// 已有替换程序在运行：后来的什么都不做，也不改写结果
	lock := flock.New(filepath.Join(data, updateDirName, updateLockName))
	if ok, err := lock.TryLock(); err != nil || !ok {
		t.Fatal(err)
	}
	defer func() { _ = lock.Unlock() }()
	_ = os.Remove(filepath.Join(data, updateDirName, updateResultName))
	if _, err := run("99.0.0", sum); err == nil || !strings.Contains(err.Error(), "另一个替换程序") {
		t.Fatalf("应拒绝第二个替换程序：%v", err)
	}
	if _, err := os.Stat(filepath.Join(data, updateDirName, updateResultName)); err == nil {
		t.Fatal("第二个替换程序不应写结果")
	}
}
