package crdt

// 最小差异：Myers O(ND) 二分（线性空间），输出编辑脚本；随后把含叶子标记的整段插入 / 删除
// 滑动到以标记开头的位置，让「插入一个段落」落成「新标记 + 新字」，而不是把旧标记让给新段落。

const (
	opEq  = 0
	opDel = 1
	opIns = 2
)

type editOp struct {
	kind int
	i, j int // opEq：两边下标；opDel：i；opIns：j
}

type differ struct {
	a, b []int64
	out  []editOp
}

func diffScript(a, b []int64, isMkA, isMkB func(int) bool) []editOp {
	df := &differ{a: a, b: b}
	df.diff(0, len(a), 0, len(b))
	slideRuns(df.out, a, b, isMkA, isMkB)
	return df.out
}

func (df *differ) diff(aLo, aHi, bLo, bHi int) {
	for aLo < aHi && bLo < bHi && df.a[aLo] == df.b[bLo] {
		df.out = append(df.out, editOp{kind: opEq, i: aLo, j: bLo})
		aLo++
		bLo++
	}
	suf := 0
	for aHi > aLo && bHi > bLo && df.a[aHi-1] == df.b[bHi-1] {
		aHi--
		bHi--
		suf++
	}
	switch {
	case aLo == aHi:
		for j := bLo; j < bHi; j++ {
			df.out = append(df.out, editOp{kind: opIns, j: j})
		}
	case bLo == bHi:
		for i := aLo; i < aHi; i++ {
			df.out = append(df.out, editOp{kind: opDel, i: i})
		}
	default:
		x, y, ok := df.bisect(aLo, aHi, bLo, bHi)
		if !ok {
			for i := aLo; i < aHi; i++ {
				df.out = append(df.out, editOp{kind: opDel, i: i})
			}
			for j := bLo; j < bHi; j++ {
				df.out = append(df.out, editOp{kind: opIns, j: j})
			}
		} else {
			df.diff(aLo, aLo+x, bLo, bLo+y)
			df.diff(aLo+x, aHi, bLo+y, bHi)
		}
	}
	for k := 0; k < suf; k++ {
		df.out = append(df.out, editOp{kind: opEq, i: aHi + k, j: bHi + k})
	}
}

// bisect 找中间蛇的分割点（相对 aLo / bLo 的偏移）。
func (df *differ) bisect(aLo, aHi, bLo, bHi int) (int, int, bool) {
	a, b := df.a[aLo:aHi], df.b[bLo:bHi]
	n, m := len(a), len(b)
	maxD := (n + m + 1) / 2
	vOff := maxD
	vLen := 2*maxD + 2
	v1 := make([]int, vLen)
	v2 := make([]int, vLen)
	for i := range v1 {
		v1[i] = -1
		v2[i] = -1
	}
	v1[vOff+1] = 0
	v2[vOff+1] = 0
	delta := n - m
	front := delta%2 != 0
	k1s, k1e, k2s, k2e := 0, 0, 0, 0
	for d := 0; d < maxD; d++ {
		for k1 := -d + k1s; k1 <= d-k1e; k1 += 2 {
			k1o := vOff + k1
			var x1 int
			if k1 == -d || (k1 != d && v1[k1o-1] < v1[k1o+1]) {
				x1 = v1[k1o+1]
			} else {
				x1 = v1[k1o-1] + 1
			}
			y1 := x1 - k1
			for x1 < n && y1 < m && a[x1] == b[y1] {
				x1++
				y1++
			}
			v1[k1o] = x1
			if x1 > n {
				k1e += 2
			} else if y1 > m {
				k1s += 2
			} else if front {
				k2o := vOff + delta - k1
				if k2o >= 0 && k2o < vLen && v2[k2o] != -1 {
					if x1 >= n-v2[k2o] {
						return x1, y1, true
					}
				}
			}
		}
		for k2 := -d + k2s; k2 <= d-k2e; k2 += 2 {
			k2o := vOff + k2
			var x2 int
			if k2 == -d || (k2 != d && v2[k2o-1] < v2[k2o+1]) {
				x2 = v2[k2o+1]
			} else {
				x2 = v2[k2o-1] + 1
			}
			y2 := x2 - k2
			for x2 < n && y2 < m && a[n-x2-1] == b[m-y2-1] {
				x2++
				y2++
			}
			v2[k2o] = x2
			if x2 > n {
				k2e += 2
			} else if y2 > m {
				k2s += 2
			} else if !front {
				k1o := vOff + delta - k2
				if k1o >= 0 && k1o < vLen && v1[k1o] != -1 {
					x1 := v1[k1o]
					y1 := vOff + x1 - k1o
					if x1 >= n-x2 {
						return x1, y1, true
					}
				}
			}
		}
	}
	return 0, 0, false
}

