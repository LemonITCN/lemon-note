package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 在线升级找的资产名与各端打包脚本的产物名逐字一致（§16）：把脚本里的名字模板代入版本与架构后应等于 updatePackageName。
func TestPackageNamesMatchBuildScripts(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Skipf("没有 %s：%v", rel, err)
		}
		return string(b)
	}
	const ver = "0.3.0"
	// macOS：DMG_PATH="$OUT/LemonNote-Desktop-${V}-macos-universal.dmg"
	mac := read("lemon-note-desktop/scripts/build-macos.sh")
	if !strings.Contains(mac, "LemonNote-Desktop-${V}-macos-universal.dmg") ||
		strings.ReplaceAll("LemonNote-Desktop-${V}-macos-universal.dmg", "${V}", ver) != updatePackageName(installAppBundle, ver, "arm64") {
		t.Error("macOS 打包脚本的 DMG 名与 updatePackageName 不一致")
	}
	// Windows：name="LemonNote-Desktop-$V-windows-$a"，产物 $name-portable.zip、$name-setup.exe，架构 x64 / arm64
	win := read("lemon-note-desktop/scripts/build-windows.sh")
	for _, frag := range []string{`name="LemonNote-Desktop-$V-windows-$a"`, `"$name-portable.zip"`, `$name-setup.exe`, `ARCHES=(x64 arm64)`} {
		if !strings.Contains(win, frag) {
			t.Errorf("Windows 打包脚本里找不到 %s", frag)
		}
	}
	for goarch, a := range map[string]string{"amd64": "x64", "arm64": "arm64"} {
		name := "LemonNote-Desktop-" + ver + "-windows-" + a
		if updatePackageName(installPortable, ver, goarch) != name+"-portable.zip" || updatePackageName(installInstaller, ver, goarch) != name+"-setup.exe" {
			t.Errorf("Windows %s 的包名与打包脚本不一致", goarch)
		}
	}
	// Linux：脚本进 main 后再核对（Linux 客户端模块）
	if b, err := os.ReadFile(filepath.Join(root, "lemon-note-desktop/scripts/build-linux.sh")); err == nil && !strings.Contains(string(b), "LemonNote-Desktop-") {
		t.Error("Linux 打包脚本的产物名应以 LemonNote-Desktop- 开头")
	}
	// 安卓
	if a := read("lemon-note-mobile/scripts/build-android.sh"); !strings.Contains(a, `"${OUT}/LemonNote-Android-${VERSION}.apk"`) {
		t.Error("安卓打包脚本的 APK 名应为 LemonNote-Android-<版本>.apk")
	}
}
