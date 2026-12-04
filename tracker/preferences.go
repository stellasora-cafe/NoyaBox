package tracker

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
)

var uploadPrefs = []string{"auto_upload", "auto_upload_hhmx", "auto_upload_hhmx_progress"}

func channelAllowed(s string) bool { return s == "beta" || s == "stable" || s == "gitee" }
func (tx *storageTx) preferenceFields() (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	err := readDiskJSON(filepath.Join(tx.root, "ui_settings.json"), &fields)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	return fields, err
}
func decodePreferences(fields map[string]json.RawMessage) Preferences {
	p := Preferences{AutoUpdate: true, UpdateChannel: "beta", ColorMode: "light"}
	var mode, theme, channel string
	_ = json.Unmarshal(fields["color_mode"], &mode)
	_ = json.Unmarshal(fields["theme"], &theme)
	if mode == "dark" || (mode != "light" && theme == "orbit") {
		p.ColorMode = "dark"
	}
	if string(fields["auto_update"]) == "false" {
		p.AutoUpdate = false
	}
	_ = json.Unmarshal(fields["update_channel"], &channel)
	if channelAllowed(channel) {
		p.UpdateChannel = channel
	}
	var n int
	if json.Unmarshal(fields["pool_columns"], &n) == nil && (n == 1 || n == 2) {
		p.PoolColumns = &n
	}
	return p
}
func (tx *storageTx) preferences() Preferences {
	f, _ := tx.preferenceFields()
	return decodePreferences(f)
}
func (tx *storageTx) disableUploadPreferences() error {
	fields, err := tx.preferenceFields()
	if err != nil {
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		if errors.As(err, &syn) || errors.As(err, &typ) {
			return nil
		}
		return err
	}
	dirty := false
	for _, k := range uploadPrefs {
		if raw, ok := fields[k]; ok && string(raw) != "false" {
			dirty = true
		}
	}
	if !dirty {
		return nil
	}
	for _, k := range uploadPrefs {
		fields[k] = json.RawMessage("false")
	}
	return writeDiskJSON(filepath.Join(tx.root, "ui_settings.json"), fields)
}
func (tx *storageTx) savePreferences(patch PreferencesPatch) (Preferences, error) {
	fields, err := tx.preferenceFields()
	if err != nil {
		return Preferences{}, err
	}
	p := decodePreferences(fields)
	if patch.ColorMode != nil {
		p.ColorMode = *patch.ColorMode
		if p.ColorMode != "light" && p.ColorMode != "dark" {
			return Preferences{}, errors.New("主题无效")
		}
	}
	if patch.UpdateChannel != nil {
		p.UpdateChannel = *patch.UpdateChannel
		if !channelAllowed(p.UpdateChannel) {
			return Preferences{}, errors.New("更新渠道无效")
		}
	}
	if patch.AutoUpdate != nil {
		p.AutoUpdate = *patch.AutoUpdate
	}
	if patch.PoolColumns != nil {
		p.PoolColumns = *patch.PoolColumns
		if p.PoolColumns != nil && *p.PoolColumns != 1 && *p.PoolColumns != 2 {
			return Preferences{}, errors.New("列数无效")
		}
	}
	for k, v := range map[string]any{"color_mode": p.ColorMode, "update_channel": p.UpdateChannel, "auto_update": p.AutoUpdate, "pool_columns": p.PoolColumns} {
		fields[k], _ = json.Marshal(v)
	}
	for _, k := range uploadPrefs {
		fields[k] = json.RawMessage("false")
	}
	return p, writeDiskJSON(filepath.Join(tx.root, "ui_settings.json"), fields)
}
