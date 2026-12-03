package render

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// 跨架构逐位一致（docs/desktop.md §12.11）的写法检查：
//  1. 公共引擎的非测试代码里，每个非常量的浮点乘法结果都要包一层显式转换 float64(a*b)（或 float32），阻止编译器在 arm64 等
//     有乘加指令的架构上把它和相邻的加减融合成 FMA（amd64 不融合，结果末位会不同）；
//  2. 不能直接用 math 包里与架构有关的初等函数（Sin、Cos、Exp、Log、Pow、Hypot、Atan2…），改用 render/fmath。
func TestCrossArchDeterminismRules(t *testing.T) {
	var dirs []string
	_ = filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || strings.HasSuffix(p, "icons/gen") {
				return filepath.SkipDir
			}
			dirs = append(dirs, p)
		}
		return nil
	})
	banned := regexp.MustCompile(`\bmath\.(Sin|Cos|Sincos|Tan|Asin|Acos|Atan|Atan2|Exp|Exp2|Expm1|Log|Log10|Log2|Log1p|Pow|Hypot|Cbrt|Sinh|Cosh|Tanh|Asinh|Acosh|Atanh|Erf|Erfc|Gamma|Lgamma|J0|J1|Y0|Y1|FMA)\(`)
	var bad []string
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "source", nil) // 共用一个，依赖只类型检查一次
	for _, dir := range dirs {
		pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pkgs {
			var files []*ast.File
			for name, f := range p.Files {
				if isIgnored(f) {
					continue
				}
				if !strings.HasSuffix(dir, "fmath") {
					src, _ := os.ReadFile(name)
					for _, m := range banned.FindAllIndex(src, -1) {
						bad = append(bad, fset.Position(f.FileStart+token.Pos(m[0])).String()+"：用 fmath 代替 "+string(src[m[0]:m[1]-1]))
					}
				}
				files = append(files, f)
			}
			if len(files) == 0 {
				continue
			}
			conf := types.Config{Importer: imp, Error: func(error) {}}
			info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
			_, _ = conf.Check(p.Name, fset, files, info)
			for _, f := range files {
				var stack []ast.Node
				ast.Inspect(f, func(n ast.Node) bool {
					if n == nil {
						stack = stack[:len(stack)-1]
						return false
					}
					defer func() { stack = append(stack, n) }()
					be, ok := n.(*ast.BinaryExpr)
					if !ok || be.Op != token.MUL {
						return true
					}
					tv, ok := info.Types[be]
					if !ok || tv.Value != nil || tv.Type == nil {
						return true
					}
					b, ok := tv.Type.Underlying().(*types.Basic)
					if !ok || b.Info()&types.IsFloat == 0 || b.Info()&types.IsUntyped != 0 {
						return true
					}
					if len(stack) > 0 {
						parent := stack[len(stack)-1]
						if c, ok := parent.(*ast.CallExpr); ok && len(c.Args) == 1 {
							if tvf, ok := info.Types[c.Fun]; ok && tvf.IsType() {
								return true
							}
						}
					}
					bad = append(bad, fset.Position(be.Pos()).String()+"：浮点乘法要写成 float64(…) 阻止乘加融合")
					return true
				})
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		if len(bad) > 30 {
			bad = append(bad[:30], "……")
		}
		t.Fatalf("违反跨架构确定性写法（docs/desktop.md §12.11）：\n%s", strings.Join(bad, "\n"))
	}
}

func isIgnored(f *ast.File) bool {
	for _, cg := range f.Comments {
		if cg.Pos() > f.Package {
			break
		}
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "//go:build") && strings.Contains(c.Text, "ignore") {
				return true
			}
		}
	}
	return false
}
