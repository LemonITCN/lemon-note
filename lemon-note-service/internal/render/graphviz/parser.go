package graphviz

import (
	"strconv"
	"strings"
)

// attrs 是属性表。值保留原文；HTML 字符串的值前面加 htmlMark 以区分。
type attrs map[string]string

// htmlMark 标记 HTML 字符串的属性值（<…> 写法）。
const htmlMark = "\x00html:"

func (a attrs) clone() attrs {
	out := make(attrs, len(a))
	for k, v := range a {
		out[k] = v
	}
	return out
}

// graph 是解析后的整张图。
type graph struct {
	strict, directed bool
	name             string
	root             *subgraph
	nodes            []*node
	nodeIdx          map[string]*node
	edges            []*edge
	subs             []*subgraph // 全部子图（不含根），按出现顺序
	edgeKey          map[[2]*node]*edge
}

// subgraph 是子图（根图也用它表示）。
type subgraph struct {
	name     string
	anon     bool
	parent   *subgraph
	children []*subgraph
	attr     attrs // 图属性（创建时继承父图当时的值）
	nodeDef  attrs
	edgeDef  attrs
	members  []*node // 直接或间接出现在这个子图里的节点（按出现顺序，不重复）
	memSet   map[*node]bool
	line     int
}

// isCluster 名字以 cluster 开头的子图画框（Graphviz 的约定，大小写敏感；cluster=true 属性同样算）。
func (s *subgraph) isCluster() bool {
	if s.parent == nil {
		return false
	}
	return strings.HasPrefix(s.name, "cluster") || isTrue(s.attr["cluster"])
}

// clusterOf 是最近的画框子图（自己或祖先），没有返回 nil。
func (s *subgraph) clusterOf() *subgraph {
	for c := s; c != nil; c = c.parent {
		if c.isCluster() {
			return c
		}
	}
	return nil
}

func (s *subgraph) addMember(n *node) {
	for c := s; c != nil; c = c.parent {
		if c.memSet[n] {
			continue
		}
		c.memSet[n] = true
		c.members = append(c.members, n)
	}
}

// node 是节点。
type node struct {
	name    string
	attr    attrs
	cluster *subgraph // 所在的最内层画框子图
	line    int
	idx     int
}

// edge 是连线。
type edge struct {
	tail, head         *node
	tailPort, headPort string
	attr               attrs
	line               int
	idx                int
}

type parser struct {
	lx   *lexer
	tok  token
	peek *token
	g    *graph
	anon int
}

// parse 解析 DOT 代码。
func parse(src string) (*graph, *Error) {
	p := &parser{lx: newLexer(src)}
	p.advance()
	g, err := p.graph()
	if err != nil {
		return nil, err
	}
	return g, nil
}

func (p *parser) advance() {
	if p.peek != nil {
		p.tok = *p.peek
		p.peek = nil
		return
	}
	p.tok = p.lx.next()
}

func (p *parser) lookahead() token {
	if p.peek == nil {
		t := p.lx.next()
		p.peek = &t
	}
	return *p.peek
}

// errHere 报告当前词法单元处的语法错误（词法错误优先）。
func (p *parser) errHere(want string) *Error {
	if p.lx.err != nil {
		return p.lx.err
	}
	msg := "语法错误：意外的 " + tokenText(p.tok)
	if want != "" {
		msg += "，应为 " + want
	}
	return &Error{Line: p.tok.line, Message: msg}
}

func (p *parser) isKeyword(kw string) bool {
	return p.tok.kind == tID && p.tok.id == idPlain && strings.EqualFold(p.tok.s, kw)
}

func (p *parser) graph() (*graph, *Error) {
	g := &graph{nodeIdx: map[string]*node{}, edgeKey: map[[2]*node]*edge{}}
	p.g = g
	if p.tok.kind == tEOF {
		if p.lx.err != nil {
			return nil, p.lx.err
		}
		return nil, &Error{Line: max(1, p.tok.line), Message: "图的代码为空"}
	}
	if p.isKeyword("strict") {
		g.strict = true
		p.advance()
	}
	switch {
	case p.isKeyword("digraph"):
		g.directed = true
	case p.isKeyword("graph"):
	default:
		return nil, p.errHere("graph 或 digraph")
	}
	p.advance()
	root := &subgraph{attr: attrs{}, nodeDef: attrs{}, edgeDef: attrs{}, memSet: map[*node]bool{}, line: p.tok.line}
	g.root = root
	if p.tok.kind == tID {
		id, err := p.id()
		if err != nil {
			return nil, err
		}
		g.name = id
		root.name = id
	}
	if p.tok.kind != tLBrace {
		return nil, p.errHere("'{'")
	}
	p.advance()
	if err := p.stmtList(root); err != nil {
		return nil, err
	}
	if p.tok.kind != tRBrace {
		return nil, p.errHere("'}'")
	}
	p.advance()
	if p.tok.kind != tEOF || p.lx.err != nil {
		if p.lx.err != nil {
			return nil, p.lx.err
		}
		// Graphviz 允许一个文件里有多张图，只画第一张；这里同样忽略后面的内容
	}
	return g, nil
}

