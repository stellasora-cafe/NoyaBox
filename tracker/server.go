package tracker

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var serverOrder = []string{"cn", "intl", "jp", "tw"}
var serverProfiles = func() map[string]serverProfile {
	out := map[string]serverProfile{}
	for _, row := range [][4]string{{"cn", "国服", "cn", "xtlr.exe"}, {"intl", "国际服", "en", "StellaSora.exe"}, {"jp", "日服", "jp", "StellaSora.exe"}, {"tw", "台服", "tw", "StellaSora.exe"}} {
		out[row[0]] = serverProfile{Key: row[0], Label: row[1], APILang: row[2], ClientNames: []string{row[3]}, GachaField: "_mapGachaHistory", GachaCompanions: []string{"_mapGachaCount", "_mapGachaTotalTimes", "_mapTotalGachaTimes", "_openedPool"}}
	}
	return out
}()

type serverSettings struct {
	Server  string `json:"server"`
	Manual  bool   `json:"manual"`
	DataURL string `json:"data_url,omitempty"`
}

func loadServer(root string) (serverProfile, bool) {
	var settings serverSettings
	_ = readDiskJSON(filepath.Join(root, "server.json"), &settings)
	for _, k := range []string{os.Getenv("STELLASORA_SERVER"), settings.Server, "cn"} {
		if p, ok := serverProfiles[strings.ToLower(strings.TrimSpace(k))]; ok {
			return p, settings.Manual
		}
	}
	return serverProfiles["cn"], false
}
func (tx *storageTx) saveServer(key string, manual bool) error {
	p, ok := serverProfiles[strings.ToLower(strings.TrimSpace(key))]
	if !ok {
		return fmt.Errorf("无效的区服 %s", key)
	}
	path := filepath.Join(tx.root, "server.json")
	var settings serverSettings
	_ = readDiskJSON(path, &settings)
	settings.Server, settings.Manual = p.Key, manual
	return writeDiskJSON(path, settings)
}
func resolveRunning(current string, names []string) (*serverProfile, []string) {
	cn, shared := false, false
	for _, name := range names {
		if strings.EqualFold(name, "xtlr.exe") {
			cn = true
		}
		if strings.EqualFold(name, "StellaSora.exe") {
			shared = true
		}
	}
	keys := []string{}
	if shared {
		keys = append(keys, "intl", "jp", "tw")
	}
	if cn {
		keys = append(keys, "cn")
	}
	if cn == shared {
		return nil, keys
	}
	if !slices.Contains(keys, current) {
		current = keys[0]
	}
	p := serverProfiles[current]
	return &p, keys
}
func resolveDetected(pinned, lang string, manual bool) (string, string) {
	p, ok := serverProfiles[strings.ToLower(strings.TrimSpace(pinned))]
	if !ok {
		return pinned, ""
	}
	_, candidates := resolveRunning(p.Key, p.ClientNames)
	for _, key := range candidates {
		t := serverProfiles[key]
		if t.APILang != strings.ToLower(strings.TrimSpace(lang)) || t.Key == p.Key {
			continue
		}
		if manual {
			return p.Key, fmt.Sprintf("内存里的文本看起来是 %s，但已手动指定 %s，保持 %s（要跟随识别请点「自动识别」）", t.Label, p.Label, p.Label)
		}
		return t.Key, fmt.Sprintf("按内存里的文本判断这是 %s，已自动切换", t.Label)
	}
	return p.Key, ""
}
