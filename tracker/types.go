package tracker

import "encoding/json"

type Ready struct {
	ProtocolVersion int `json:"protocolVersion"`
}

type Operation struct {
	OperationID string `json:"operationId"`
}

type JobResultEvent struct {
	Operation
	Result json.RawMessage `json:"result"`
}

type Changed struct {
	Busy bool `json:"busy"`
}

type TaskState string

const (
	TaskRunning   TaskState = "running"
	TaskSucceeded TaskState = "succeeded"
	TaskFailed    TaskState = "failed"
	TaskCancelled TaskState = "cancelled"
)

type Task struct {
	ID         string    `json:"id"`
	Label      string    `json:"label"`
	State      TaskState `json:"state"`
	Logs       []TaskLog `json:"logs"`
	Exclusive  bool      `json:"exclusive"`
	StartedAt  string    `json:"startedAt"`
	Error      string    `json:"error,omitempty"`
	FinishedAt string    `json:"finishedAt,omitempty"`
}

type TaskLog struct {
	Time    string `json:"time"`
	Message string `json:"message"`
}

type Preferences struct {
	ColorMode     string `json:"color_mode"`
	AutoUpdate    bool   `json:"auto_update"`
	UpdateChannel string `json:"update_channel"`
	PoolColumns   *int   `json:"pool_columns"`
}

type PreferencesPatch struct {
	ColorMode     *string `json:"color_mode,omitempty"`
	AutoUpdate    *bool   `json:"auto_update,omitempty"`
	UpdateChannel *string `json:"update_channel,omitempty"`
	// A nil outer pointer leaves the setting unchanged. A nil inner pointer selects automatic layout.
	PoolColumns **int `json:"pool_columns,omitempty"`
}

type AppState struct {
	ProtocolVersion int             `json:"protocolVersion"`
	Version         string          `json:"version"`
	Busy            bool            `json:"busy"`
	Offline         bool            `json:"offline"`
	Preferences     Preferences     `json:"preferences"`
	Accounts        []Account       `json:"accounts"`
	ActiveAccount   string          `json:"activeAccount"`
	Server          string          `json:"server"`
	ServerManual    bool            `json:"serverManual"`
	Servers         []Server        `json:"servers"`
	ArchivePath     string          `json:"archivePath"`
	Summary         Summary         `json:"summary"`
	Tasks           []Task          `json:"tasks"`
	OutputPath      string          `json:"outputPath"`
	Packaged        bool            `json:"packaged"`
	Update          json.RawMessage `json:"update,omitempty"`
}

type Lifecycle struct {
	Busy   bool `json:"busy"`
	Update struct {
		Status string `json:"status"`
	} `json:"update"`
}

type Account struct {
	Key    string `json:"key"`
	UID    string `json:"uid"`
	Name   string `json:"name"`
	Label  string `json:"label"`
	Groups int    `json:"groups"`
}

type Server struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type Summary struct {
	Four       int            `json:"four,omitempty"`
	UID        string         `json:"uid"`
	Pulls      int            `json:"pulls"`
	Five       int            `json:"five"`
	Rate       float64        `json:"rate"`
	Average    *float64       `json:"average"`
	Groups     int            `json:"groups"`
	Categories []Category     `json:"categories"`
	Activity   []ActivityPool `json:"activity"`
	FirstTime  int64          `json:"firstTime"`
	LastTime   int64          `json:"lastTime"`
}

type Category struct {
	SinceFive *int     `json:"sinceFive,omitempty"`
	PityKnown bool     `json:"pityKnown,omitempty"`
	Key       string   `json:"key"`
	Name      string   `json:"name"`
	Pulls     int      `json:"pulls"`
	Five      int      `json:"five"`
	Pity      int      `json:"pity"`
	Limit     int      `json:"limit"`
	Average   *float64 `json:"average"`
}

type ActivityPool struct {
	GID       int    `json:"gid"`
	Name      string `json:"name"`
	Pulls     int    `json:"pulls"`
	FiveStars int    `json:"five_stars"`
	Start     int64  `json:"start"`
	End       int64  `json:"end"`
}

type HomeSummary struct {
	AccountKey string       `json:"accountKey"`
	UID        string       `json:"uid"`
	Roster     CacheSummary `json:"roster"`
	Affinity   CacheSummary `json:"affinity"`
	RecentFive []RecentFive `json:"recentFive"`
}

