package tracker

import (
	"context"
	"encoding/json"
)

type serverProfile struct {
	Key, Label, APILang string
	ClientNames         []string
	GachaField          string
	GachaCompanions     []string
}

type historyGroup struct {
	Gid         int
	Time        int64
	Ids         []int
	NextPackage json.RawMessage            `json:",omitempty"`
	Extra       map[string]json.RawMessage `json:"-"`
}

func (g *historyGroup) UnmarshalJSON(data []byte) error {
	type known historyGroup
	var fields known
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var extra map[string]json.RawMessage
	if err := json.Unmarshal(data, &extra); err != nil {
		return err
	}
	for _, key := range []string{"Gid", "Time", "Ids", "NextPackage"} {
		delete(extra, key)
	}
	if len(extra) > 0 {
		fields.Extra = extra
	}
	*g = historyGroup(fields)
	return nil
}

func (g historyGroup) MarshalJSON() ([]byte, error) {
	type known historyGroup
	data, err := json.Marshal(known(g))
	if err != nil || len(g.Extra) == 0 {
		return data, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for k, v := range g.Extra {
		switch k {
		case "Gid", "Time", "Ids", "NextPackage":
			continue
		}
		fields[k] = v
	}
	return json.Marshal(fields)
}

type history map[int][]historyGroup

type identity struct {
	UID, Field       string
	CreationTime     uint64
	Found, Ambiguous bool
	Summary          string
}
type uidCandidate struct{ Field, UID string }
type uidSearchResult struct {
	UID, Field                string
	Candidates                []uidCandidate
	Ambiguous, BudgetExceeded bool
}
type poolInfo struct {
	Name, Start, End, UP, Type string
	SecondaryUP                string        `json:"secondary_up,omitempty"`
	ChoiceReward               *choiceReward `json:"choice_reward,omitempty"`
}

type choiceReward struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type catalogLookup interface {
	TravelerName(int) string
	ItemName(int) string
	ItemKind(int) string
	IsFiveStar(int) bool
	Rarity(int) int
	IsGachaItem(int) bool
	PoolInfo(int) (poolInfo, bool)
	BannerType(int) string
	IsActivityPool(int) bool
	PoolDisplayName(int) string
}

type memoryRegion struct {
	Base, Size    uint64
	Protect, Type uint32
}

// Regions returns readable regions in ascending address order. Read must fill
// the entire buffer or return an error, including when a page disappears.
type memoryReader interface {
	Regions() []memoryRegion
	Read(address uint64, dest []byte) error
}

type gameReader interface {
	Processes(context.Context) ([]Process, error)
	Open(context.Context, int) (gameSession, error)
}

type gameSession interface {
	Close() error
	VerifyUID(context.Context, string) (identity, error)
	CreationTime() (uint64, error)
	Language(context.Context, string) (language, marker string, err error)
	History(context.Context, serverProfile) (history, error)
	Affinity(context.Context, catalogLookup) ([]AffinityEntry, error)
	Roster(context.Context, catalogLookup, func(string)) ([]Character, error)
	ItemNames(context.Context, []int) (map[int]string, error)
}
