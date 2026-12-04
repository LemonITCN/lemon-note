// Package selfupdate 是在线升级的公共部分（照 Lemi 的 internal/selfupdate，只保留客户端升级用到的）：
//
//   - 版本：GitHub 版本列表里 v* 标签中版本号最大的正式版（草稿、预发布不算），与编进程序的版本比较（version.go）；
//   - 签名：Release 附带的 SHA256SUMS 与 SHA256SUMS.sig，用构建时写入的 Ed25519 公钥验证（sign.go、pubkey.go）；
//   - 下载：只许 HTTPS，重定向也只许 HTTPS（DefaultClient）；
//   - 替换与重新打开：ReplaceExecutable（Windows 上运行中的 exe 先改名再放新文件）、SpawnDetached（独立进程）。
//
// 客户端的下载、校验、替换程序流程在 internal/desktop（update.go、updatehelper.go，docs/desktop.md §16）。
package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
)

// DefaultAPIURL 是 GitHub 的版本列表接口。不用 releases/latest：自己挑 v* 标签里版本号最大的正式版，
// 不受仓库里其他标签（工具版本等）影响。
const DefaultAPIURL = "https://api.github.com/repos/LemonITCN/lemon-note/releases?per_page=100"

// 发布清单文件名。
const (
	SumsName = "SHA256SUMS"
	SigName  = "SHA256SUMS.sig"
)

const maxAPIBody = 8 << 20

// Asset 是 Release 里的一个文件。
type Asset struct {
	Name string
	URL  string
	Size int64
	// Fallback 官网镜像的文件下载失败时改用的地址（GitHub 上同一个文件）；空表示没有备用
	Fallback string
}

// Release 是一个已发布的正式版。
type Release struct {
	Version     string    `json:"version"`
	Tag         string    `json:"tag"`
	Name        string    `json:"name"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"-"`
}

// Asset 按文件名找 Release 里的文件，没有时为 nil。
func (r *Release) Asset(name string) *Asset {
	if r == nil || name == "" {
		return nil
	}
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// Updater 查询最新版本。
type Updater struct {
	APIURL string       // 空为 DefaultAPIURL
	Client *http.Client // 空为 DefaultClient()
	// PortalBase 官网发布镜像（如 https://product.lemonit.cn/lemon-note/releases/，见 portal.go）；空表示只查 GitHub
	PortalBase string
	// Beta 为真时（客户端设置 update_channel = beta）GitHub 上标成预发布的版本也算，取版本号最大的；
	// 否则只看正式版，版本号带预发布标记（-beta.1 等）的正式 Release 也跳过。
	Beta bool
}

// UserAgent 是在线升级请求用的 User-Agent。
func UserAgent() string { return "LemonNote/" + version.Version }

// DefaultClient 是升级用的 HTTP 客户端：遵循 HTTPS_PROXY 等代理环境变量，重定向只允许 HTTPS。
// 下载整体时长由调用方的 context 控制。
func DefaultClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	tr.TLSHandshakeTimeout = 20 * time.Second
	tr.ResponseHeaderTimeout = 60 * time.Second
	return &http.Client{Transport: tr, CheckRedirect: httpsOnlyRedirect}
}

func httpsOnlyRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("重定向次数过多")
	}
	if req.URL.Scheme != "https" {
		return errors.New("下载地址重定向到了非 HTTPS 地址，已拒绝")
	}
	return nil
}

// checkGitHub 查询 GitHub 上的最新正式版。还没有任何正式版时返回 (nil, nil)。错误说明以「检查新版本失败：」开头。
func (u *Updater) checkGitHub(ctx context.Context) (*Release, error) {
	api, client := u.APIURL, u.Client
	if api == "" {
		api = DefaultAPIURL
	}
	if client == nil {
		client = DefaultClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return nil, fmt.Errorf("检查新版本失败：%w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // 不带请求地址，说明短一些
		}
		return nil, fmt.Errorf("检查新版本失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			return nil, fmt.Errorf("检查新版本失败：GitHub 接口限流（HTTP %d），稍后再试", resp.StatusCode)
		}
		return nil, fmt.Errorf("检查新版本失败：HTTP %d", resp.StatusCode)
	}
	var list []struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		Body        string    `json:"body"`
		HTMLURL     string    `json:"html_url"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
		PublishedAt time.Time `json:"published_at"`
		Assets      []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPIBody)).Decode(&list); err != nil {
		return nil, fmt.Errorf("检查新版本失败：返回内容无法解析：%w", err)
	}
	var rel *Release
	for _, body := range list {
		if body.Draft || (body.Prerelease && !u.Beta) || !strings.HasPrefix(body.TagName, "v") {
			continue
		}
		v := strings.TrimPrefix(body.TagName, "v")
		if !u.Beta && strings.ContainsRune(strings.SplitN(v, "+", 2)[0], '-') {
			continue // 稳定通道不要预发布版本号
		}
		if !ValidVersion(v) || (rel != nil && Compare(v, rel.Version) <= 0) {
			continue
		}
		rel = &Release{Version: v, Tag: body.TagName, Name: body.Name, Notes: body.Body, URL: body.HTMLURL, PublishedAt: body.PublishedAt}
		for _, a := range body.Assets {
			rel.Assets = append(rel.Assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size})
		}
	}
	return rel, nil
}
