// Package whiteboard 渲染与编辑白板（Excalidraw 数据，docs/desktop.md §12.7）：手绘风由 rough 包（roughjs 的 Go 移植）生成，
// 种子取元素的 seed，三端结果一致。
package whiteboard

import (
	"encoding/json"
)

// Viewport 是视口：画布坐标 (X, Y) 显示在左上角，Zoom 倍，界面区域 W × H（逻辑像素）。
type Viewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

// RenderRequest 是 render.whiteboard 的参数。Viewport 为空时画全部内容（缩略图），场景大小 = 内容外框加边距。
type RenderRequest struct {
	Data     json.RawMessage `json:"data"`
	Viewport *Viewport       `json:"viewport"`
	Selected []string        `json:"selected"`
	Editing  string          `json:"editing"`
}

// HitRequest 是 whiteboard.hit 的参数（画布坐标）。
type HitRequest struct {
	Data      json.RawMessage `json:"data"`
	X         float64         `json:"x"`
	Y         float64         `json:"y"`
	Tolerance float64         `json:"tolerance"`
	Selected  []string        `json:"selected"`
	// 以下为补充字段：Zoom 是当前缩放（控制点大小按屏幕像素算，默认 1）；IncludeLocked 为真时锁定的元素也能命中（右键菜单解锁用）。
	Zoom          float64 `json:"zoom,omitempty"`
	IncludeLocked bool    `json:"include_locked,omitempty"`
}

// HitResult 是命中结果：ID 为空表示没有命中；Handle 是选中框的控制点（n、s、e、w、ne、nw、se、sw、rotation）或线的端点（start、end、point:<i>）。
type HitResult struct {
	ID     string `json:"id"`
	Handle string `json:"handle,omitempty"`
}

// EditRequest 是 whiteboard.edit 的参数。
type EditRequest struct {
	Data json.RawMessage `json:"data"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

// EditResult 是编辑结果：完整的新数据与改动过的元素 id。
type EditResult struct {
	Data    json.RawMessage `json:"data"`
	Changed []string        `json:"changed"`
}
