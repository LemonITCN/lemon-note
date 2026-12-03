package desktop

import "github.com/LemonITCN/lemon-note/lemon-note-service/internal/editcore"

// EngineMethods 公共引擎的全部方法：核心自带的 md.*，加编辑语义（§11）。渲染引擎（§12，模块 D）合并后在这里接上。
// 桌面（cmd/lemon-note desktop）与移动端（mobile/mobilecore）共用。
func EngineMethods() map[string]Handler {
	m := BuiltinEngineMethods()
	for name, h := range editcore.Methods() {
		m[name] = Handler(h)
	}
	return m
}
