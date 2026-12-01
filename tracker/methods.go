package tracker

import "context"

func callResult[T any](ctx context.Context, c *Client, method string, params any) (T, error) {
	var result T
	err := c.Call(ctx, method, params, &result)
	return result, err
}

func runJobResult[T any](ctx context.Context, c *Client, method string, params any) (T, error) {
	var result T
	err := c.RunJob(ctx, method, params, &result)
	return result, err
}

// RecordsQuery decodes rows using the requested mode. An empty mode selects pools.
func (c *Client) RecordsQuery(ctx context.Context, params RecordsQueryParams) (RecordsQueryResult, error) {
	if params.Mode == RecordsAll {
		page, err := callResult[recordPage[Record]](ctx, c, "records.query", params)
		return RecordsQueryResult{Records: page.Items, PageInfo: page.PageInfo}, err
	}
	page, err := callResult[recordPage[Pool]](ctx, c, "records.query", params)
	return RecordsQueryResult{Pools: page.Items, PageInfo: page.PageInfo}, err
}

type recordPage[T any] struct {
	Items []T `json:"items"`
	PageInfo
}

func (c *Client) AppState(ctx context.Context) (AppState, error) {
	return callResult[AppState](ctx, c, "app.state", nil)
}

func (c *Client) AppLifecycle(ctx context.Context) (Lifecycle, error) {
	return callResult[Lifecycle](ctx, c, "app.lifecycle", nil)
}

func (c *Client) AppShutdown(ctx context.Context) (OKResult, error) {
	return callResult[OKResult](ctx, c, "app.shutdown", nil)
}

func (c *Client) HomeSummary(ctx context.Context) (HomeSummary, error) {
	return callResult[HomeSummary](ctx, c, "home.summary", nil)
}

func (c *Client) RecordsCapture(ctx context.Context, pid int) (CaptureResult, error) {
	params := struct {
		PID int `json:"pid"`
	}{PID: pid}
	return runJobResult[CaptureResult](ctx, c, "records.capture", params)
}

func (c *Client) RecordsImport(ctx context.Context, paths []string) (ImportResult, error) {
	params := struct {
		Paths []string `json:"paths"`
	}{Paths: paths}
	return runJobResult[ImportResult](ctx, c, "records.import", params)
}

func (c *Client) RecordsExport(ctx context.Context, directory string) (ExportResult, error) {
	params := struct {
		Directory string `json:"directory"`
	}{Directory: directory}
	return runJobResult[ExportResult](ctx, c, "records.export", params)
}

func (c *Client) RecordsShare(ctx context.Context, uid string) (PathResult, error) {
	params := struct {
		UID string `json:"uid,omitempty"`
	}{UID: uid}
	return runJobResult[PathResult](ctx, c, "records.share", params)
}

func (c *Client) AffinityRead(ctx context.Context, pid int) (AffinityData, error) {
	params := struct {
		PID int `json:"pid"`
	}{PID: pid}
	return runJobResult[AffinityData](ctx, c, "affinity.read", params)
}

func (c *Client) AffinityLoad(ctx context.Context) (AffinityData, error) {
	return callResult[AffinityData](ctx, c, "affinity.load", nil)
}

func (c *Client) RosterRead(ctx context.Context, pid int) (RosterData, error) {
	params := struct {
		PID int `json:"pid"`
	}{PID: pid}
	return runJobResult[RosterData](ctx, c, "roster.read", params)
}

func (c *Client) RosterLoad(ctx context.Context) (RosterData, error) {
	return callResult[RosterData](ctx, c, "roster.load", nil)
}

func (c *Client) CalendarGet(ctx context.Context) (CalendarData, error) {
	return callResult[CalendarData](ctx, c, "calendar.get", nil)
}

func (c *Client) CalendarRefresh(ctx context.Context, force bool) (CalendarRefreshResult, error) {
	params := struct {
		Force bool `json:"force,omitempty"`
	}{Force: force}
	return callResult[CalendarRefreshResult](ctx, c, "calendar.refresh", params)
}

func (c *Client) AccountsCreate(ctx context.Context, uid, name string) (OKResult, error) {
	params := struct {
		UID  string `json:"uid,omitempty"`
		Name string `json:"name,omitempty"`
	}{UID: uid, Name: name}
	return runJobResult[OKResult](ctx, c, "accounts.create", params)
}

func (c *Client) AccountsSwitch(ctx context.Context, key string) (OKResult, error) {
	params := struct {
		Key string `json:"key"`
	}{Key: key}
	return runJobResult[OKResult](ctx, c, "accounts.switch", params)
}

func (c *Client) AccountsRename(ctx context.Context, key, name string) (OKResult, error) {
	params := struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}{Key: key, Name: name}
	return runJobResult[OKResult](ctx, c, "accounts.rename", params)
}

func (c *Client) AccountsRemove(ctx context.Context, key string) (OKResult, error) {
	params := struct {
		Key string `json:"key"`
	}{Key: key}
	return runJobResult[OKResult](ctx, c, "accounts.remove", params)
}

func (c *Client) AccountsMerge(ctx context.Context, key, target string) (OKResult, error) {
	params := struct {
		Key    string `json:"key"`
		Target string `json:"target"`
	}{Key: key, Target: target}
	return runJobResult[OKResult](ctx, c, "accounts.merge", params)
}

func (c *Client) UIDSave(ctx context.Context, uid string) (UIDResult, error) {
	params := struct {
		UID string `json:"uid,omitempty"`
	}{UID: uid}
	return runJobResult[UIDResult](ctx, c, "uid.save", params)
}

func (c *Client) UIDRead(ctx context.Context, pid int) (UIDResult, error) {
	params := struct {
		PID int `json:"pid"`
	}{PID: pid}
	return runJobResult[UIDResult](ctx, c, "uid.read", params)
}

func (c *Client) ProcessesList(ctx context.Context) ([]Process, error) {
	return callResult[[]Process](ctx, c, "processes.list", nil)
}

func (c *Client) ServerSave(ctx context.Context, key string, manual *bool) (ResourcesSyncResult, error) {
	params := struct {
		Key    string `json:"key"`
		Manual *bool  `json:"manual,omitempty"`
	}{Key: key, Manual: manual}
	return runJobResult[ResourcesSyncResult](ctx, c, "server.save", params)
}

func (c *Client) PreferencesSave(ctx context.Context, patch PreferencesPatch) (Preferences, error) {
	return callResult[Preferences](ctx, c, "preferences.save", patch)
}

func (c *Client) ArchiveBackup(ctx context.Context) (PathResult, error) {
	return runJobResult[PathResult](ctx, c, "archive.backup", nil)
}

func (c *Client) ResourcesSync(ctx context.Context, background bool) (ResourcesSyncResult, error) {
	params := struct {
		Background bool `json:"background,omitempty"`
	}{Background: background}
	return runJobResult[ResourcesSyncResult](ctx, c, "resources.sync", params)
}
