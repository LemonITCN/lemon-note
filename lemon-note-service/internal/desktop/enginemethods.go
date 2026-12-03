package desktop

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/editcore"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render"
)

// EngineMethods 公共引擎的全部方法：核心自带的 md.*，加编辑语义（§11）与渲染引擎（§12：core.icons、core.palette、render.*、
// code.tokens、mindmap.edit、whiteboard.*、selftest.samples）。桌面（cmd/lemon-note desktop）与移动端（mobile/mobilecore）共用。
func EngineMethods() map[string]Handler {
	m := BuiltinEngineMethods()
	for name, h := range editcore.Methods() {
		m[name] = Handler(h)
	}
	for name, h := range render.Methods() {
		m[name] = Handler(h)
	}
	return m
}
