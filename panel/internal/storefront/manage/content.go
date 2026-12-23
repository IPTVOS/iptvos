package manage

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Posts (blog, news, offers, help) and the reviews of buyers. Posts are
// written here; reviews only come from buyers through their invitation
// link – the owner publishes, hides or answers them, nothing else.

func (s *Service) listPosts(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	q := r.URL.Query()
	list, err := s.st.StorefrontPosts(r.Context(), f.ID, store.PostFilter{Kind: q.Get("kind"), Lang: q.Get("lang")})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// getPost returns one post with its body (the list leaves the bodies out).
func (s *Service) getPost(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	id, ok := pathInt(r, "postID")
	if !ok {
		s.bad(w, r, "invalid id")
		return
	}
	p, err := s.st.StorefrontPostByID(r.Context(), f.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

// savePost creates a post (POST) or replaces one (PUT …/{postID}).
func (s *Service) savePost(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	var id int64
	if r.Method == http.MethodPut {
		if id, ok = pathInt(r, "postID"); !ok {
			s.bad(w, r, "invalid id")
			return
		}
	}
	var p store.StorefrontPost
	if err := decode(w, r, &p, 1<<20); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	exists, err := s.assetCheck(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := cleanPost(&p, f, exists); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	p.ID, p.StorefrontID, p.Sample = id, f.ID, false // demo posts are the server's (fill.go)
	saved, err := s.st.SaveStorefrontPost(ctx, p)
	if err != nil {
		s.fail(w, r, err) // a post of that kind, slug and language exists: 409
		return
	}
	s.changed()
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, saved)
}

func (s *Service) deletePost(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	id, ok := pathInt(r, "postID")
	if !ok {
		s.bad(w, r, "invalid id")
		return
	}
	if err := s.st.DeleteStorefrontPost(r.Context(), f.ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) listReviews(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	list, err := s.st.StorefrontReviews(r.Context(), f.ID, false, true, 500)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// moderateReview publishes or hides a written review and sets the shop's
// answer. What the buyer wrote is never changed here.
func (s *Service) moderateReview(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	id, ok := pathInt(r, "reviewID")
	if !ok {
		s.bad(w, r, "invalid id")
		return
	}
	var in struct {
		Status string  `json:"status"`
		Reply  *string `json:"reply"`
	}
	if err := decode(w, r, &in, 1<<14); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if in.Status != "published" && in.Status != "hidden" {
		s.bad(w, r, "status must be published or hidden")
		return
	}
	if in.Reply != nil {
		reply := strings.TrimSpace(*in.Reply)
		if utf8.RuneCountInString(reply) > 1000 {
			s.bad(w, r, "reply: at most 1000 characters")
			return
		}
		in.Reply = &reply
	}
	ctx := r.Context()
	if err := s.st.ModerateReview(ctx, f.ID, id, in.Status, in.Reply); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	rev, err := s.st.ReviewByID(ctx, f.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rev)
}

func (s *Service) deleteReview(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	id, ok := pathInt(r, "reviewID")
	if !ok {
		s.bad(w, r, "invalid id")
		return
	}
	if err := s.st.DeleteReview(r.Context(), f.ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	w.WriteHeader(http.StatusNoContent)
}
