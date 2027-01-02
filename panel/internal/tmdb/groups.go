package tmdb

import (
	"context"
	"sort"
	"strconv"
)

// EpisodeRef names an episode the way TMDB's seasons do.
type EpisodeRef struct{ Season, Episode int }

// groupAbsolute is the type of an episode group that numbers a series
// through, without seasons.
const groupAbsolute = 2

type episodeGroup struct {
	Order    int `json:"order"`
	Episodes []struct {
		Season  int `json:"season_number"`
		Episode int `json:"episode_number"`
		Order   int `json:"order"`
	} `json:"episodes"`
}

// AbsoluteOrder is the order of a series' episodes when they are numbered
// through (1, 2, 3 … over all seasons), from the series' "absolute" episode
// group: entry n-1 is the episode with the number n. nil without an error:
// TMDB has no such group for the series. Two requests, both through the
// client's limit.
func (c *Client) AbsoluteOrder(ctx context.Context, tvID int) ([]EpisodeRef, error) {
	var list struct {
		Results []struct {
			ID       string `json:"id"`
			Type     int    `json:"type"`
			Episodes int    `json:"episode_count"`
		} `json:"results"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(tvID)+"/episode_groups", nil, &list); err != nil {
		return nil, err
	}
	id, most := "", 0
	for _, g := range list.Results { // several: the one that has the most episodes
		if g.Type == groupAbsolute && g.ID != "" && g.Episodes > most {
			id, most = g.ID, g.Episodes
		}
	}
	if id == "" {
		return nil, nil
	}
	var group struct {
		Groups []episodeGroup `json:"groups"`
	}
	if err := c.get(ctx, "/tv/episode_group/"+id, nil, &group); err != nil {
		return nil, err
	}
	return absoluteOrder(group.Groups), nil
}

// absoluteOrder puts the parts of a group and the episodes of each part in
// their order. Specials (season 0) have no number in a series that is
// numbered through: they are left out.
func absoluteOrder(groups []episodeGroup) []EpisodeRef {
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Order < groups[j].Order })
	var out []EpisodeRef
	for _, g := range groups {
		eps := g.Episodes
		sort.SliceStable(eps, func(i, j int) bool { return eps[i].Order < eps[j].Order })
		for _, e := range eps {
			if e.Season > 0 && e.Episode > 0 {
				out = append(out, EpisodeRef{e.Season, e.Episode})
			}
		}
	}
	return out
}

// AiredOrder numbers a series through by its seasons as they were aired
// (season 1, then 2 …; no specials), from how many episodes each season has.
func AiredOrder(seasonEpisodes map[int]int) []EpisodeRef {
	var seasons []int
	for n, count := range seasonEpisodes {
		if n > 0 && count > 0 {
			seasons = append(seasons, n)
		}
	}
	sort.Ints(seasons)
	var out []EpisodeRef
	for _, n := range seasons {
		for e := 1; e <= seasonEpisodes[n]; e++ {
			out = append(out, EpisodeRef{n, e})
		}
	}
	return out
}
