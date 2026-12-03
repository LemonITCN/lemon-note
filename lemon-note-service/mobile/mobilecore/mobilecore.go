// Package mobilecore 是 iOS / Android 应用进程内运行的 Lemon Note 核心（docs/desktop.md §19.2），
// 用 gomobile bind 编成 LemonNoteCore.xcframework 与 lemon-note-core.aar。
//
// 消息与桌面端完全相同（§4：一行一条 JSON 的请求、响应、事件），宿主的 RPC 客户端逻辑与桌面一致：
//
//	Start(`{"data_dir": "...", "cache_dir": "...", "lang": "zh-CN"}`, listener)
//	Send(`{"id":1,"m":"core.hello","p":{"ui":"ios","lang":"zh-CN","theme":"light"}}`)
//	listener.OnMessage(`{"id":1,"r":{...}}`)            // 在核心的协程里调用，宿主自己切回主线程
//	Stop()                                             // 刷外箱、关引擎后返回（最多等 10 秒）
//
// 只用 gomobile 支持的类型（string、error、接口）。
package mobilecore

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop"
)

// Listener 接收核心发出的每一行消息（响应或事件，不含换行）。
type Listener interface {
	OnMessage(line string)
}

// Config 是 Start 的 configJSON。
type Config struct {
	DataDir  string `json:"data_dir"`  // 必填：iOS Application Support/LemonNote，Android filesDir
	CacheDir string `json:"cache_dir"` // 可选：iOS Caches/LemonNote，Android cacheDir（空则放在数据目录下的 cache/）
	Lang     string `json:"lang"`      // zh-CN | en
	Hostname string `json:"hostname"`  // 设备令牌名称里的设备名（例如「张三的 iPhone」）
	UI       string `json:"ui"`        // ios | android（core.hello 也会报）
	TempDir  string `json:"temp_dir"`  // 宿主的临时目录（导出、下载的中间文件）
	// SecretsKey base64 的 32 字节机密主钥（宿主存在钥匙串 / Keystore）；核心用它加密 secrets/ 下的设备令牌等（§19.5）。
	// 换机、重装后主钥变了，旧令牌解不开，服务器工作区重新登录即可。
	SecretsKey string `json:"secrets_key"`
}

var (
	mu  sync.Mutex
	cur *desktop.Embedded
)

// Start 启动核心。已经启动时返回错误（先 Stop）。
func Start(configJSON string, listener Listener) error {
	if listener == nil {
		return errors.New("listener 不能为空")
	}
	var cfg Config
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return errors.New("configJSON 格式不正确：" + err.Error())
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		return errors.New("configJSON 缺少 data_dir")
	}
	mu.Lock()
	defer mu.Unlock()
	if cur != nil {
		return errors.New("核心已经在运行")
	}
	if cfg.TempDir != "" {
		_ = os.Setenv("TMPDIR", cfg.TempDir)
	}
	var key []byte
	if k := strings.TrimSpace(cfg.SecretsKey); k != "" {
		b, err := base64.StdEncoding.DecodeString(k)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(k)
		}
		if err != nil || len(b) != 32 {
			return errors.New("secrets_key 必须是 base64 编码的 32 字节")
		}
		key = b
	}
	opts := desktop.Options{DataDir: cfg.DataDir, CacheDir: cfg.CacheDir, Lang: cfg.Lang, Hostname: cfg.Hostname, Mobile: true,
		Methods: desktop.EngineMethods(), SecretsKey: key}
	e, err := desktop.StartEmbedded(opts, listener.OnMessage)
	if err != nil {
		return err
	}
	cur = e
	return nil
}

// Send 送一行请求给核心（核心没运行时丢弃）。
func Send(line string) {
	mu.Lock()
	e := cur
	mu.Unlock()
	if e != nil {
		_ = e.Send(line)
	}
}

// Stop 让核心正常退出：刷外箱、关引擎，最多等 10 秒。
func Stop() {
	mu.Lock()
	e := cur
	cur = nil
	mu.Unlock()
	if e != nil {
		_ = e.Stop(10 * time.Second)
	}
}
