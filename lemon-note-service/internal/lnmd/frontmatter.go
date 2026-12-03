package lnmd

// 页面属性（docs/desktop.md §13.1）与 front matter：普通页面的属性存在 pages.props，
// 形如 {键: {"type": text|list|number|checkbox|date|datetime|tags|aliases, "value": 值}}；
// 给智能体看的增强 Markdown 与仓库文件里写成开头的 YAML front matter（与 internal/vault 的写法一致：
// aliases、tags 在前，其余按键排序；列表写成流式 [a, b]）。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// 属性类型
const (
	PropText     = "text"
	PropList     = "list"
	PropNumber   = "number"
	PropCheckbox = "checkbox"
	PropDate     = "date"
	PropDatetime = "datetime"
	PropTags     = "tags"
	PropAliases  = "aliases"
)

// ValidPropType 判断属性类型是否合法。
func ValidPropType(t string) bool {
	switch t {
	case PropText, PropList, PropNumber, PropCheckbox, PropDate, PropDatetime, PropTags, PropAliases:
		return true
	}
	return false
}

// Prop 是一个页面属性。
type Prop struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// ParseProps 解析 pages.props（普通页面）。不是这种结构的值按推断的类型包一层。
func ParseProps(raw string) map[string]Prop {
	out := map[string]Prop{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return out
	}
	for k, v := range m {
		var p Prop
		if json.Unmarshal(v, &p) == nil && ValidPropType(p.Type) {
			out[k] = p
			continue
		}
		var any0 any
		_ = json.Unmarshal(v, &any0)
		out[k] = InferProp(k, any0)
	}
	return out
}

var (
	dateRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	datetimeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}`)
)

// InferProp 按键名与值推断属性类型（front matter 读回、智能体写入时用）。
func InferProp(key string, v any) Prop {
	switch key {
	case PropTags, "tag":
		return Prop{Type: PropTags, Value: toStrings(v)}
	case PropAliases, "alias":
		return Prop{Type: PropAliases, Value: toStrings(v)}
	}
	switch x := v.(type) {
	case bool:
		return Prop{Type: PropCheckbox, Value: x}
	case int, int64, float64, json.Number:
		return Prop{Type: PropNumber, Value: x}
	case []any:
		return Prop{Type: PropList, Value: toStrings(x)}
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 {
			return Prop{Type: PropDate, Value: x.Format("2006-01-02")}
		}
		return Prop{Type: PropDatetime, Value: x.Format(time.RFC3339)}
	case string:
		if dateRe.MatchString(x) {
			return Prop{Type: PropDate, Value: x}
		}
		if datetimeRe.MatchString(x) {
			return Prop{Type: PropDatetime, Value: x}
		}
		return Prop{Type: PropText, Value: x}
	case nil:
		return Prop{Type: PropText, Value: ""}
	}
	return Prop{Type: PropText, Value: fmt.Sprint(v)}
}

func toStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s := strings.TrimSpace(fmt.Sprint(e)); s != "" && e != nil {
				out = append(out, s)
			}
		}
		return out
	case string:
		var out []string
		for _, p := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == '，' }) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	case nil:
		return []string{}
	}
	return []string{fmt.Sprint(v)}
}

// NormalizeProp 按类型规整属性值（类型不对时尽量转换）。
func NormalizeProp(p Prop) (Prop, error) {
	if !ValidPropType(p.Type) {
		return p, fmt.Errorf("未知的属性类型 %q", p.Type)
	}
	switch p.Type {
	case PropTags, PropAliases, PropList:
		vals := toStrings(p.Value)
		if p.Type == PropTags {
			for i, t := range vals {
				vals[i] = strings.TrimPrefix(t, "#")
			}
		}
		p.Value = vals
	case PropNumber:
		switch x := p.Value.(type) {
		case float64, int, int64:
		case json.Number:
			f, _ := x.Float64()
			p.Value = f
		case string:
			f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			if err != nil {
				return p, fmt.Errorf("「%s」不是数字", x)
			}
			p.Value = f
		case nil:
		default:
			return p, fmt.Errorf("数字属性的值不对")
		}
	case PropCheckbox:
		switch x := p.Value.(type) {
		case bool:
		case string:
			p.Value = x == "true" || x == "1" || x == "yes"
		default:
			p.Value = p.Value != nil
		}
	default:
		if p.Value == nil {
			p.Value = ""
		} else if _, ok := p.Value.(string); !ok {
			p.Value = fmt.Sprint(p.Value)
		}
	}
	return p, nil
}

// PropsJSON 把属性编码回 pages.props。
func PropsJSON(props map[string]Prop) string {
	if len(props) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(props)
	return string(b)
}

// PropTags 返回属性里的标签（tags 键）。
func PropTagList(props map[string]Prop) []string {
	if p, ok := props[PropTags]; ok {
		return toStrings(p.Value)
	}
	return nil
}

// PropAliasList 返回属性里的别名。
func PropAliasList(props map[string]Prop) []string {
	if p, ok := props[PropAliases]; ok {
		return toStrings(p.Value)
	}
	return nil
}

func propRank(k string) int {
	switch k {
	case PropAliases:
		return 0
	case PropTags:
		return 1
	}
	return 2
}

// RenderFrontMatter 把属性写成 YAML front matter（含首尾的 ---）。没有属性时返回空串。
func RenderFrontMatter(props map[string]Prop) string {
	if len(props) == 0 {
		return ""
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		ri, rj := propRank(keys[i]), propRank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	var b strings.Builder
	b.WriteString("---\n")
	for _, k := range keys {
		b.WriteString(yamlKey(k))
		b.WriteString(": ")
		b.WriteString(yamlValue(props[k].Value))
		b.WriteByte('\n')
	}
	b.WriteString("---\n")
	return b.String()
}

func yamlKey(k string) string {
	if k == "" || strings.ContainsAny(k, ":#{}[],&*!|>'\"%@`\n") || strings.TrimSpace(k) != k {
		return strconv.Quote(k)
	}
	return k
}

