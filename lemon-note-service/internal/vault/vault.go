// Package vault 是本地 Markdown 仓库（docs/desktop.md §6、§7）：仓库格式与设置、引擎 → 文件的投影、
// 文件 → 引擎的读回（文件监视 + 全量对账）、仓库附件适配器、系统回收站。
//
// 仓库布局：
//
//	<仓库>/
//	  .lemon/vault.json   仓库信息与设置（唯一的可变文件，原子替换写）
//	  .lemon/data/        标准 Lemon Note 数据目录（快照 + 日志，不含附件）
//	  *.md                页面（文件名 = 标题），子页面在同名文件夹里
//	  <文件夹>/_database.json   数据库
//	  _attachments/       附件（位置按设置）
package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
)

// MetaDir 是仓库元数据目录名。
const MetaDir = ".lemon"

// FormatVersion 是 vault.json 的格式版本。
const FormatVersion = 1

// Settings 是仓库设置（§6.7）。
type Settings struct {
	FolderNote          string   `json:"folder_note"` // sibling | inside
	LinkStyle           string   `json:"link_style"`  // wikilink | markdown
	LinkPath            string   `json:"link_path"`   // shortest | relative | absolute
	UpdateLinksOnRename bool     `json:"update_links_on_rename"`
	AttachmentLocation  string   `json:"attachment_location"` // root | folder | same | subfolder
	AttachmentFolder    string   `json:"attachment_folder"`
	AttachmentSubfolder string   `json:"attachment_subfolder"`
	AttachmentName      string   `json:"attachment_name"`   // original | timestamp
	NewNoteLocation     string   `json:"new_note_location"` // root | current | folder
	NewNoteFolder       string   `json:"new_note_folder"`
	DeleteTo            string   `json:"delete_to"` // system_trash | vault_trash | permanent
	Excluded            []string `json:"excluded"`
	ShowAllFiles        bool     `json:"show_all_files"`
	LineEnding          string   `json:"line_ending"` // lf | crlf
	AutoWriteID         bool     `json:"auto_write_id"`
	FileRecoveryMinutes int      `json:"file_recovery_minutes"`
	FileRecoveryKeep    int      `json:"file_recovery_keep_days"`
	Daily               Daily    `json:"daily"`
	Templates           Tmpl     `json:"templates"`
	Remote              *Remote  `json:"remote"`
}

// Daily 是日记设置（§13.6）。真源是引擎的空间设置（/api/daily/settings），这里是投影（见 dailysettings.go）：
// folder / template 是仓库内路径，parent_id / template_id 是对应的页面 id，两种字段一致。
type Daily struct {
	Folder      string `json:"folder"`
	Format      string `json:"format"`
	Template    string `json:"template"`
	OpenOnStart bool   `json:"open_on_start"`
	ParentID    string `json:"parent_id,omitempty"`
	TemplateID  string `json:"template_id,omitempty"`
}

// Tmpl 是模板设置（真源 /api/templates/settings）。
type Tmpl struct {
	Folder     string `json:"folder"`
	DateFormat string `json:"date_format"`
	TimeFormat string `json:"time_format"`
	ParentID   string `json:"parent_id,omitempty"`
}

// Remote 是托管绑定（§8.4）。
type Remote struct {
	ServerWS   string  `json:"server_ws"`
	UserID     string  `json:"user_id,omitempty"` // 服务器上的用户（托管后引擎的本机身份）
	URL        string  `json:"url"`
	SpaceID    string  `json:"space_id"`
	RootPageID *string `json:"root_page_id"`
	HostDone   bool    `json:"host_done,omitempty"` // 托管上传已完成（之后打开只启动同步）
}

// DefaultSettings 返回默认设置。
func DefaultSettings() Settings {
	return Settings{
		FolderNote: "sibling", LinkStyle: "wikilink", LinkPath: "shortest", UpdateLinksOnRename: true,
		AttachmentLocation: "subfolder", AttachmentFolder: "attachments", AttachmentSubfolder: "_attachments", AttachmentName: "original",
		NewNoteLocation: "current", DeleteTo: "system_trash", Excluded: []string{}, ShowAllFiles: true, LineEnding: "lf",
		AutoWriteID: true, FileRecoveryMinutes: 5, FileRecoveryKeep: 7,
		Daily:     Daily{Folder: "日记", Format: "YYYY-MM-DD"},
		Templates: Tmpl{Folder: "模板", DateFormat: "YYYY-MM-DD", TimeFormat: "HH:mm"},
	}
}

// Normalize 校正非法取值（读到外部改坏的 vault.json 时不至于出错）。
func (s *Settings) Normalize() {
	d := DefaultSettings()
	oneOf := func(v *string, def string, allowed ...string) {
		for _, a := range allowed {
			if *v == a {
				return
			}
		}
		*v = def
	}
	oneOf(&s.FolderNote, d.FolderNote, "sibling", "inside")
	oneOf(&s.LinkStyle, d.LinkStyle, "wikilink", "markdown")
	oneOf(&s.LinkPath, d.LinkPath, "shortest", "relative", "absolute")
	oneOf(&s.AttachmentLocation, d.AttachmentLocation, "root", "folder", "same", "subfolder")
	oneOf(&s.AttachmentName, d.AttachmentName, "original", "timestamp")
	oneOf(&s.NewNoteLocation, d.NewNoteLocation, "root", "current", "folder")
	oneOf(&s.DeleteTo, d.DeleteTo, "system_trash", "vault_trash", "permanent")
	oneOf(&s.LineEnding, d.LineEnding, "lf", "crlf")
	s.AttachmentFolder = cleanRel(s.AttachmentFolder)
	if s.AttachmentFolder == "" {
		s.AttachmentFolder = d.AttachmentFolder
	}
	s.AttachmentSubfolder = cleanRel(s.AttachmentSubfolder)
	if s.AttachmentSubfolder == "" {
		s.AttachmentSubfolder = d.AttachmentSubfolder
	}
	s.NewNoteFolder = cleanRel(s.NewNoteFolder)
	if s.Excluded == nil {
		s.Excluded = []string{}
	}
	if s.FileRecoveryMinutes <= 0 {
		s.FileRecoveryMinutes = d.FileRecoveryMinutes
	}
	if s.FileRecoveryKeep <= 0 {
		s.FileRecoveryKeep = d.FileRecoveryKeep
	}
	if s.Daily.Format == "" {
		s.Daily.Format = d.Daily.Format
	}
	if s.Templates.DateFormat == "" {
		s.Templates.DateFormat = d.Templates.DateFormat
	}
	if s.Templates.TimeFormat == "" {
		s.Templates.TimeFormat = d.Templates.TimeFormat
	}
}

