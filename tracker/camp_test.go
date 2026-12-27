package tracker

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCampNativeMirror(t *testing.T) {
	for _, region := range []string{"cn", "bili", "tw", "jp", "intl", "kr"} {
		t.Run(region, func(t *testing.T) {
			dir := t.TempDir()
			const uid = "1234567"
			ctx := t.Context()
			pulls := []CampGroup{{1, 10001, 1700000101, []int{166, 121}}}
			aff := []AffinityEntry{{ID: 166, Name: "小禾（圣夜）", Level: 23, Exp: 2, Need: 10, Ratio: 0.2}}
			if err := RestoreCamp(ctx, dir, region, uid, pulls, aff, 1700000101000); err != nil {
				t.Fatal(err)
			}
			read := func() []byte {
				b, err := os.ReadFile(filepath.Join(dir, uid+".json"))
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			old := read()
			if err := RestoreCamp(ctx, dir, region, "9876543", pulls, aff, 1700000101000); err == nil {
				t.Fatal("replaced another account")
			}
			found, err := LegacyCampGroups(dir, uid)
			if err != nil || len(found) != 1 || !slices.Equal(found[0].IDs, pulls[0].IDs) || !bytes.Equal(old, read()) {
				t.Fatal("unsafe old archive handling", err)
			}
			client, err := Start(ctx, Options{OutputDir: dir, Offline: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close(context.Background())
			app, err := client.AppState(ctx)
			if err != nil || app.Summary.UID != uid {
				t.Fatal("missing UID", err)
			}
			data, err := client.AffinityLoad(ctx)
			if err != nil || data.UID != uid || len(data.Entries) != 1 || data.Entries[0].Level != 23 {
				t.Fatal("affinity restore", data, err)
			}
		})
	}
}

func campFixture(m *fixtureMemory, uid int, complete bool) {
	base := fixturePlayer(uid)
	base[2].value = 51
	if complete {
		base = append(base, fixtureMap{{"_sSignature", ""}, {"_nTitlePrefix", 9}, {"_nTitleSuffix", 2}, {"_nHeadIconId", 15603}, {"_tbCoreTeam", fixtureList{166, 156}}, {"_tbHonorTitle", fixtureList{112166, 0, 203}}, {"_tbHonorTitleList", fixtureList{fixtureMap{{"Id", 203}, {"Lv", 4}}}}}...)
	}
	char := func(id, level int) fixtureMap {
		return fixtureMap{{"nId", id}, {"nLevel", 90}, {"nSkinId", id*100 + 1}, {"nAffinityLevel", level}, {"nAffinityExp", 2}}
	}
	group := fixtureMap{{"Gid", 10001}, {"Time", 1777777000}, {"Ids", fixtureList{166, 156}}}
	m.val(fixtureMap{{"PlayerData", fixtureMap{{"Base", base}, {"Char", fixtureMap{{"_mapChar", fixtureMap{{156, char(156, 22)}, {166, char(166, 68)}}}}}, {"Gacha", fixtureMap{{defaultGachaField, fixtureMap{{1, fixtureList{group}}}}}}}}})
}
func TestCampProfile(t *testing.T) {
	for _, region := range []string{"cn", "bili", "jp", "tw", "intl", "kr"} {
		t.Run(region, func(t *testing.T) {
			m := newGameFixture()
			campFixture(m, 1234567, true)
			l := m.session().reader(t.Context())
			root, err := l.findCampRoot()
			if err != nil {
				t.Fatal(err)
			}
			cat, err := loadCatalog("", serverProfiles[campCatalog(region)])
			if err != nil {
				t.Fatal(err)
			}
			r, err := l.campRead(root, cat, true)
			if err != nil || r.UID != "1234567" || !r.Profile.Complete() || *r.Profile.Signature != "" || *r.Profile.TitleSuffix != 2 || len(r.Affinity) != 2 || len(r.History) != 1 || !slices.Equal(r.History[0].IDs, []int{166, 156}) {
				t.Fatal(r, err)
			}
			if !slices.Equal(*r.Profile.Titles, []CampTitle{{112166, 68}, {0, 0}, {203, 4}}) || (*r.Profile.Members)[0].ID != 166 || (*r.Profile.Members)[1].Level != 90 {
				t.Fatal(r.Profile)
			}
			r, err = l.campRead(root, cat, false)
			if err != nil || r.History != nil || r.Affinity != nil {
				t.Fatal("unbound", r, err)
			}
			root.uid = "99999"
			if _, err = l.campRead(root, cat, true); err == nil {
				t.Fatal("accepted switched account")
			}
			campFixture(m, 1234568, true)
			if _, err = l.findCampRoot(); err == nil {
				t.Fatal("ambiguous player")
			}
		})
	}
}
func TestCampMissingFields(t *testing.T) {
	m := newGameFixture()
	campFixture(m, 65789, false)
	l := m.session().reader(t.Context())
	root, err := l.findCampRoot()
	if err != nil {
		t.Fatal(err)
	}
	p := l.campProfile(root, fixtureCatalog{})
	if p.Complete() || p.Signature != nil || p.Titles != nil || p.Members != nil {
		t.Fatal(p)
	}
}

func TestCampUnavailableTitleLevel(t *testing.T) {
	for _, empty := range []bool{false, true} {
		m := newGameFixture()
		base := fixturePlayer(123456)
		slots := fixtureList{112166}
		if empty {
			slots = fixtureList{}
		}
		base = append(base, fixtureMap{{"_tbHonorTitle", slots}}...)
		m.val(fixtureMap{{"PlayerData", fixtureMap{{"Base", base}}}})
		l := m.session().reader(t.Context())
		root, err := l.findCampRoot()
		if err != nil {
			t.Fatal(err)
		}
		p := l.campProfile(root, fixtureCatalog{})
		if (p.Titles != nil) != empty {
			t.Fatal("unknown title rank confused with unequip")
		}
	}
}