// slideRuns 处理只含插入（或只含删除）、夹在相等项之间、且含叶子标记的一段：在所有等价位置
// （段前的相等项与段尾同签名时可整体左移，反之可右移）里选得分最高的——以标记开头得 2 分，
// 段后紧跟标记或序列结尾得 1 分；同分取离原位置最近的。这样插入段落 = 新标记 + 新字，删除段落 =
// 删掉它自己的标记，相邻段落各自的标记留给各自的内容。
func slideRuns(ops []editOp, a, b []int64, isMkA, isMkB func(int) bool) {
	for s := 0; s < len(ops); {
		k := ops[s].kind
		if k == opEq {
			s++
			continue
		}
		e := s
		for e < len(ops) && ops[e].kind == k {
			e++
		}
		if (s > 0 && ops[s-1].kind != opEq) || (e < len(ops) && ops[e].kind != opEq) {
			s = e
			continue
		}
		sl := &slider{ops: ops, k: k}
		if k == opIns {
			sl.sig, sl.isMk = b, isMkB
		} else {
			sl.sig, sl.isMk = a, isMkA
		}
		hasMk := false
		for t := s; t < e; t++ {
			if sl.isMk(sl.idx(ops[t])) {
				hasMk = true
				break
			}
		}
		if !hasMk {
			s = e
			continue
		}
		ls, le := s, e
		left := 0
		for left < 64 && sl.left(&ls, &le) {
			left++
		}
		best, bestScore, bestDist := 0, -1, 1<<30
		for pos := -left; ; pos++ {
			sc := sl.score(ls, le)
			d := pos
			if d < 0 {
				d = -d
			}
			if sc > bestScore || (sc == bestScore && d < bestDist) {
				best, bestScore, bestDist = pos, sc, d
			}
			if pos >= 64 || !sl.right(&ls, &le) {
				for p := pos; p > best; p-- {
					sl.left(&ls, &le)
				}
				break
			}
		}
		s = le
	}
}

type slider struct {
	ops  []editOp
	k    int
	sig  []int64
	isMk func(int) bool
}

func (sl *slider) idx(op editOp) int {
	if sl.k == opIns {
		return op.j
	}
	return op.i
}

func (sl *slider) set(op *editOp, v int) {
	if sl.k == opIns {
		op.j = v
	} else {
		op.i = v
	}
}

func (sl *slider) score(ls, le int) int {
	sc := 0
	if sl.isMk(sl.idx(sl.ops[ls])) {
		sc += 2
	}
	if nx := sl.idx(sl.ops[le-1]) + 1; nx >= len(sl.sig) || sl.isMk(nx) {
		sc++
	}
	return sc
}

// left 把段整体左移一位：相等项 (x, prev) 变成 (x, last)。
func (sl *slider) left(ls, le *int) bool {
	ops := sl.ops
	if *ls == 0 || ops[*ls-1].kind != opEq {
		return false
	}
	first, last := sl.idx(ops[*ls]), sl.idx(ops[*le-1])
	prev := sl.idx(ops[*ls-1])
	if prev != first-1 || sl.sig[prev] != sl.sig[last] {
		return false
	}
	eq := ops[*ls-1]
	for t := *le - 1; t >= *ls; t-- {
		sl.set(&ops[t], sl.idx(ops[t])-1)
	}
	sl.set(&eq, last)
	copy(ops[*ls-1:*le-1], ops[*ls:*le])
	ops[*le-1] = eq
	*ls--
	*le--
	return true
}

// right 把段整体右移一位。
func (sl *slider) right(ls, le *int) bool {
	ops := sl.ops
	if *le >= len(ops) || ops[*le].kind != opEq {
		return false
	}
	first, last := sl.idx(ops[*ls]), sl.idx(ops[*le-1])
	nx := sl.idx(ops[*le])
	if nx != last+1 || sl.sig[nx] != sl.sig[first] {
		return false
	}
	eq := ops[*le]
	for t := *ls; t < *le; t++ {
		sl.set(&ops[t], sl.idx(ops[t])+1)
	}
	sl.set(&eq, first)
	copy(ops[*ls+1:*le+1], ops[*ls:*le])
	ops[*ls] = eq
	*ls++
	*le++
	return true
}
