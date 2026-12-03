package raster

import (
	"image"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

// sink 是路径的接收方（vector.Rasterizer 的同名方法）。
type sink interface {
	MoveTo(x, y float32)
	LineTo(x, y float32)
	QuadTo(x1, y1, x, y float32)
	CubeTo(x1, y1, x2, y2, x, y float32)
	ClosePath()
}

// rec 先记下设备坐标的路径与外框，画的时候只按外框大小建扫描器（整张图大小的扫描器每次要几十 MB）。
type rec struct {
	ops            []recOp
	x0, y0, x1, y1 float32
	any            bool
}

type recOp struct {
	k byte
	v [6]float32
}

func newRec() *rec { return &rec{} }

func (r *rec) pt(x, y float32) {
	if !r.any {
		r.x0, r.y0, r.x1, r.y1, r.any = x, y, x, y, true
		return
	}
	r.x0, r.y0 = min(r.x0, x), min(r.y0, y)
	r.x1, r.y1 = max(r.x1, x), max(r.y1, y)
}

func (r *rec) MoveTo(x, y float32) {
	r.pt(x, y)
	r.ops = append(r.ops, recOp{k: 'M', v: [6]float32{x, y}})
}
func (r *rec) LineTo(x, y float32) {
	r.pt(x, y)
	r.ops = append(r.ops, recOp{k: 'L', v: [6]float32{x, y}})
}
func (r *rec) QuadTo(x1, y1, x, y float32) {
	r.pt(x1, y1)
	r.pt(x, y)
	r.ops = append(r.ops, recOp{k: 'Q', v: [6]float32{x1, y1, x, y}})
}
func (r *rec) CubeTo(x1, y1, x2, y2, x, y float32) {
	r.pt(x1, y1)
	r.pt(x2, y2)
	r.pt(x, y)
	r.ops = append(r.ops, recOp{k: 'C', v: [6]float32{x1, y1, x2, y2, x, y}})
}
func (r *rec) ClosePath() { r.ops = append(r.ops, recOp{k: 'Z'}) }

// draw 把记下的路径按非零环绕抗锯齿画到 dst 的 bounds 范围内（src 按绝对坐标取色）。
func (r *rec) draw(dst draw.Image, bounds image.Rectangle, src image.Image, op draw.Op) {
	if !r.any || len(r.ops) == 0 {
		return
	}
	box := image.Rect(int(math.Floor(float64(r.x0)))-1, int(math.Floor(float64(r.y0)))-1,
		int(math.Ceil(float64(r.x1)))+1, int(math.Ceil(float64(r.y1)))+1).Intersect(bounds)
	if box.Empty() {
		return
	}
	ox, oy := float32(box.Min.X), float32(box.Min.Y)
	z := vector.NewRasterizer(box.Dx(), box.Dy())
	z.DrawOp = op
	open := false
	for _, o := range r.ops {
		switch o.k {
		case 'M':
			if open {
				z.ClosePath()
			}
			z.MoveTo(o.v[0]-ox, o.v[1]-oy)
			open = true
		case 'L':
			z.LineTo(o.v[0]-ox, o.v[1]-oy)
		case 'Q':
			z.QuadTo(o.v[0]-ox, o.v[1]-oy, o.v[2]-ox, o.v[3]-oy)
		case 'C':
			z.CubeTo(o.v[0]-ox, o.v[1]-oy, o.v[2]-ox, o.v[3]-oy, o.v[4]-ox, o.v[5]-oy)
		case 'Z':
			if open {
				z.ClosePath()
				open = false
			}
		}
	}
	if open {
		z.ClosePath()
	}
	z.Draw(dst, box, src, box.Min)
}
