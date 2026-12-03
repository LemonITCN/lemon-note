package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// api（docs/desktop.md §4.2、§4.3）：调用工作区的 REST 接口（就是网页版用的那一套）。
// 本地仓库交给该仓库的引擎（进程内调用，本机所有者免登录）；云端工作区按路径前缀分流到副本引擎或直连服务器。

const maxAPIBody = 256 << 20

// 不允许界面覆盖的请求头（身份、来源、连接相关由核心决定）。
var blockedHeaders = map[string]bool{
	"Host": true, "Cookie": true, "Origin": true, "Referer": true, "X-Csrf-Token": true, "X-Lemon-Conn": true,
	"Content-Length": true, "Transfer-Encoding": true, "Connection": true, "Upgrade": true, "Te": true, "Trailer": true,
	"Authorization": true, "Proxy-Authorization": true, "X-Forwarded-For": true, "X-Forwarded-Proto": true, "X-Forwarded-Host": true,
	"X-Real-Ip": true, "Content-Type": true,
}

// apiURL 校验路径（只能是 /api/... 的相对路径，不能有 . / .. 段）并拼上查询参数。
func apiURL(base, p string, query url.Values) (string, error) {
	if !strings.HasPrefix(p, "/api/") {
		return "", badRequest("path 必须以 /api/ 开头")
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || strings.Contains(p, "\\") {
		return "", badRequest("path 不正确")
	}
	if strings.Contains(u.Path, "//") {
		return "", badRequest("path 不正确")
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return "", badRequest("path 不能包含 . 或 .. 段")
		}
	}
	q := u.Query()
	for k, vs := range query {
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	out := base + u.EscapedPath()
	if enc := q.Encode(); enc != "" {
		out += "?" + enc
	}
	return out, nil
}

// queryValues 把 {"k": 值} 转成查询参数：字符串、数字、布尔原样，数组展开为多个同名参数，null 忽略。
func queryValues(m map[string]any) (url.Values, error) {
	q := url.Values{}
	var add func(k string, v any) error
	add = func(k string, v any) error {
		switch x := v.(type) {
		case nil:
		case string:
			q.Add(k, x)
		case json.Number:
			q.Add(k, x.String())
		case float64:
			q.Add(k, strconv.FormatFloat(x, 'f', -1, 64))
		case bool:
			q.Add(k, strconv.FormatBool(x))
		case []any:
			for _, e := range x {
				if _, nested := e.([]any); nested {
					return badRequest("query.%s 不能是嵌套数组", k)
				}
				if err := add(k, e); err != nil {
					return err
				}
			}
		default:
			return badRequest("query.%s 只能是字符串、数字、布尔或它们的数组", k)
		}
		return nil
	}
	for k, v := range m {
		if err := add(k, v); err != nil {
			return nil, err
		}
	}
	return q, nil
}

// bodyValue 响应体：JSON 时原样（解析后的值），空为 null，文本为 {"$text": …}，非 UTF-8 为 {"$base64": …}。
func bodyValue(h http.Header, data []byte) json.RawMessage {
	if len(bytes.TrimSpace(data)) == 0 {
		return json.RawMessage("null")
	}
	if strings.Contains(strings.ToLower(h.Get("Content-Type")), "json") && json.Valid(data) {
		return json.RawMessage(data)
	}
	var v any
	if utf8.Valid(data) {
		v = map[string]string{"$text": string(data)}
	} else {
		v = map[string]string{"$base64": base64.StdEncoding.EncodeToString(data)}
	}
	b, _ := json.Marshal(v)
	return b
}

// 返回给界面的响应头（只挑有用的几个，不含 Set-Cookie 等）。
var returnedHeaders = []string{"Content-Type", "Content-Disposition", "Content-Length", "ETag", "Last-Modified", "Retry-After"}

func pickHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for _, k := range returnedHeaders {
		if v := h.Get(k); v != "" {
			out[strings.ToLower(k)] = v
		}
	}
	return out
}

// httpErrorOf 把服务端错误体 {"error":{"code","message","extra"}} 转成 RPC 错误（带 status）。
func httpErrorOf(status int, data []byte) *Error {
	var eb struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Extra   any    `json:"extra"`
		} `json:"error"`
	}
	e := &Error{Status: status}
	if json.Unmarshal(data, &eb) == nil && eb.Error != nil && eb.Error.Code != "" {
		e.Code, e.Message, e.Extra = eb.Error.Code, eb.Error.Message, eb.Error.Extra
	} else {
		e.Code = fmt.Sprintf("http_%d", status)
		e.Message = http.StatusText(status)
		if t := strings.TrimSpace(string(data)); t != "" && utf8.ValidString(t) && len(t) < 300 {
			e.Message += "：" + t
		}
	}
	return e
}