type CacheSummary struct {
	Available    bool       `json:"available"`
	Count        int        `json:"count"`
	HighestLevel int        `json:"highestLevel"`
	UpdatedAt    string     `json:"updatedAt"`
	Portraits    []Portrait `json:"portraits"`
	Emblems      int        `json:"emblems"`
	Error        string     `json:"error,omitempty"`
}

type Portrait struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"`
}

type RecentFive struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	ItemID   int    `json:"itemId"`
	Time     int64  `json:"time"`
	PoolName string `json:"poolName"`
	Result   string `json:"result"`
}

type RecordsMode string

const (
	RecordsFive RecordsMode = "five"
	RecordsAll  RecordsMode = "all"
)

type RecordsQueryParams struct {
	Category  string      `json:"category,omitempty"`
	Query     string      `json:"query,omitempty"`
	Page      int         `json:"page,omitempty"`
	PageSize  int         `json:"pageSize,omitempty"`
	Mode      RecordsMode `json:"mode,omitempty"`
	GID       *int        `json:"gid,omitempty"`
	FourOnly  bool        `json:"fourOnly,omitempty"`
	Analyze   bool        `json:"analyze,omitempty"`
	FiveOnly  bool        `json:"fiveOnly,omitempty"`
	Ascending bool        `json:"ascending,omitempty"`
}

// RecordsQueryResult fills Pools in five mode (the default) or Records in all mode.
type RecordsQueryResult struct {
	Analysis *DrawReport
	Pools    []Pool
	Records  []Record
	PageInfo
}

type PageInfo struct {
	Total    int `json:"total"`
	Page     int `json:"page"`
	PageSize int `json:"pageSize"`
}

type Pool struct {
	GID          int         `json:"gid"`
	Name         string      `json:"name"`
	Category     string      `json:"category"`
	Pulls        int         `json:"pulls"`
	Five         int         `json:"five"`
	Activity     bool        `json:"activity"`
	Start        string      `json:"start"`
	End          string      `json:"end"`
	LastTime     int64       `json:"lastTime"`
	Well         bool        `json:"well"`
	Entries      []PoolEntry `json:"entries"`
	EntriesTotal int         `json:"entriesTotal"`
}