// id 读一个 ID（含 "a" + "b" 拼接）。HTML 字符串返回带 htmlMark 前缀的值。
func (p *parser) id() (string, *Error) {
	if p.tok.kind != tID {
		return "", p.errHere("标识符")
	}
	t := p.tok
	p.advance()
	if t.id == idHTML {
		return htmlMark + t.s, nil
	}
	s := t.s
	if t.id == idQuoted {
		for p.tok.kind == tPlus {
			p.advance()
			if p.tok.kind != tID || p.tok.id != idQuoted {
				return "", p.errHere("双引号字符串")
			}
			s += p.tok.s
			p.advance()
		}
	}
	return s, nil
}

func (p *parser) stmtList(sg *subgraph) *Error {
	for {
		if p.lx.err != nil {
			return p.lx.err
		}
		switch p.tok.kind {
		case tRBrace, tEOF:
			return nil
		case tSemi:
			p.advance()
			continue
		}
		if err := p.stmt(sg); err != nil {
			return err
		}
		if p.tok.kind == tSemi {
			p.advance()
		}
	}
}

func (p *parser) stmt(sg *subgraph) *Error {
	switch {
	case p.isKeyword("graph") || p.isKeyword("node") || p.isKeyword("edge"):
		kw := strings.ToLower(p.tok.s)
		if la := p.lookahead(); la.kind == tLBrack {
			p.advance()
			a, err := p.attrList()
			if err != nil {
				return err
			}
			switch kw {
			case "graph":
				for k, v := range a {
					sg.attr[k] = v
				}
			case "node":
				for k, v := range a {
					sg.nodeDef[k] = v
				}
			case "edge":
				for k, v := range a {
					sg.edgeDef[k] = v
				}
			}
			return nil
		} else if kw == "graph" || kw == "node" || kw == "edge" {
			// graph / node / edge 是关键字，不能单独当节点名
			p.advance()
			return p.errHere("'['")
		}
	case p.tok.kind == tLBrace || p.isKeyword("subgraph"):
		sub, err := p.subgraph(sg)
		if err != nil {
			return err
		}
		if p.tok.kind == tEdgeD || p.tok.kind == tEdgeU {
			return p.edgeStmt(sg, operand{sub: sub})
		}
		return nil
	case p.tok.kind == tID:
		line := p.tok.line
		name, err := p.id()
		if err != nil {
			return err
		}
		if p.tok.kind == tEq {
			p.advance()
			v, err := p.id()
			if err != nil {
				return err
			}
			sg.attr[name] = v
			return nil
		}
		port, err := p.port()
		if err != nil {
			return err
		}
		if p.tok.kind == tEdgeD || p.tok.kind == tEdgeU {
			return p.edgeStmt(sg, operand{name: name, port: port, line: line})
		}
		n := p.g.getNode(sg, name, line)
		if p.tok.kind == tLBrack {
			a, err := p.attrList()
			if err != nil {
				return err
			}
			for k, v := range a {
				n.attr[k] = v
			}
		}
		return nil
	}
	return p.errHere("语句")
}

// port 读端口 :port[:compass]。
func (p *parser) port() (string, *Error) {
	if p.tok.kind != tColon {
		return "", nil
	}
	p.advance()
	a, err := p.id()
	if err != nil {
		return "", err
	}
	if p.tok.kind == tColon {
		p.advance()
		b, err := p.id()
		if err != nil {
			return "", err
		}
		return a + ":" + b, nil
	}
	return a, nil
}

func (p *parser) attrList() (attrs, *Error) {
	a := attrs{}
	for p.tok.kind == tLBrack {
		p.advance()
		for p.tok.kind != tRBrack {
			if p.tok.kind != tID {
				return nil, p.errHere("属性名或 ']'")
			}
			k, err := p.id()
			if err != nil {
				return nil, err
			}
			if p.tok.kind != tEq {
				// Graphviz 允许只写属性名（值为 true）
				a[k] = "true"
			} else {
				p.advance()
				v, err := p.id()
				if err != nil {
					return nil, err
				}
				a[k] = v
			}
			if p.tok.kind == tComma || p.tok.kind == tSemi {
				p.advance()
			}
		}
		p.advance()
	}
	return a, nil
}

func (p *parser) subgraph(parent *subgraph) (*subgraph, *Error) {
	line := p.tok.line
	name := ""
	named := false
	if p.isKeyword("subgraph") {
		p.advance()
		if p.tok.kind == tID {
			n, err := p.id()
			if err != nil {
				return nil, err
			}
			name, named = n, true
		}
	}
	var sg *subgraph
	if named {
		// 同名子图再次出现时接着往里加
		for _, s := range p.g.subs {
			if s.name == name && !s.anon {
				sg = s
				break
			}
		}
	}
	if sg == nil {
		if !named {
			p.anon++
			name = "\x00anon" + strconv.Itoa(p.anon)
		}
		sg = &subgraph{name: name, anon: !named, parent: parent, attr: parent.attr.clone(),
			nodeDef: parent.nodeDef.clone(), edgeDef: parent.edgeDef.clone(), memSet: map[*node]bool{}, line: line}
		// 根图的 layout 类属性不往下传，避免子图误判
		parent.children = append(parent.children, sg)
		p.g.subs = append(p.g.subs, sg)
	}
	if p.tok.kind != tLBrace {
		if named {
			// "subgraph x" 单独引用已有子图
			return sg, nil
		}
		return nil, p.errHere("'{'")
	}
	p.advance()
	if err := p.stmtList(sg); err != nil {
		return nil, err
	}
	if p.tok.kind != tRBrace {
		return nil, p.errHere("'}'")
	}
	p.advance()
	return sg, nil
}

