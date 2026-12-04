package tracker

func (view *recordsView) recentFive(limit int) []RecentFive {
	recent := make([]RecentFive, 0, min(max(0, limit), len(view.Rows)))
	for _, row := range view.Rows {
		if len(recent) >= limit {
			break
		}
		if row.Five {
			recent = append(recent, row.RecentFive)
		}
	}
	return recent
}

func buildHomeSummary(accountKey, uid string, view *recordsView, rosterSummary, affinitySummary CacheSummary) HomeSummary {
	return HomeSummary{
		AccountKey: accountKey, UID: uid,
		Roster: rosterSummary, Affinity: affinitySummary,
		RecentFive: view.recentFive(4),
	}
}