type PoolEntry struct {
	Partial  bool   `json:"partial,omitempty"`
	ItemID   int    `json:"itemId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Time     int64  `json:"time"`
	Interval *int   `json:"interval"`
	Reward   bool   `json:"reward"`
	Result   string `json:"result"`
}

type Record struct {
	Partial bool `json:"partial,omitempty"`
	RecentFive
	GID      int    `json:"gid"`
	Category string `json:"category"`
	Five     bool   `json:"five"`
	Activity bool   `json:"activity"`
	Interval *int   `json:"interval"`
}

type CaptureResult struct {
	UID      string   `json:"uid"`
	Pulls    int      `json:"pulls"`
	Warnings []string `json:"warnings"`
}

type ImportResult struct {
	Files    []ImportedFile `json:"files"`
	Failures []string       `json:"failures"`
}

type ImportedFile struct {
	Name        string `json:"name"`
	UID         string `json:"uid"`
	AddedGroups int    `json:"addedGroups"`
	AddedPulls  int    `json:"addedPulls"`
}

type ExportResult struct {
	Files []string `json:"files"`
}

type PathResult struct {
	Path string `json:"path"`
}

type AffinityData struct {
	Version   int             `json:"version,omitempty"`
	UID       string          `json:"uid"`
	UpdatedAt string          `json:"updatedAt"`
	Entries   []AffinityEntry `json:"entries"`
	Path      string          `json:"path"`
}

type AffinityEntry struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	Level    int     `json:"level"`
	Exp      int     `json:"exp"`
	Need     int     `json:"need"`
	Ratio    float64 `json:"ratio"`
	Favorite bool    `json:"favorite"`
}

type RosterData struct {
	Version    int         `json:"version,omitempty"`
	UID        string      `json:"uid"`
	UpdatedAt  string      `json:"updatedAt"`
	Characters []Character `json:"characters"`
	Path       string      `json:"path"`
}

type Character struct {
	ID         int                 `json:"id"`
	Name       string              `json:"name"`
	Level      int                 `json:"level"`
	Advance    int                 `json:"advance"`
	Favorite   bool                `json:"favorite"`
	Skills     []int               `json:"skills"`
	Talent     Talent              `json:"talent"`
	Emblems    []Emblem            `json:"emblems"`
	Slots      []Slot              `json:"slots"`
	Potentials map[string][]string `json:"potentials"`
}

type Talent struct {
	Active int      `json:"active"`
	Max    int      `json:"max"`
	Nodes  []int    `json:"nodes"`
	Names  []string `json:"names"`
	Descs  []string `json:"descs"`
	Fate   []int    `json:"fate"`
}

type Slot struct {
	Slot        int    `json:"slot"`
	Name        string `json:"name"`
	UnlockLevel int    `json:"unlockLevel"`
}

type Emblem struct {
	Slot             int              `json:"slot"`
	SlotName         string           `json:"slotName"`
	Index            int              `json:"index"`
	Preset           int              `json:"preset"`
	Type             int              `json:"type"`
	TypeName         string           `json:"typeName"`
	GemID            int              `json:"gemId"`
	GenerateID       int              `json:"generateId"`
	RefreshID        int              `json:"refreshId"`
	Name             string           `json:"name"`
	Icon             string           `json:"icon"`
	Desc             string           `json:"desc"`
	Active           bool             `json:"active"`
	Locked           bool             `json:"locked"`
	Upgrades         []int            `json:"upgrades"`
	AlterUpgrades    []int            `json:"alterUpgrades"`
	Affixes          []int            `json:"affixes"`
	AlterAffixes     []int            `json:"alterAffixes"`
	AffixNames       []string         `json:"affixNames"`
	Attrs            []EmblemAttr     `json:"attrs"`
	SkillAffixes     []SkillAffix     `json:"skillAffixes"`
	PotentialAffixes []PotentialAffix `json:"potentialAffixes"`
}

type EmblemAttr struct {
	AttrID   int     `json:"attrId"`
	Value    float64 `json:"value"`
	CfgValue float64 `json:"cfgValue"`
	Name     string  `json:"name"`
}

type SkillAffix struct {
	TypeID int    `json:"typeId"`
	ID     int    `json:"id"`
	Level  int    `json:"level"`
	Name   string `json:"name"`
}

type PotentialAffix struct {
	SkillAffix
	Tag           int    `json:"tag"`
	Category      string `json:"category"`
	PotentialID   *int   `json:"potentialId"`
	PotentialName string `json:"potentialName"`
}

type CalendarData struct {
	Items     []CalendarItem `json:"items"`
	UpdatedAt int64          `json:"updatedAt"`
	Loading   bool           `json:"loading"`
	Stale     bool           `json:"stale"`
	Error     string         `json:"error"`
	Offline   bool           `json:"offline"`
	Source    string         `json:"source"`
	SourceURL string         `json:"sourceUrl"`
}

type CalendarItem struct {
	ID               int    `json:"id"`
	Name             string `json:"name"`
	Title            string `json:"title"`
	Kind             string `json:"kind"`
	StartAt          int64  `json:"startAt"`
	EndAt            int64  `json:"endAt"`
	StartApproximate bool   `json:"startApproximate"`
	Description      string `json:"description"`
	URL              string `json:"url"`
	Cover            string `json:"cover"`
}

type CalendarRefreshResult struct {
	Operation
	Loading bool `json:"loading,omitempty"`
	Cached  bool `json:"cached,omitempty"`
}

type OKResult struct {
	OK bool `json:"ok"`
}

type UIDResult struct {
	UID string `json:"uid"`
}

type Process struct {
	Name string `json:"name"`
	PID  int    `json:"pid"`
	Path string `json:"path"`
}

type ResourcesSyncResult struct {
	Pending       bool `json:"pending,omitempty"`
	Deferred      bool `json:"deferred,omitempty"`
	Offline       bool `json:"offline,omitempty"`
	Registered    int  `json:"registered,omitempty"`
	Downloaded    int  `json:"downloaded,omitempty"`
	NamesFromGame int  `json:"namesFromGame,omitempty"`
	Failed        int  `json:"failed,omitempty"`
}