type operand struct {
	name, port string
	line       int
	sub        *subgraph
}

func (p *parser) edgeStmt(sg *subgraph, first operand) *Error {
	ops := []operand{first}
	line := p.tok.line
	for p.tok.kind == tEdgeD || p.tok.kind == tEdgeU {
		if (p.tok.kind == tEdgeD) != p.g.directed {
			if p.g.directed {
				return &Error{Line: p.tok.line, Message: "有向图（digraph）里的连线要写 ->"}
			}
			return &Error{Line: p.tok.line, Message: "无向图（graph）里的连线要写 --"}
		}
		p.advance()
		switch {
		case p.tok.kind == tLBrace || p.isKeyword("subgraph"):
			sub, err := p.subgraph(sg)
			if err != nil {
				return err
			}
			ops = append(ops, operand{sub: sub})
		case p.tok.kind == tID:
			l := p.tok.line
			name, err := p.id()
			if err != nil {
				return err
			}
			port, err := p.port()
			if err != nil {
				return err
			}
			ops = append(ops, operand{name: name, port: port, line: l})
		default:
			return p.errHere("节点名或子图")
		}
	}
	var a attrs
	if p.tok.kind == tLBrack {
		var err *Error
		a, err = p.attrList()
		if err != nil {
			return err
		}
	}
	// 先建出全部节点（按书写顺序）
	ends := make([][]*node, len(ops))
	for i, op := range ops {
		if op.sub != nil {
			ends[i] = op.sub.members
			continue
		}
		ends[i] = []*node{p.g.getNode(sg, op.name, op.line)}
	}
	for i := 0; i+1 < len(ops); i++ {
		for _, t := range ends[i] {
			for _, h := range ends[i+1] {
				ea := sg.edgeDef.clone()
				for k, v := range a {
					ea[k] = v
				}
				tp, hp := "", ""
				if ops[i].sub == nil {
					tp = ops[i].port
				}
				if ops[i+1].sub == nil {
					hp = ops[i+1].port
				}
				if v, ok := ea["tailport"]; ok && tp == "" {
					tp = v
				}
				if v, ok := ea["headport"]; ok && hp == "" {
					hp = v
				}
				p.g.addEdge(t, h, tp, hp, ea, line)
			}
		}
	}
	return nil
}

func (g *graph) getNode(sg *subgraph, name string, line int) *node {
	n, ok := g.nodeIdx[name]
	if !ok {
		n = &node{name: name, attr: sg.nodeDef.clone(), line: line, idx: len(g.nodes)}
		g.nodeIdx[name] = n
		g.nodes = append(g.nodes, n)
	}
	sg.addMember(n)
	if c := sg.clusterOf(); c != nil {
		// 节点落在最深的画框子图里（已在别的不相干子图里时保持第一次的）
		if n.cluster == nil || isAncestorSub(n.cluster, c) {
			n.cluster = c
		}
	}
	return n
}

func isAncestorSub(a, b *subgraph) bool {
	for c := b.parent; c != nil; c = c.parent {
		if c == a {
			return true
		}
	}
	return false
}

func (g *graph) addEdge(t, h *node, tp, hp string, a attrs, line int) {
	if g.strict {
		k := [2]*node{t, h}
		if !g.directed && t.idx > h.idx {
			k = [2]*node{h, t}
		}
		if old, ok := g.edgeKey[k]; ok {
			for kk, v := range a {
				old.attr[kk] = v
			}
			return
		}
		e := &edge{tail: t, head: h, tailPort: tp, headPort: hp, attr: a, line: line, idx: len(g.edges)}
		g.edgeKey[k] = e
		g.edges = append(g.edges, e)
		return
	}
	g.edges = append(g.edges, &edge{tail: t, head: h, tailPort: tp, headPort: hp, attr: a, line: line, idx: len(g.edges)})
}

// ---------- 属性取值 ----------

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "1", "on":
		return true
	}
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n != 0 {
		return true
	}
	return false
}

func isFalse(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "false", "no", "0", "off":
		return true
	}
	return false
}

// num 解析数值属性，不合法时返回 def。
func num(v string, def float64) float64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f != f {
		// 可能是 "1.2,3" 之类的点：取第一个
		if i := strings.IndexAny(v, ", "); i > 0 {
			if f, err = strconv.ParseFloat(v[:i], 64); err == nil {
				return f
			}
		}
		return def
	}
	return f
}

// plainValue 去掉 HTML 标记前缀（不需要区分 HTML 的属性用）。
func plainValue(v string) string {
	return strings.TrimPrefix(v, htmlMark)
}
