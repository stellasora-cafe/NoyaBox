package jploc

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type Module struct {
	ID, Label string
	Layers    []string
}

type Profile struct {
	ID, Namespace, StagePrefix, GameTag, Executable, DataDirName string
	AllowedExts                                                  []string
	UpstreamURL, MetaAESKey, DefaultBaseURL                      string
	Modules                                                      []Module
	bili                                                         bool
	textTargets                                                  map[string]bool // Exact reviewed paths for offline text-only profiles.
}

func JPProfile() Profile {
	return Profile{
		ID:             "jploc",
		Namespace:      "jploc",
		StagePrefix:    ".jploc-",
		GameTag:        "StellaSora_JP",
		Executable:     "StellaSora.exe",
		DataDirName:    "StellaSora_Data",
		AllowedExts:    []string{".arcx", ".unity3d", ".srt", ".assets", ".ress", ".resource"},
		UpstreamURL:    "https://nova-static.stellasora.jp",
		MetaAESKey:     "ZnUFA@S9%4KyoryM",
		DefaultBaseURL: DefaultBaseURL,
		Modules:        jpModules(),
	}
}
func CNUncensorProfile() Profile {
	return Profile{
		ID:             "cnuncensor",
		Namespace:      "cnuncensor",
		StagePrefix:    ".cnuncensor-",
		GameTag:        "StellaSora_CN",
		Executable:     "xtlr.exe",
		DataDirName:    "xtlr_Data",
		AllowedExts:    []string{".unity3d"},
		UpstreamURL:    "https://nova-static.yostar.cn",
		MetaAESKey:     "Xf&FRcsYm48cJ2A@",
		DefaultBaseURL: DefaultCNBaseURL,
		Modules: []Module{
			{"disc", "静态秘纹", []string{"disc"}},
			{"standing", "角色与 NPC 立绘", []string{"standing"}},
			{"avg", "AVG 剧情立绘", []string{"avg"}},
			{"gacha", "卡池封面", []string{"gacha"}},
			{"icons", "头像图标与混合界面", []string{"icons"}},
			{"live2d", "Live2D 动态模型", []string{"live2d"}},
		},
	}
}
func (p Profile) patchName() string {
	if p.GameTag == "StellaSora_JP" {
		return "汉化"
	}
	return "补丁"
}
func regionName(tag string) string {
	switch tag {
	case "", "StellaSora_JP":
		return "日服"
	case "StellaSora_CN":
		return "国服"
	case "StellaSora_TW":
		return "台服"
	default:
		return tag
	}
}
func profileOrJP(p *Profile) Profile {
	if p == nil {
		return JPProfile()
	}
	return *p
}
func Modules() []Module { return JPProfile().Modules }
func jpModules() []Module {
	return []Module{
		{"core_text", "核心文本与剧情字幕", []string{"tables", "lua", "subtitles"}},
		{"fonts_builtin", "中文字体与内置/SDK文案", []string{"fonts_install", "fonts_persistent", "builtin_data"}},
		{"ui_art", "UI 贴图、加载漫画与横幅", []string{"ui_art_install", "ui_art_persistent"}},
	}
}
func moduleFor(layer string) string {
	return JPProfile().ModuleFor(layer)
}
func (profile Profile) ModuleFor(layer string) string {
	for _, m := range profile.Modules {
		for _, l := range m.Layers {
			if l == layer {
				return m.ID
			}
		}
	}
	return ""
}

var device = regexp.MustCompile("(?i)^(con(in\\$|out\\$)?|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])([.]|$)")

func validSegment(s string) bool {
	return s != "" && s != "." && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, " ") && !strings.ContainsAny(s, "/\\:*?\"<>|") && strings.IndexFunc(s, unicode.IsControl) < 0 && !device.MatchString(s) && filepath.IsLocal(s)
}
func ValidateRelativeTargetPath(p string) error {
	return JPProfile().ValidateRelativeTargetPath(p)
}
func (profile Profile) ValidateRelativeTargetPath(p string) error {
	if profile.textTargets != nil && !profile.textTargets[p] {
		return fmt.Errorf("文本清单未允许该路径 %q", p)
	}
	root, _, ok := strings.Cut(p, "/")
	if !ok || (!strings.EqualFold(root, "Persistent_Store") && !strings.EqualFold(root, profile.DataDirName)) {
		return fmt.Errorf("禁止的目标路径 %q", p)
	}
	if !slices.Contains(profile.AllowedExts, strings.ToLower(path.Ext(p))) {
		return fmt.Errorf("禁止的资源类型 %q", p)
	}
	for _, s := range strings.Split(p, "/") {
		u := strings.ToUpper(s)
		if !validSegment(s) || strings.Contains(u, "ANTICHEATEXPERT") || strings.Contains(u, "ACE-") {
			return fmt.Errorf("禁止的目标路径 %q", p)
		}
		switch strings.ToLower(path.Ext(s)) {
		case ".exe", ".dll", ".sys", ".drv", ".scr", ".bat", ".cmd", ".ps1":
			return fmt.Errorf("禁止的目标路径 %q", p)
		}
	}
	return nil
}
