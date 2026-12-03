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

// EditRequest 是 whiteboard.edit 的参数。坐标一律是画布坐标，角度是弧度；ids 里给绑定文字等于给它的容器，锁定的元素
// 只有 style（改 locked）、order、delete、duplicate 能操作。Op 与 Args：
//
//	add        {type, x, y, w|width, h|height, points?, text?, containerId?, fileId?, elbowed?, pressures?, simulatePressure?, id?, 样式字段…}
//	           type：rectangle diamond ellipse arrow line freedraw text image frame magicframe embeddable iframe；
//	           points 是画布偏移（相对 x、y），存时首点挪到原点；text 自动算宽高，给 containerId 时绑进容器并居中
//	move       {ids, dx, dy}：绑定文字、框架里的元素一起动，绑定到它们的连线端点跟着动
//	resize     {id 或 ids, handle: n s e w ne nw se sw, x, y, keepRatio?}：控制点拖到 (x, y)，对边 / 对角不动；
//	           或 {id, x, y, w, h} 直接给新盒子（未旋转的左上角与尺寸）。图片默认等比，文字拖角缩放字号、拖左右边改宽度折行，
//	           多个 ids 时按公共外框等比缩放
//	rotate     {ids, angle, cx?, cy?, absolute?}：绕 (cx, cy)（默认公共外框中心）转 angle；absolute 为真时各自设成 angle
//	style      {ids, strokeColor, backgroundColor, fillStyle, strokeWidth, strokeStyle, roughness, opacity, roundness（"round" | "sharp" |
//	           null | 对象）, fontSize, fontFamily, textAlign, verticalAlign, lineHeight, startArrowhead, endArrowhead, arrowType（sharp | round |
//	           elbow）, link, locked, name, angle, frameId, groupIds}：只改给出的字段，文字字段同时作用于容器里的文字
//	text       {id, text}：改文字（容器或连线没有文字时新建并绑定）；空文字删除文字元素
//	bind       {id（箭头）, start?: 元素 id | null, end?: 元素 id | null}：写绑定、维护对方的 boundElements，端点吸到图形边上
//	align      {ids, align: left center right top middle bottom}（同一最外层编组的元素整体对齐）
//	distribute {ids, direction: horizontal vertical}（至少 3 个单位）
//	order      {ids, order: front back forward backward}（容器与绑定文字作为一块，文字紧跟容器）
//	group      {ids}（至少 2 个）/ ungroup {ids}（去掉最外层编组）
//	delete     {ids, hard?}：默认软删除（isDeleted），hard 为真时移出数组；容器连带文字、框架连带其中元素，连线解除绑定
//	duplicate  {ids, dx?, dy?}（默认偏移 10）：新 id、新 seed，绑定文字、框架内元素一起复制，编组 id 统一换新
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
