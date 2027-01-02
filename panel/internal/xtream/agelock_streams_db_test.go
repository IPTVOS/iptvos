package xtream

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// vodStream makes a film that is a VOD stream, not a title of the library.
func (p *playerPanel) vodStream(name string, cat int64) int64 {
	p.Helper()
	id := p.insert(`INSERT INTO streams (name, stream_slug, source_url, source_user_agent, stream_type, category_id)
		VALUES ($1, $2, 'http://src.example/9.mkv', 'x', 'vod', $3)`, name, name+"-"+p.tag, cat)
	if _, err := p.pool.Exec(p.Context(), `INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, cat); err != nil {
		p.Fatal(err)
	}
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
	return id
}

// TestAgeLockVODStreams: a film that stayed a VOD stream never has a rating.
// A line that locks titles without one has it locked in every list, and left
// out where nobody can ask; an adult one is locked on every line with an age
// lock. Channels are not its matter.
func TestAgeLockVODStreams(t *testing.T) {
	p := newPlayerPanel(t)
	cat := p.insert(`INSERT INTO categories (name, category_type) VALUES ($1, 'vod')`, "Films "+p.tag)
	late := p.insert(`INSERT INTO categories (name, category_type, is_adult) VALUES ($1, 'vod', true)`, "Late "+p.tag)
	p.Cleanup(func() {
		_, _ = p.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = ANY($1)`, []int64{cat, late})
	})
	channel, film, adult := p.channel("qqchannel", 0, false), p.vodStream("qqfilm", cat), p.vodStream("qqadult", late)
	u, box := p.line("line", "pw", channel, film, adult), p.line("mag", "", channel, film, adult)
	login := "username=" + u.Username + "&password=pw"

	// seen: the films of a list with their lock mark ("-": the list has none)
	type row struct {
		ID   any    `json:"stream_id"`
		Lock string `json:"age_lock"`
	}
	seen := func(rows []row) map[int64]string {
		out := map[int64]string{}
		for _, r := range rows {
			id, _ := strconv.ParseInt(strings.TrimSuffix(fmt.Sprintf("%.0f", r.ID), ".0"), 10, 64)
			out[id] = cmp.Or(r.Lock, "0") // named only where the lock holds (ageFields)
		}
		return out
	}
	lists := map[string]func(q string) map[int64]string{
		"player API": func(q string) map[int64]string {
			var rows []row
			p.api(u, "pw", "&action=get_vod_streams"+q, &rows)
			return seen(rows)
		},
		"catalogue": func(q string) map[int64]string {
			r := httptest.NewRequest("GET", "http://panel.example/?"+strings.TrimPrefix(q, "&"), nil)
			line, err := p.st.UserByID(p.Context(), u.ID)
			if err != nil {
				t.Fatal(err)
			}
			c, err := p.h.LineCatalog(r, line)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(c["vod"].(map[string]any)["streams"])
			var rows []row
			if err := json.Unmarshal(raw, &rows); err != nil {
				t.Fatal(err)
			}
			return seen(rows)
		},
		"playlist": func(q string) map[int64]string {
			body := p.do("GET", "/get.php?"+login+"&type=m3u_plus"+q, nil).Body.String()
			if !strings.Contains(body, "qqchannel") {
				t.Errorf("the playlist lost the channel: %s", body)
			}
			out := map[int64]string{}
			for id, name := range map[int64]string{film: ",qqfilm", adult: ",qqadult"} {
				if strings.Contains(body, name) {
					out[id] = "-"
				}
			}
			return out
		},
	}
	same := func(step string, got map[int64]string, filmLock, adultLock string) {
		t.Helper()
		want := map[int64]string{}
		for id, l := range map[int64]string{film: filmLock, adult: adultLock} {
			if l != "" {
				want[id] = l
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %v, want %v", step, got, want)
		}
	}
	for _, c := range []struct {
		set                string // of the line
		film, adult        string // lock marks for a player that asks
		filmOut, adultsOut bool   // not in the lists of one that cannot
	}{
		{`age_pin = 0, age_unrated = true, age_leave_out = true`, "0", "0", false, false}, // off: the switches alone do nothing
		{`age_pin = 12, age_unrated = false, age_leave_out = false`, "0", "1", false, false},
		{`age_pin = 12, age_unrated = false, age_leave_out = true`, "0", "1", false, true},
		{`age_pin = 12, age_unrated = true, age_leave_out = false`, "1", "1", false, false},
		{`age_pin = 12, age_unrated = true, age_leave_out = true`, "1", "1", true, true},
	} {
		p.setLine(u, c.set)
		p.setLine(box, c.set)
		for name, list := range lists {
			asks, cannot := [2]string{c.film, c.adult}, [2]string{c.film, c.adult}
			if name == "playlist" { // carries no marks
				asks, cannot = [2]string{"-", "-"}, [2]string{"-", "-"}
			}
			if c.filmOut {
				cannot[0] = ""
			}
			if c.adultsOut {
				cannot[1] = ""
			}
			same(c.set+": "+name, list(""), cannot[0], cannot[1])
			same(c.set+": "+name+", a player that asks", list("&locks=1"), asks[0], asks[1])
		}
		// a category nobody is shown a film of is not named either
		var cats []category
		p.api(u, "pw", "&action=get_vod_categories", &cats)
		if named := slices.ContainsFunc(cats, func(x category) bool { return x.CategoryID == strconv.FormatInt(cat, 10) }); named == c.filmOut {
			t.Errorf("%s: category named %v", c.set, named)
		}
		var info struct {
			Data struct {
				Lock string `json:"age_lock"`
			} `json:"movie_data"`
		}
		if p.api(u, "pw", fmt.Sprintf("&action=get_vod_info&vod_id=%d", film), &info); info.Data.Lock != c.film {
			t.Errorf("%s: the film's page says %q", c.set, info.Data.Lock)
		}
		// the search of a player: held films only once it was given the PIN
		for unlocked, want := range map[string][2]bool{"": {c.film == "0", c.adult == "0"}, "&unlocked=1": {true, true}} {
			var found struct {
				Movies, Channels []row
			}
			w := p.do("GET", "/api/line/search?"+login+"&locks=1&q=qq"+unlocked, nil)
			if err := json.Unmarshal(w.Body.Bytes(), &found); err != nil {
				t.Fatal(err)
			}
			got := seen(found.Movies)
			_, f := got[film]
			_, a := got[adult]
			if f != want[0] || a != want[1] || len(found.Channels) != 1 {
				t.Errorf("%s: search%s: film %v adult %v channels %d", c.set, unlocked, f, a, len(found.Channels))
			}
		}
		// a box gets them as censored and asks for its own PIN: nothing is left out for it
		var page struct {
			Data []struct {
				ID       string `json:"id"`
				Censored int    `json:"censored"`
			} `json:"data"`
		}
		p.portal(box)("type=vod&action=get_ordered_list&category=*&p=1", &page)
		censored := map[int64]string{}
		for _, m := range page.Data {
			id, _ := strconv.ParseInt(m.ID, 10, 64)
			censored[id] = strconv.Itoa(m.Censored)
		}
		same(c.set+": portal", censored, c.film, "1") // an adult category asks as ever
	}
	if _, err := p.st.StreamForUser(p.Context(), u.ID, film); err != nil {
		t.Errorf("leaving out of the lists took the film from the line: %v", err)
	}
}

