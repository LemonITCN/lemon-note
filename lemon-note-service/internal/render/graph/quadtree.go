package graph

import "math"

// quadTree 是 Barnes–Hut 四叉树：每个内部格子记录总权重与加权重心，远处的格子当作一个质点算斥力。
// 节点按数组存放（不分配大量小对象），每次迭代重建。
type quadTree struct {
	cells []qcell
	x, y  []float64
	w     []float64
	stack []int
}

type qcell struct {
	x0, y0, size float64
	mass         float64
	cx, cy       float64
	child        [4]int32 // 子格下标，0 = 没有（0 号是根，不会是子格）
	leaf         int32    // 叶子里的第一个点，-1 = 没有
	next         []int32  // 同一位置重合的其他点
}

const maxDepth = 48

func (q *quadTree) build(x, y, w []float64) {
	q.x, q.y, q.w = x, y, w
	q.cells = q.cells[:0]
	if len(x) == 0 {
		return
	}
	x0, y0, x1, y1 := x[0], y[0], x[0], y[0]
	for i := range x {
		x0, y0 = math.Min(x0, x[i]), math.Min(y0, y[i])
		x1, y1 = math.Max(x1, x[i]), math.Max(y1, y[i])
	}
	size := math.Max(x1-x0, y1-y0) + 1
	q.cells = append(q.cells, qcell{x0: x0, y0: y0, size: size, leaf: -1})
	for i := range x {
		q.insert(0, int32(i), 0)
	}
	q.accumulate(0)
}

func (q *quadTree) quad(c int, px, py float64) int {
	h := q.cells[c].size / 2
	k := 0
	if px >= q.cells[c].x0+h {
		k |= 1
	}
	if py >= q.cells[c].y0+h {
		k |= 2
	}
	return k
}

func (q *quadTree) childCell(c, k int) int {
	if ch := q.cells[c].child[k]; ch != 0 {
		return int(ch)
	}
	h := q.cells[c].size / 2
	nx, ny := q.cells[c].x0, q.cells[c].y0
	if k&1 != 0 {
		nx += h
	}
	if k&2 != 0 {
		ny += h
	}
	q.cells = append(q.cells, qcell{x0: nx, y0: ny, size: h, leaf: -1})
	id := len(q.cells) - 1
	q.cells[c].child[k] = int32(id)
	return id
}

func (q *quadTree) isLeaf(c int) bool {
	ch := q.cells[c].child
	return ch[0] == 0 && ch[1] == 0 && ch[2] == 0 && ch[3] == 0
}

func (q *quadTree) insert(c int, i int32, depth int) {
	for {
		cell := &q.cells[c]
		if q.isLeaf(c) {
			if cell.leaf < 0 {
				cell.leaf = i
				return
			}
			j := cell.leaf
			if depth >= maxDepth || (q.x[j] == q.x[i] && q.y[j] == q.y[i]) {
				cell.next = append(cell.next, i)
				return
			}
			// 拆开：原来的点与它的重合点下放
			old := cell.leaf
			oldNext := cell.next
			cell.leaf = -1
			cell.next = nil
			k := q.quad(c, q.x[old], q.y[old])
			ch := q.childCell(c, k)
			q.cells[ch].leaf = old
			q.cells[ch].next = oldNext
		}
		k := q.quad(c, q.x[i], q.y[i])
		c = q.childCell(c, k)
		depth++
	}
}

func (q *quadTree) accumulate(c int) {
	cell := &q.cells[c]
	if q.isLeaf(c) {
		if cell.leaf < 0 {
			return
		}
		m := q.w[cell.leaf]
		cell.cx, cell.cy = q.x[cell.leaf], q.y[cell.leaf]
		for _, j := range cell.next {
			m += q.w[j]
		}
		cell.mass = m
		return
	}
	var m, sx, sy float64
	for k := 0; k < 4; k++ {
		ch := int(q.cells[c].child[k])
		if ch == 0 {
			continue
		}
		q.accumulate(ch)
		cm := q.cells[ch].mass
		m += cm
		sx += float64(q.cells[ch].cx * cm)
		sy += float64(q.cells[ch].cy * cm)
	}
	cell = &q.cells[c]
	cell.mass = m
	if m > 0 {
		cell.cx, cell.cy = sx/m, sy/m
	}
}

// force 算节点 i 受到的斥力（速度增量）。strength 已乘 alpha；同 d3：Δv = -strength·m·d / l²（l² 下限 1）。
func (q *quadTree) force(i int, px, py, strength float64, jiggle func() float64) (float64, float64) {
	if len(q.cells) == 0 {
		return 0, 0
	}
	var ax, ay float64
	stack := append(q.stack[:0], 0)
	defer func() { q.stack = stack[:0] }()
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		cell := &q.cells[c]
		if cell.mass == 0 {
			continue
		}
		dx, dy := cell.cx-px, cell.cy-py
		l2 := float64(dx*dx) + float64(dy*dy)
		leaf := q.isLeaf(c)
		if !leaf && float64(cell.size*cell.size)/thetaBH/thetaBH < l2 {
			if l2 < 1 {
				l2 = math.Sqrt(l2)
			}
			ax -= float64(float64(dx*strength)*cell.mass) / l2
			ay -= float64(float64(dy*strength)*cell.mass) / l2
			continue
		}
		if !leaf {
			for k := 0; k < 4; k++ {
				if ch := cell.child[k]; ch != 0 {
					stack = append(stack, int(ch))
				}
			}
			continue
		}
		for k := -1; k < len(cell.next); k++ {
			j := cell.leaf
			if k >= 0 {
				j = cell.next[k]
			}
			if int(j) == i {
				continue
			}
			dx, dy := q.x[j]-px, q.y[j]-py
			if dx == 0 {
				dx = jiggle()
			}
			if dy == 0 {
				dy = jiggle()
			}
			l2 := float64(dx*dx) + float64(dy*dy)
			if l2 < 1 {
				l2 = math.Sqrt(l2)
			}
			ax -= float64(float64(dx*strength)*q.w[j]) / l2
			ay -= float64(float64(dy*strength)*q.w[j]) / l2
		}
	}
	return ax, ay
}