// cleanRel 规范化仓库内的相对路径（斜杠分隔，不能跳出仓库）。
func cleanRel(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.Trim(p, "/")
	if p == "" {
		return ""
	}
	c := filepath.ToSlash(filepath.Clean(p))
	if c == "." || strings.HasPrefix(c, "../") || c == ".." {
		return ""
	}
	return c
}

// Info 是 .lemon/vault.json 的内容。
type Info struct {
	Format    int    `json:"format"`
	VaultID   string `json:"vault_id"`
	CreatedAt int64  `json:"created_at"`
	// 本机所有者（§7.1）：id 固定，数据目录丢失重建时沿用
	OwnerID   string `json:"owner_id"`
	OwnerName string `json:"owner_name"`
	SpaceID   string `json:"space_id"`
	// WrittenAt 每次写入时更新；同步盘冲突副本以较新的为准（§6.7）
	WrittenAt int64    `json:"written_at"`
	Settings  Settings `json:"settings"`
}

// 错误。
var (
	ErrNotVault      = errors.New("这个文件夹还不是 Lemon Note 仓库")
	ErrObsidianVault = errors.New("这是一个 Obsidian 库，请用「导入 Obsidian 库」转换")
)

// InfoPath 返回 vault.json 路径。
func InfoPath(root string) string { return filepath.Join(root, MetaDir, "vault.json") }

// DataDir 返回引擎数据目录。
func DataDir(root string) string { return filepath.Join(root, MetaDir, "data") }

// IsObsidian 判断文件夹是 Obsidian 库且还没有 .lemon/。
func IsObsidian(root string) bool {
	if st, err := os.Stat(filepath.Join(root, ".obsidian")); err != nil || !st.IsDir() {
		return false
	}
	_, err := os.Stat(filepath.Join(root, MetaDir))
	return errors.Is(err, os.ErrNotExist)
}

// ReadInfo 读 vault.json；同目录下同步盘生成的冲突副本（vault (1).json、vault-主机.json 等）里 written_at 更新的胜出。
// 返回的 conflicts 是发现的冲突副本文件名。
func ReadInfo(root string) (*Info, []string, error) {
	p := InfoPath(root)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, ErrNotVault
	}
	if err != nil {
		return nil, nil, err
	}
	var in Info
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, nil, fmt.Errorf("vault.json 格式错误：%w", err)
	}
	var conflicts []string
	ents, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range ents {
		n := e.Name()
		if n == "vault.json" || e.IsDir() || !strings.HasPrefix(n, "vault") || !strings.HasSuffix(n, ".json") {
			continue
		}
		conflicts = append(conflicts, n)
		cb, err := os.ReadFile(filepath.Join(filepath.Dir(p), n))
		if err != nil {
			continue
		}
		var other Info
		if json.Unmarshal(cb, &other) == nil && other.VaultID == in.VaultID && other.WrittenAt > in.WrittenAt {
			in = other
		}
	}
	if in.VaultID == "" || in.OwnerID == "" || in.SpaceID == "" {
		return nil, conflicts, errors.New("vault.json 缺少 vault_id、owner_id 或 space_id")
	}
	in.Settings.Normalize()
	return &in, conflicts, nil
}

// WriteInfo 原子写 vault.json（更新 written_at）。
func WriteInfo(root string, in *Info) error {
	in.WrittenAt = time.Now().UnixMilli()
	b, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	return datadir.WriteFileAtomic(InfoPath(root), append(b, '\n'), 0o644)
}

// Create 在 root 初始化一个新仓库的 vault.json（文件夹可以已有 Markdown 文件，§7.1）。
func Create(root string, s *Settings) (*Info, error) {
	if err := os.MkdirAll(filepath.Join(root, MetaDir), 0o755); err != nil {
		return nil, err
	}
	in := &Info{Format: FormatVersion, VaultID: ids.New(), CreatedAt: time.Now().UnixMilli(), OwnerID: ids.New(), SpaceID: ids.New(),
		OwnerName: SystemUserName(), Settings: DefaultSettings()}
	if s != nil {
		in.Settings = *s
		in.Settings.Normalize()
	}
	if err := WriteInfo(root, in); err != nil {
		return nil, err
	}
	return in, nil
}

// SystemUserName 本机所有者的默认显示名：系统用户的全名，没有就用登录名。
func SystemUserName() string {
	if u, err := user.Current(); err == nil {
		if n := strings.TrimSpace(u.Name); n != "" {
			return n
		}
		n := u.Username
		if runtime.GOOS == "windows" {
			if i := strings.LastIndex(n, `\`); i >= 0 {
				n = n[i+1:]
			}
		}
		if n != "" {
			return n
		}
	}
	return "我"
}