func yamlScalar(s string) string {
	if s == "" {
		return `""`
	}
	needQuote := strings.ContainsAny(s, ":#{}[],&*!|>'\"%@`\n\t") || strings.TrimSpace(s) != s ||
		strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?")
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no", "null", "~", "on", "off":
		needQuote = true
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		needQuote = true
	}
	if needQuote {
		return strconv.Quote(s)
	}
	return s
}

func yamlValue(v any) string {
	switch x := v.(type) {
	case nil:
		return `""`
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return x.String()
	case string:
		if dateRe.MatchString(x) || datetimeRe.MatchString(x) {
			return x
		}
		return yamlScalar(x)
	case []string:
		parts := make([]string, len(x))
		for i, s := range x {
			parts[i] = yamlScalar(s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []any:
		return yamlValue(toStrings(x))
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// SplitFrontMatter 拆出 Markdown 开头的 front matter（第一行必须是 ---），解析成属性。
// 没有或 YAML 写坏了时 ok 为假、body 原样返回。保留键（lemon-id、title、icon 等仓库字段）不算属性，放进 reserved。
func SplitFrontMatter(md string) (props map[string]Prop, reserved map[string]any, body string, ok bool) {
	src := strings.TrimPrefix(md, "\uFEFF")
	if !strings.HasPrefix(src, "---\n") && !strings.HasPrefix(src, "---\r\n") {
		return nil, nil, md, false
	}
	rest := src[strings.Index(src, "\n")+1:]
	end := -1
	for off := 0; off <= len(rest); {
		nl := strings.IndexByte(rest[off:], '\n')
		line := rest[off:]
		if nl >= 0 {
			line = rest[off : off+nl]
		}
		if strings.TrimRight(line, "\r ") == "---" {
			end = off
			break
		}
		if nl < 0 {
			break
		}
		off += nl + 1
	}
	if end < 0 {
		return nil, nil, md, false
	}
	yml := rest[:end]
	after := rest[end:]
	if i := strings.IndexByte(after, '\n'); i >= 0 {
		after = after[i+1:]
	} else {
		after = ""
	}
	var m yaml.Node
	if err := yaml.Unmarshal([]byte(yml), &m); err != nil {
		return nil, nil, md, false
	}
	var raw map[string]any
	if err := m.Decode(&raw); err != nil && strings.TrimSpace(yml) != "" {
		return nil, nil, md, false
	}
	props = map[string]Prop{}
	reserved = map[string]any{}
	for k, v := range raw {
		if ReservedFrontMatter[k] {
			reserved[k] = v
			continue
		}
		p, err := NormalizeProp(InferProp(k, v))
		if err != nil {
			p = Prop{Type: PropText, Value: fmt.Sprint(v)}
		}
		props[k] = p
	}
	return props, reserved, strings.TrimLeft(after, "\n"), true
}

// ReservedFrontMatter 是 front matter 里的固定字段（desktop.md §6.2），其余键都是页面属性。
var ReservedFrontMatter = map[string]bool{"lemon-id": true, "title": true, "icon": true, "cover": true, "full-width": true,
	"small-text": true, "font": true, "locked": true, "created": true, "updated": true, "template": true}
