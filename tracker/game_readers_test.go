package tracker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestGameProcessFixture(t *testing.T) {
	if os.Getenv("SS_CAFE_TRACKER_MEMORY_FIXTURE") != "1" {
		t.Skip("helper process")
	}
	data := []byte("tracker memory fixture")
	fmt.Fprintf(os.Stdout, "%p\n", &data[0])
	io.Copy(io.Discard, os.Stdin)
	runtime.KeepAlive(data)
}

func TestGameProcessSelectedPID(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Toolhelp and ReadProcessMemory are Windows APIs")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "StElLaSoRa.exe")
	if err := os.Link(self, exe); err != nil {
		// The test binary and the temporary directory can be on different volumes.
		b, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, b, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestGameProcessFixture$")
	cmd.Env = append(os.Environ(), "SS_CAFE_TRACKER_MEMORY_FIXTURE=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			stdin.Close()
			cmd.Wait()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	addr, err := strconv.ParseUint(strings.TrimSpace(line), 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	r := nativeGameReader{}
	pid := cmd.Process.Pid
	session, err := r.Open(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	created, err := session.CreationTime()
	if err != nil || created == 0 {
		t.Fatal(created, err)
	}
	m := session.(*nativeGameSession)
	data := make([]byte, len("tracker memory fixture"))
	if !readable(m.Regions(), addr, uint64(len(data))) {
		t.Fatal("fixture allocation missing")
	}
	if err := m.Read(addr, data); err != nil || string(data) != "tracker memory fixture" {
		t.Fatal(string(data), err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := session.CreationTime(); err == nil || err.Error() != "游戏进程句柄已关闭" {
		t.Fatal(err)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Open(t.Context(), pid); err == nil || !strings.Contains(err.Error(), "已退出或不再匹配") {
		t.Fatal(err)
	}
}

type fixtureCatalog struct{ catalogLookup }

func (fixtureCatalog) TravelerName(id int) string { return fmt.Sprintf("旅人 %d", id) }

func fixturePlayer(uid any) fixtureMap {
	return fixtureMap{{"_nPlayerId", uid}, {"_sPlayerNickName", "player"}, {"_nWorldClass", 0}, {"_nCurEnergy", 99}}
}

func addFixtureLabel(m *fixtureMemory, s string, wide bool) {
	_, b := m.alloc(0, 160)
	if wide {
		copy(b, wideUIDPrefix(s))
	} else {
		copy(b, s)
	}
}

func TestGameUIDSources(t *testing.T) {
	for _, wide := range []bool{false, true} {
		for _, label := range []string{"UID:12345", "UID：　12345", "UID : 12345", "UID ：\t12345　"} {
			m := newGameFixture()
			addFixtureLabel(m, label, wide)
			m.val(fixtureMap{{"_uid", 87654321}})
			id, err := m.session().VerifyUID(t.Context(), "_uid")
			if err != nil || id.UID != "12345" || id.Field != "" || !id.Found || id.CreationTime != 0xfe000000aabbccdd {
				t.Fatalf("%q wide=%t: %+v %v", label, wide, id, err)
			}
		}
	}
	m := newGameFixture()
	m.val(fixturePlayer(12345678))
	addFixtureLabel(m, "UID:2222222", true)
	m.val(fixtureMap{{"_uid", 87654321}})
	id, err := m.session().VerifyUID(t.Context(), "_uid")
	if err != nil || id.UID != "12345678" || id.Field != "" {
		t.Fatal(id, err)
	}
	m.val(fixturePlayer("55555"))
	id, err = m.session().VerifyUID(t.Context(), "_uid")
	if err == nil || !id.Ambiguous || id.Found || !strings.Contains(err.Error(), "多个玩家 UID") {
		t.Fatal(id, err)
	}
	m = newGameFixture()
	addFixtureLabel(m, "UID:12345", true)
	addFixtureLabel(m, "UID:67890", false)
	id, err = m.session().VerifyUID(t.Context(), "")
	if err == nil || !id.Ambiguous || !strings.Contains(err.Error(), "多个 UID") {
		t.Fatal(id, err)
	}
	m = newGameFixture()
	m.val(fixtureMap{{"_nPlayerId", "12345"}, {"_sPlayerNickName", "bad"}, {"_nWorldClass", -1}, {"_nCurEnergy", 0}})
	for _, label := range []string{"UID:1234567890123456", "UID:123456 tail", "UID:１２３４５", "UID:1234"} {
		addFixtureLabel(m, label, false)
	}
	m.val(fixtureMap{{"_uid", 123456}, {"_sUid", "987654"}})
	id, err = m.session().VerifyUID(t.Context(), "")
	if err == nil || !id.Ambiguous || !strings.Contains(id.Summary, "_uid=123456、_sUid=987654") {
		t.Fatal(id, err)
	}
	id, err = m.session().VerifyUID(t.Context(), "_sUid")
	if err == nil || !id.Ambiguous || id.Found {
		t.Fatal(id, err)
	}
	m = newGameFixture()
	m.val(fixtureMap{{"_roleUid", " 098765 "}})
	id, err = m.session().VerifyUID(t.Context(), "")
	if err != nil || id.UID != "098765" || id.Field != "_roleUid" {
		t.Fatal(id, err)
	}
	m = newGameFixture()
	m.val(fixtureMap{{"_uid", "12345"}})
	id, err = m.session().VerifyUID(t.Context(), "")
	if err == nil || id.Found || id.Ambiguous || id.Summary != "游戏内存里没有找到账号 UID" {
		t.Fatal(id, err)
	}
}

func TestGameLanguage(t *testing.T) {
	cases := []struct{ pinned, data, want, marker string }{
		{"tw", "Firenze", "", ""}, {"cn", "花原 ナノハ Firenze Nanoha", "cn", "翡冷翠"},
		{"tw", "花原 ナノハ Firenze Nanoha", "jp", "フィレン"}, {"en", "花原 Firenze Nanoha", "en", "Firenze"},
		{"en", "花原 Firenze", "cn", "翡冷翠"}, {"jp", "Firenze Nanoha", "en", "Firenze"},
		{"en", "Meowing Cat God Nanoha", "", ""},
	}
	for _, tc := range cases {
		m := newGameFixture()
		m.text(tc.data)
		got, marker, err := m.session().Language(t.Context(), tc.pinned)
		if err != nil || got != tc.want || marker != tc.marker {
			t.Errorf("%+v: %s %s %v", tc, got, marker, err)
		}
	}
}

func TestGameHistoryScoringAndLegacyOrder(t *testing.T) {
	for _, strong := range []bool{false, true} {
		m := newGameFixture()
		owner := func(gid int, companions ...string) {
			group := fixtureMap{{"Gid", gid}, {"Time", 1777777000}, {"Ids", fixtureMap{{99, 101}, {2, 105}, {5, 103}}}, {"NextPackage", fixtureList{"value", true}}}
			record := fixtureMap{{6, fixtureList{group}}}
			fields := fixtureMap{{defaultGachaField, record}}
			for _, k := range companions {
				fields = append(fields, luaPair{k, 0})
			}
			m.val(fields)
		}
		owner(10)
		owner(20, defaultGachaCompanions[0])
		want := 20
		if strong {
			owner(30, defaultGachaCompanions[2], defaultGachaCompanions[3])
			owner(40, defaultGachaCompanions...)
			want = 30
		}
		h, err := m.session().History(t.Context(), serverProfile{})
		if err != nil || len(h[6]) != 1 {
			t.Fatal(h, err)
		}
		g := h[6][0]
		if g.Gid != want || g.Time != 1777777000 || !slices.Equal(g.Ids, []int{101, 105, 103}) || string(g.NextPackage) != `["value",true]` {
			t.Fatalf("%+v", g)
		}
	}
	m := newGameFixture()
	_, err := m.session().History(t.Context(), serverProfile{})
	if err == nil || err.Error() != "未找到 Lua 字段字符串 _mapGachaHistory" {
		t.Fatal(err)
	}
	m.val(fixtureMap{{defaultGachaField, fixtureMap{{5, fixtureList{}}}}})
	_, err = m.session().History(t.Context(), serverProfile{})
	if err == nil || !strings.Contains(err.Error(), "不支持的抽卡分类 5") {
		t.Fatal(err)
	}
}

func TestHistoryLegacyMetadata(t *testing.T) {
	data := []byte(`{"Gid":4,"Time":123,"Ids":[7,2],"NextPackage":null,"meta":{"n":9007199254740993}}`)
	var g historyGroup
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	if string(g.NextPackage) != "null" || string(g.Extra["meta"]) != `{"n":9007199254740993}` {
		t.Fatal(g)
	}
	var round historyGroup
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &round); err != nil || !reflect.DeepEqual(g, round) {
		t.Fatal(string(b), round, err)
	}
	if err = json.Unmarshal([]byte(`{"Ids":[9]}`), &g); err != nil || g.NextPackage != nil || g.Extra != nil {
		t.Fatal(g, err)
	}
}

func TestGameAffinityConfigMode(t *testing.T) {
	m := newGameFixture()
	m.val(fixtureMap{{charField, fixtureMap{{1, fixtureMap{{"decoy", 1}}}}}})
	m.val(fixtureMap{{charField, fixtureMap{
		{202, fixtureMap{{"nAffinityLevel", 12}, {"nAffinityExp", 2}, {"bIsFavorite", true}}},
		{90, fixtureMap{{"nId", 101}, {"nAffinityLevel", 11}, {"nAffinityExp", 1}}},
		{88, fixtureMap{{"nAffinityLevel", 5}, {"nAffinityExp", 20}}},
	}}})
	row := func(level, need, id, spaces int) {
		m.alloc(0, 1024)
		fields := fixtureMap{{"NeedExp", need}}
		for i := 0; i < spaces; i++ {
			fields = append(fields, luaPair{fmt.Sprintf("unused%d", i), 0})
		}
		fields = append(fields, luaPair{"AffinityLevel", level}, luaPair{"Id", id})
		m.val(fields)
	}
	row(12, 99, 4012, 0)
	row(12, 8, 2012, 2)
	row(11, 3, 2011, 0)
	row(12, 3, 2012, 1)
	rows, err := m.session().Affinity(t.Context(), fixtureCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	want := []AffinityEntry{{ID: 202, Name: "旅人 202", Level: 12, Exp: 2, Need: 3, Ratio: .6667, Favorite: true}, {ID: 101, Name: "旅人 101", Level: 11, Exp: 1, Need: 3, Ratio: .3333}, {ID: 88, Name: "旅人 88", Level: 5, Exp: 20}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows %+v", rows)
	}
}

func fixtureLangTable(entries fixtureMap) fixtureMap {
	return fixtureMap{{"meta", fixtureMap{{"lang", entries}}}}
}

func fixtureRegistry(m *fixtureMemory) {
	// Mix unknown fixed64 and fixed32 fields with varints and a length-delimited decimal.
	proto := []byte{0x09, 0xff, 1, 2, 3, 4, 5, 6, 7, 0x10, 0x81, 0x01, 0x1d, 8, 9, 10, 11, 0x20, 57, 0x32, 4, '1', '2', '.', '5'}
	raw := m.raw(proto, true)
	tables := fixtureMap{
		{"UIText", fixtureLangTable(fixtureMap{{"Talent.101.1", "overridden"}, {"UIText.Attr_Hp.1", "生命"}, {"UIText.Enums_Effect_57.1", "技能伤害"}, {"UIText.Enums_Effect_86.1", "援护"}, {"UIText.Enums_Effect_87.1", "主控"}, {"UIText.Char_Skill_Type_2.1", "主控技"}, {"UIText.Equipment_AttrTag_4.1", "支援潜能"}})},
		{"Talent", fixtureLangTable(fixtureMap{{"Talent.101.1", "天赋"}, {"Talent.101.2", " <b>加成</b>&Param12& "}})},
		{"Item", fixtureLangTable(fixtureMap{{"Talent.101.1", "最终天赋"}, {"Item.161.1", " <i>优叶</i> "}, {"Item.161.2", "描述"}, {"Item.214002.1", "&Param1&曲"}, {"Item.161.11", "忽略"}, {"Item.89113.1", "星之声"}})},
		{"CharGemAttrValue", fixtureMap{{"raw", fixtureMap{{10804, raw}, {6301, raw}, {1234, m.raw([]byte{0x10, 0x80}, false)}}}}},
	}
	m.val(fixtureMap{{"DataTable", fixtureMap{{"UIText", 0}}}})
	m.val(fixtureMap{{"DataTable", tables}})
}

func TestGameRosterConfigsAndEquipment(t *testing.T) {
	m := newGameFixture()
	fixtureRegistry(m)
	character := fixtureMap{{"nId", 144}, {"nLevel", 90}, {"nAdvance", 6}, {"bIsFavorite", true}, {"tbSkillLvs", fixtureList{1, 2, 10}}}
	skill := fixtureList{fixtureMap{{"TypeId", 23}, {"Id", 2303}, {"AttrTypeFirstSubtype", 2}}}
	potential := fixtureList{fixtureMap{{"Id", 5401}, {"Tag", 4}, {"Level", 2}, {"AttrTypeFirstSubtype", 13}}}
	emblem := fixtureMap{{"sName", "装备中"}, {"nType", 3}, {"nGemId", 100}, {"nGenerateId", 200}, {"nRefreshId", 300}, {"bLock", true}, {"sIcon", "icon"}, {"sDesc", "desc"},
		{"tbRandomAttr", fixtureList{fixtureMap{{"AttrId", 10804}, {"Value", 2.5}, {"CfgValue", 4}}, fixtureMap{{"AttrId", 8601}, {"Value", 2}}}},
		{"tbSkillAffix", skill}, {"tbPotentialAffix", potential}, {"tbAffix", fixtureList{10807, 6301, 2303, 5401}}, {"tbAlterAffix", fixtureList{72}},
		{"tbUpgradeCount", fixtureList{2, 3}}, {"tbAlterUpgradeCount", fixtureList{4}}}
	node := func(id int) fixtureMap { return fixtureMap{{"nId", id}} }
	m.val(fixtureMap{
		{charField, fixtureMap{{144, character}}},
		{talentField, fixtureMap{{144, fixtureMap{{"nAllNormalCount", 4}, {"nMaxNormalCount", 50}, {"tbActiveTalent", fixtureMap{{101, false}}}}}}},
		{fateField, fixtureMap{{144, fixtureList{708}}}},
		{equipField, fixtureMap{{144, fixtureMap{{1, fixtureMap{{1, fixtureMap{{"sName", "库存"}}}, {3, emblem}}}}}}},
		{slotsField, fixtureMap{{1, fixtureMap{{"UnlockLevel", 70}}}}},
		{presetField, fixtureMap{{144, fixtureMap{{2, fixtureMap{{"tbSlot", fixtureMap{{1, 3}}}}}}}}},
		{selectedField, fixtureMap{{144, 2}}},
		{potentialField, fixtureMap{{144, fixtureMap{{"master", fixtureList{fixtureList{node(89113), node(81002)}}}, {"assist", fixtureList{fixtureList{node(89113)}}}}}}},
	})
	s := m.session()
	var logs []string
	rows, err := s.Roster(t.Context(), fixtureCatalog{}, func(msg string) { logs = append(logs, msg) })
	if err != nil || len(rows) != 1 || len(logs) != 4 || logs[1] != "已定位 8 张数据表，正在解析角色与纹章" {
		t.Fatal(rows, logs, err)
	}
	r := rows[0]
	if r.ID != 144 || r.Level != 90 || r.Advance != 6 || !r.Favorite || !slices.Equal(r.Skills, []int{1, 2, 10}) {
		t.Fatal(r)
	}
	if !reflect.DeepEqual(r.Talent, Talent{4, 50, []int{101}, []string{"最终天赋"}, []string{"加成…"}, []int{708}}) {
		t.Fatal(r.Talent)
	}
	if !reflect.DeepEqual(r.Slots, []Slot{{1, "尖章", 70}}) || !slices.Equal(r.Potentials["common"], []string{"星之声"}) {
		t.Fatal(r.Slots, r.Potentials)
	}
	if len(r.Emblems) != 2 || r.Emblems[1].Active || r.Emblems[1].Index != 1 {
		t.Fatal(r.Emblems)
	}
	e := r.Emblems[0]
	if e.Type != 3 || e.Slot != 1 || e.TypeName != "尖章" || e.SlotName != "尖章" || !e.Active || e.Index != 3 || e.Preset != 2 || !e.Locked || e.GemID != 100 || e.GenerateID != 200 || e.RefreshID != 300 || e.Icon != "icon" || e.Desc != "desc" {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(e.Attrs, []EmblemAttr{{10804, 2.5, 4, "技能伤害"}, {6301, 12.5, 12.5, "生命"}, {8601, 2, 0, "援护"}}) {
		t.Fatalf("attrs %+v", e.Attrs)
	}
	if !slices.Equal(e.Upgrades, []int{2, 3}) || !slices.Equal(e.AlterUpgrades, []int{4}) || !slices.Equal(e.AlterAffixes, []int{72}) || !slices.Equal(e.AffixNames, []string{"技能伤害", "生命", "援护"}) {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(e.SkillAffixes, []SkillAffix{{23, 2303, 3, "主控技等级提升 +3级"}}) {
		t.Fatal(e.SkillAffixes)
	}
	if len(e.PotentialAffixes) != 1 {
		t.Fatal(e.PotentialAffixes)
	}
	p := e.PotentialAffixes[0]
	if p.Tag != 4 || p.Level != 2 || p.Category != "支援潜能" || p.PotentialID == nil || *p.PotentialID != 89113 || p.Name != "星之声等级 +2" {
		t.Fatal(p)
	}
	l := s.reader(t.Context())
	cfg := l.rosterConfig(l.registry())
	if _, ok := cfg.attrs[1234]; ok || cfg.attrs[10804].typeID != 129 || cfg.attrName(8601, 2) != "主控" {
		t.Fatal(cfg.attrs)
	}
	names, err := s.ItemNames(t.Context(), []int{161, 214002})
	if err != nil || !reflect.DeepEqual(names, map[int]string{161: "优叶", 214002: "…曲"}) {
		t.Fatal(names, err)
	}
	names, err = s.ItemNames(t.Context(), []int{})
	if err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
}

func TestGameRosterOptionalAndCancellation(t *testing.T) {
	m := newGameFixture()
	s := m.session()
	if _, err := s.Roster(t.Context(), fixtureCatalog{}, nil); err == nil || err.Error() != missingCharMap {
		t.Fatal(err)
	}
	m.val(fixtureMap{{charField, fixtureMap{{101, fixtureMap{{"nLevel", 90}, {"tbSkillLvs", fixtureList{6, 7}}}}, {102, fixtureMap{{"nLevel", 90}, {"nAdvance", 3}}}}}})
	rows, err := s.Roster(t.Context(), fixtureCatalog{}, nil)
	if err != nil || len(rows) != 2 || rows[0].ID != 102 || !slices.Equal(rows[1].Skills, []int{6, 7}) {
		t.Fatal(rows, err)
	}
	data, err := json.Marshal(rows)
	if err != nil || strings.Contains(string(data), "null") {
		t.Fatal(string(data), err)
	}
	names, err := s.ItemNames(t.Context(), nil)
	if err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.VerifyUID(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := s.History(ctx, serverProfile{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, _, err := s.Language(ctx, "en"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestGamePotentialGroupsAndAffixFallback(t *testing.T) {
	m := newGameFixture()
	l := m.session().reader(t.Context())
	branch := func(ids ...int) fixtureList {
		nodes := fixtureList{}
		for _, id := range ids {
			nodes = append(nodes, fixtureMap{{"nId", id}})
		}
		return fixtureList{nodes}
	}
	root := m.val(fixtureMap{
		{"master", branch(70225, 70124, 70123, 70122, 70121, 70120, 70121)},
		{"assist", branch(70225, 80139, 80138, 80137, 80136, 80135)},
	})
	lists := l.potentials(root.bits)
	if !slices.Equal(lists["master_specific"], []int{70120, 70121, 70122, 70123}) ||
		!slices.Equal(lists["assist_specific"], []int{80135, 80136, 80137, 80138}) ||
		!slices.Equal(lists["common"], []int{70225}) {
		t.Fatal(lists)
	}
	for _, tc := range []struct{ id, subtype, want int }{
		{4006, 0, 70225}, {4104, 0, 70123}, {4601, 0, 70124}, {4701, 0, 80135},
		{4801, 0, 80139}, {5401, 0, 70225}, {4001, 39, 80139}, {4001, 139, 80139},
		{5400, 0, 0}, {5499, 0, 0},
	} {
		p := potentialDetail(map[string]int{"Id": tc.id, "AttrTypeFirstSubtype": tc.subtype}, rosterConfig{}, lists)
		if tc.want == 0 {
			if p.PotentialID != nil {
				t.Fatal(tc, p)
			}
		} else if p.PotentialID == nil || *p.PotentialID != tc.want {
			t.Fatal(tc, p)
		}
	}
}

func TestGameUIDAmbiguousCandidateTables(t *testing.T) {
	for _, field := range []string{"_uid", "_roleUid", "learnedField"} {
		for _, learned := range []bool{false, true} {
			hint := ""
			if learned {
				hint = field
			} else if field == "learnedField" {
				continue
			}
			m := newGameFixture()
			for _, uid := range []int{10000001, 10000001, 10000002} {
				// Independent string objects with the same Lua field name.
				m.table(nil, []luaSlot{{key: m.raw([]byte(field), false), value: m.val(uid)}})
			}
			id, err := m.session().VerifyUID(t.Context(), hint)
			if err == nil || !id.Ambiguous || id.UID != "" {
				t.Fatalf("field %q hint %q: %+v, %v", field, hint, id, err)
			}
		}
	}
}

func TestHistoryRejectsUnreadablePullSlot(t *testing.T) {
	for _, hash := range []bool{false, true} {
		m := newGameFixture()
		ids := fixtureList{101, 102, 103, 104, 105, 106, 107, 108, 109, 110}
		var value tValue
		if hash {
			var pairs fixtureMap
			for i, id := range ids {
				pairs = append(pairs, luaPair{i + 1, id})
			}
			value = m.val(pairs)
		} else {
			value = m.val(ids)
		}
		m.val(fixtureMap{{defaultGachaField, fixtureList{fixtureMap{{"Gid", 10900}, {"Time", 123}, {"Ids", value}}}}})
		session := m.session()
		h, err := session.reader(t.Context()).header(value.bits)
		storageOK(t, err)
		offset, source, size, width := 16, h.array, h.arraySize*16, 16
		if hash {
			offset, source, size, width = 24, h.nodes, h.nodeCount*32, 32
		}
		// Put the IDs in a separate allocation so the hole affects only the
		// history payload, leaving table discovery and adjacent slots readable.
		part := fixtureBlock{base: 0xa000000, data: make([]byte, size)}
		storageOK(t, m.Read(source, part.data))
		m.blocks = append(m.blocks, part)
		little.PutUint64(m.blocks[1].data[value.bits-m.blocks[1].base+uint64(offset):], part.base)
		m.holes = []memoryRegion{{Base: part.base + uint64(5*width), Size: uint64(width)}}
		data, err := session.History(t.Context(), serverProfile{})
		if err == nil || !strings.Contains(err.Error(), "partial page") || data != nil {
			t.Fatalf("hash=%v: %v, %v", hash, data, err)
		}
		m.holes = nil
		data, err = session.History(t.Context(), serverProfile{})
		storageOK(t, err)
		if groups, pulls := archiveCounts(data); groups != 1 || pulls != 10 {
			t.Fatalf("hash=%v: %v", hash, data)
		}
	}
}

func TestAttrProtoRejectsInvalidTail(t *testing.T) {
	for _, tail := range [][]byte{
		{0, 0}, {1, 0, 0, 0, 0, 0, 0, 0, 0}, {2, 0}, {5, 0, 0, 0, 0},
		{11}, {12}, {14}, {15},
	} {
		data := append([]byte{16, 42}, tail...)
		if row, err := parseAttrProto(data); err == nil || row != (gameAttrConfig{}) {
			t.Fatalf("accepted partial row with tail %v: %+v, %v", tail, row, err)
		}
	}
}