// TestAgeLockAdultTitle: an adult title is held whatever its rating says.
func TestAgeLockAdultTitle(t *testing.T) {
	r := newVODRig(t)
	films := r.library("movie")
	ids := r.titles(films, store.RemoteTitle{Key: "late", Title: "Late", URL: "http://src.example/1.mkv"}, store.RemoteTitle{Key: "day", Title: "Day", URL: "http://src.example/2.mkv"})
	late := r.category("Late", "vod", true, nil)
	if _, err := r.st.SetItemsCategory(r.ctx, []int64{ids["late"]}, late); err != nil {
		t.Fatal(err)
	}
	bq := r.bouquet("all")
	r.exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, bq, films)
	u := r.line("age", bq)
	u.AgePin = 18
	for _, age := range []any{nil, 0, 12} {
		r.exec(`UPDATE vod_items SET age = $2 WHERE id = $1`, ids["late"], age)
		r.h.vod.Invalidate()
		for _, m := range r.h.libraryVODStreams(r.ctx, "", u, "", 0) {
			if want := m["stream_id"] == movieOffset+ids["late"]; (m["age_lock"] == "1") != want {
				t.Errorf("rated %v: %v is marked %v, want held %v", age, m["name"], m["age_lock"], want)
			}
		}
	}
}
