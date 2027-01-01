package xtream

import (
	"context"
	"fmt"
	"testing"
)

// A channel in two categories stands once in a box's list of all channels and
// in its favorites. Each of its categories has it, and get_all_channels keeps
// it per category: some boxes filter that list themselves.
func TestBoxListsAChannelOnce(t *testing.T) {
	p := newPlayerPanel(t)
	a, b := p.channel("aa", 0, true), p.channel("bb", 0, true)
	var cats []int64
	for i := range 2 {
		c := p.insert(`INSERT INTO categories (name, category_type, sort_order) VALUES ($1, 'live', $2)`, fmt.Sprintf("Once %s %d", p.tag, i), i)
		cats = append(cats, c)
		if _, err := p.pool.Exec(t.Context(), `INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, a, c); err != nil {
			t.Fatal(err)
		}
	}
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = ANY($1)`, cats) })
	call := p.portal(p.line("mag", "", a, b))
	var ok bool
	call(fmt.Sprintf("type=itv&action=set_fav&fav_ch=%d", a), &ok)
	for q, want := range map[string]int{
		"action=get_ordered_list&genre=*&p=1":                        2,
		"action=get_ordered_list&p=1":                                2,
		"action=get_ordered_list&genre=*&fav=1&p=1":                  1,
		"action=get_all_fav_channels":                                1,
		fmt.Sprintf("action=get_ordered_list&genre=%d&p=1", cats[0]): 1,
		fmt.Sprintf("action=get_ordered_list&genre=%d&p=1", cats[1]): 1,
		"action=get_all_channels":                                    3,
	} {
		var page struct {
			Total int              `json:"total_items"`
			Data  []map[string]any `json:"data"`
		}
		call("type=itv&"+q, &page)
		if page.Total != want || len(page.Data) != want {
			t.Errorf("%s: %d of %d, want %d", q, len(page.Data), page.Total, want)
		}
	}
}
