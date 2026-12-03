package raster

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/icons"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// IconPNG 把图标画成 size × size（逻辑像素）、按 scale 倍放大的 PNG（render.icon_bitmap）。
// color 为空时用黑色；彩色图标用自己的颜色。不认识的名字画 page-empty（同 icons.Draw）。
func IconPNG(name string, size float64, color string, scale float64) ([]byte, int, error) {
	if size <= 0 {
		size = 16
	}
	size = min(size, 1024)
	if scale <= 0 {
		scale = 1
	}
	scale = min(scale, 8)
	if color == "" {
		color = "#000000"
	}
	sc := scene.New(size, size, "")
	sc.Add(icons.Draw(name, 0, 0, size, color)...)
	b, err := PNG(sc, Options{Scale: scale})
	px := int(float64(size*scale) + 0.999)
	return b, px, err
}
