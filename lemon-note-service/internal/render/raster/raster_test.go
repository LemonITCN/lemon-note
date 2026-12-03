package raster

import (
	"bytes"
	"image/png"
	"os"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

func sample() *scene.Scene {
	sc := scene.New(200, 120, "#ffffff")
	sc.Add(&scene.Rect{X: 10, Y: 10, W: 80, H: 40, R: 6, Fill: "#2f6fde", Stroke: "#1e1e1e", SW: 2})
	sc.Add(&scene.Line{X1: 10, Y1: 70, X2: 190, Y2: 70, Stroke: "#d44c47", SW: 3, Dash: []float64{8, 4}, Cap: "round"})
	sc.Add(&scene.Circle{CX: 150, CY: 30, R: 20, FillG: &scene.Gradient{Lin: [4]float64{130, 10, 170, 50}, Stops: []scene.Stop{{Off: 0, Color: "#2f8a5b"}, {Off: 1, Color: "#2f8a5b00"}}}})
	sc.Add(&scene.Path{D: scene.P().M(10, 110).L(60, 80).L(110, 110).D, Stroke: "#000000", SW: 4, Join: "round"})
	sc.Add(&scene.Group{Items: []scene.Item{&scene.Rect{X: 120, Y: 80, W: 100, H: 60, Fill: "#c27c0e"}}, Clip: &[4]float64{120, 80, 60, 30}, ClipR: 8, Opacity: 0.5})
	sc.Add(&scene.Text{X: 100, Y: 100, S: "柠檬 Note", Size: 14, Color: "#2b2b2a", Anchor: "middle", Baseline: "middle"})
	return sc
}

func TestDrawBasics(t *testing.T) {
	img, err := Draw(sample(), Options{Scale: 2})
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 400 || img.Bounds().Dy() != 240 {
		t.Fatalf("尺寸 %v", img.Bounds())
	}
	// 矩形内部是填充色
	if c := img.RGBAAt(100, 60); c.R != 0x2f || c.G != 0x6f || c.B != 0xde {
		t.Fatalf("填充色 %v", c)
	}
	// 背景
	if c := img.RGBAAt(395, 5); c.R != 255 || c.G != 255 {
		t.Fatalf("背景 %v", c)
	}
	// 被裁掉的部分没有画（组裁剪在 x<180 内）
	if c := img.RGBAAt(2*200-4, 2*100); c.R != 255 || c.B != 255 {
		t.Fatalf("裁剪外 %v", c)
	}
	if out := os.Getenv("LEMON_RASTER_OUT"); out != "" {
		b, _ := PNG(sample(), Options{Scale: 2})
		_ = os.WriteFile(out, b, 0o644)
	}
}

func TestIconPNG(t *testing.T) {
	b, px, err := IconPNG("search", 16, "#2b2b2a", 2)
	if err != nil || px != 32 {
		t.Fatalf("%v %d", err, px)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != 32 {
		t.Fatalf("PNG 解不开：%v", err)
	}
	// 有不透明像素
	nonEmpty := false
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
				nonEmpty = true
			}
		}
	}
	if !nonEmpty {
		t.Fatal("图标是空的")
	}
}

func TestTooLarge(t *testing.T) {
	if _, err := Draw(scene.New(100000, 100000, ""), Options{}); err == nil {
		t.Fatal("超大位图应报错")
	}
}