type apiParams struct {
	WS        string            `json:"ws"`
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Query     map[string]any    `json:"query"`
	Body      json.RawMessage   `json:"body"`
	Headers   map[string]string `json:"headers"`
	TimeoutMS int64             `json:"timeout_ms"`
	Via       string            `json:"via"` // auto | local | server
}

type apiResult struct {
	Status  int               `json:"status"`
	Body    json.RawMessage   `json:"body"`
	Headers map[string]string `json:"headers,omitempty"`
}

var allowedMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true}

// apiCall 是一次 api 调用的规范化参数。
type apiCall struct {
	method  string
	path    string
	query   url.Values
	body    []byte
	reader  io.Reader // 流式正文（上传附件用），优先于 body
	ctype   string
	headers map[string]string
}

func (in *apiParams) normalize() (*apiCall, error) {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	if !allowedMethods[method] {
		return nil, badRequest("不支持的请求方法 %s", in.Method)
	}
	q, err := queryValues(in.Query)
	if err != nil {
		return nil, err
	}
	call := &apiCall{method: method, path: in.Path, query: q, headers: in.Headers}
	if b := bytes.TrimSpace(in.Body); len(b) > 0 && string(b) != "null" && method != "GET" && method != "HEAD" {
		call.body, call.ctype = b, "application/json"
	} else if method == "POST" || method == "PUT" || method == "PATCH" {
		// 和网页版一致：POST / PUT / PATCH 没有正文时发 {}
		call.body, call.ctype = []byte("{}"), "application/json"
	}
	for k, v := range in.Headers {
		ck := http.CanonicalHeaderKey(k)
		if blockedHeaders[ck] || strings.ContainsAny(v, "\r\n") {
			return nil, badRequest("不允许设置请求头 %s", k)
		}
	}
	return call, nil
}

// mAPI {ws, method, path, query?, body?, headers?, timeout_ms?, via?} → {status, body, headers}；状态 ≥ 400 以 e 返回。
func (c *Core) mAPI(ctx context.Context, p json.RawMessage) (any, error) {
	var in apiParams
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	call, err := in.normalize()
	if err != nil {
		return nil, err
	}
	if in.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(in.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	var resp *http.Response
	switch it.Kind {
	case wsVault:
		s, err := c.openVaultEngine(ctx, it, false)
		if err != nil {
			return nil, err
		}
		resp, err = c.engineDo(ctx, s, call)
		if err != nil {
			return nil, err
		}
	default:
		resp, err = c.serverAPI(ctx, it, call, in.Via)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody+1))
	if err != nil {
		return nil, toRPCError(err)
	}
	if len(data) > maxAPIBody {
		return nil, badRequest("响应超过 %d MB，请改用 api.download", maxAPIBody>>20)
	}
	if resp.StatusCode >= 400 {
		return nil, httpErrorOf(resp.StatusCode, data)
	}
	return apiResult{Status: resp.StatusCode, Body: bodyValue(resp.Header, data), Headers: pickHeaders(resp.Header)}, nil
}

// engineDo 把请求交给本机引擎（进程内）。返回的响应由调用方关闭。
func (c *Core) engineDo(ctx context.Context, s *engineSlot, call *apiCall) (*http.Response, error) {
	s.touch()
	u, err := apiURL("http://localhost", call.path, call.query)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if call.reader != nil {
		body = call.reader
	} else if call.body != nil {
		body = bytes.NewReader(call.body)
	}
	req, err := http.NewRequestWithContext(ctx, call.method, u, body)
	if err != nil {
		return nil, badRequest("请求不正确：%v", err)
	}
	for k, v := range call.headers {
		req.Header.Set(http.CanonicalHeaderKey(k), v)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if call.ctype != "" {
		req.Header.Set("Content-Type", call.ctype)
	}
	if s.connID != "" {
		req.Header.Set("X-Lemon-Conn", s.connID)
	}
	client := s.client.Load()
	if client == nil {
		return nil, Errf(CodeWSClosed, "工作区的引擎没有打开")
	}
	resp, err := client.Do(req)
	if errors.Is(err, errEngineClosed) {
		return nil, Errf(CodeWSClosed, "工作区的引擎正在关闭，请重试")
	}
	return resp, err
}

// engineJSON 调本机引擎的 JSON 接口，状态 ≥ 400 转成错误。
func (c *Core) engineJSON(ctx context.Context, s *engineSlot, method, path string, query url.Values, body any, out any) error {
	call := &apiCall{method: method, path: path, query: query}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		call.body, call.ctype = b, "application/json"
	} else if method == "POST" || method == "PUT" || method == "PATCH" {
		call.body, call.ctype = []byte("{}"), "application/json"
	}
	resp, err := c.engineDo(ctx, s, call)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return httpErrorOf(resp.StatusCode, data)
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}
