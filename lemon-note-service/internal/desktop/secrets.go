package desktop

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/crypt"
)

// secrets/（docs/desktop.md §3.3）：设备令牌、受信证书指纹、「只存本机」的模型密钥。
// 用系统钥匙串之外的本机文件存：secrets/master.key（32 字节随机，0600；Windows 再用 DPAPI 按当前用户加密），
// secrets/secrets.json 的每个值用主密钥 AES-256-GCM 加密。任何 RPC 都不返回这些值，也不写日志。

type secretData struct {
	Version int               `json:"v"`
	Tokens  map[string]string `json:"tokens"`  // 工作区 id → 设备令牌
	Devices map[string]string `json:"devices"` // 工作区 id → 设备令牌的服务器 id（退出登录时撤销）
	Pins    map[string]string `json:"pins"`    // 服务器地址（scheme://host:port）→ 证书指纹
	Keys    map[string]string `json:"keys"`    // 「只存本机」的模型密钥：<仓库 id>/<供应商 id> → 密钥
}

type secretStore struct {
	dir string
	box *crypt.Box
	mu  sync.Mutex
	d   secretData
	// 移动模式（§19.5）：密钥由宿主存在钥匙串 / Keystore，启动时经 configJSON 的 secrets 交给核心；
	// 核心只放内存、不写文件，变化时经 onChange 发 secrets.changed 事件让宿主写回。
	memory   bool
	onChange func(key, value string)
}

// openSecretsMemory 移动模式的密钥库：初始内容是宿主交来的扁平键值（kind:key → 值）。
func openSecretsMemory(initial map[string]string, onChange func(key, value string)) *secretStore {
	s := &secretStore{memory: true, onChange: onChange, d: emptySecrets()}
	for k, v := range initial {
		kind, key, ok := strings.Cut(k, ":")
		if !ok || v == "" {
			continue
		}
		if m := s.mapOf(kind); m != nil {
			m[key] = v
		}
	}
	return s
}

func emptySecrets() secretData {
	return secretData{Version: 1, Tokens: map[string]string{}, Devices: map[string]string{}, Pins: map[string]string{}, Keys: map[string]string{}}
}

// openSecrets 打开（不存在则新建）。主密钥坏了或换了：从空开始（服务器要重新登录），不影响本地仓库。
func openSecrets(dir string) (*secretStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &secretStore{dir: dir, d: emptySecrets()}, err
	}
	key, err := loadMasterKey(filepath.Join(dir, "master.key"))
	if err != nil {
		return &secretStore{dir: dir, d: emptySecrets()}, err
	}
	box, err := crypt.New(key)
	if err != nil {
		return &secretStore{dir: dir, d: emptySecrets()}, err
	}
	s := &secretStore{dir: dir, box: box, d: emptySecrets()}
	b, err := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var raw secretData
	if err := json.Unmarshal(b, &raw); err != nil {
		return s, errors.New("secrets.json 格式错误，服务器需要重新登录")
	}
	open := func(m map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			if pt, err := box.Open(v); err == nil {
				out[k] = pt
			}
		}
		return out
	}
	s.d = secretData{Version: 1, Tokens: open(raw.Tokens), Devices: raw.Devices, Pins: raw.Pins, Keys: open(raw.Keys)}
	if s.d.Devices == nil {
		s.d.Devices = map[string]string{}
	}
	if s.d.Pins == nil {
		s.d.Pins = map[string]string{}
	}
	return s, nil
}

func loadMasterKey(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		key, err := unprotectKey(b)
		if err == nil && len(key) == 32 {
			return key, nil
		}
		// 主密钥解不开（换了 Windows 用户等）：重新生成，旧的秘密作废
		_ = os.Rename(path, path+".broken")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	enc, err := protectKey(key)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, enc, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *secretStore) saveLocked() error {
	if s.memory {
		return nil
	}
	if s.box == nil {
		return errors.New("本机密钥库不可用")
	}
	seal := func(m map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			out[k] = s.box.Seal(v)
		}
		return out
	}
	b, err := json.MarshalIndent(secretData{Version: 1, Tokens: seal(s.d.Tokens), Devices: s.d.Devices, Pins: s.d.Pins, Keys: seal(s.d.Keys)}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, "secrets.json"), b, 0o600)
}

func (s *secretStore) get(kind, key string) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mapOf(kind)[key]
}

func (s *secretStore) set(kind, key, val string) error {
	if s == nil {
		return errors.New("本机密钥库不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mapOf(kind)
	if m == nil {
		return errors.New("未知的密钥类型 " + kind)
	}
	if val == "" {
		if _, ok := m[key]; !ok {
			return nil
		}
		delete(m, key)
	} else {
		if m[key] == val {
			return nil
		}
		m[key] = val
	}
	if s.memory && s.onChange != nil {
		s.onChange(kind+":"+key, val)
	}
	return s.saveLocked()
}

func (s *secretStore) mapOf(kind string) map[string]string {
	switch kind {
	case "token":
		return s.d.Tokens
	case "device":
		return s.d.Devices
	case "pin":
		return s.d.Pins
	case "key":
		return s.d.Keys
	}
	return nil
}
