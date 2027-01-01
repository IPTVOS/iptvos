package admin

import (
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// Templates of categories and bouquets: ready ones in the panel's languages
// and the operator's own. The page shows one, the operator leaves out or
// renames what they like, and the rest is made.
//
// GET    /api/admin/catalog/templates?lang=   {ready, own}
// POST   /api/admin/catalog/templates         {name}: the present categories and bouquets
// DELETE /api/admin/catalog/templates/{id}
// POST   /api/admin/catalog/templates/apply   {categories, bouquets} → {categories, bouquets} made
func (h *Handler) registerCatalogTemplates(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/catalog/templates", h.protect(h.catalogTemplates))
	mux.HandleFunc("POST /api/admin/catalog/templates", h.protect(h.saveCatalogTemplate))
	mux.HandleFunc("DELETE /api/admin/catalog/templates/{id}", h.protect(h.deleteCatalogTemplate))
	mux.HandleFunc("POST /api/admin/catalog/templates/apply", h.protect(h.applyCatalogTemplate))
}

// readyNames: the names of the ready templates' categories and bouquets.
var readyNames = map[string]map[string]string{
	"general":     {"en": "General", "de": "Vollprogramm", "es": "Generalistas", "fr": "Généralistes", "tr": "Genel"},
	"news":        {"en": "News", "de": "Nachrichten", "es": "Noticias", "fr": "Infos", "tr": "Haber"},
	"sports":      {"en": "Sports", "de": "Sport", "es": "Deportes", "fr": "Sport", "tr": "Spor"},
	"movies":      {"en": "Movies", "de": "Filme", "es": "Cine", "fr": "Cinéma", "tr": "Sinema"},
	"series":      {"en": "Series", "de": "Serien", "es": "Series", "fr": "Séries", "tr": "Dizi"},
	"kids":        {"en": "Kids", "de": "Kinder", "es": "Infantil", "fr": "Jeunesse", "tr": "Çocuk"},
	"documentary": {"en": "Documentaries", "de": "Dokumentationen", "es": "Documentales", "fr": "Documentaires", "tr": "Belgesel"},
	"music":       {"en": "Music", "de": "Musik", "es": "Música", "fr": "Musique", "tr": "Müzik"},
	"regional":    {"en": "Regional", "de": "Regional", "es": "Regionales", "fr": "Régionales", "tr": "Yerel"},
	"radio":       {"en": "Radio", "de": "Radio", "es": "Radio", "fr": "Radio", "tr": "Radyo"},
	"new":         {"en": "New", "de": "Neu", "es": "Novedades", "fr": "Nouveautés", "tr": "Yeni"},
	"action":      {"en": "Action", "de": "Action", "es": "Acción", "fr": "Action", "tr": "Aksiyon"},
	"comedy":      {"en": "Comedy", "de": "Komödie", "es": "Comedia", "fr": "Comédie", "tr": "Komedi"},
	"drama":       {"en": "Drama", "de": "Drama", "es": "Drama", "fr": "Drame", "tr": "Dram"},
	"crime":       {"en": "Crime", "de": "Krimi", "es": "Crimen", "fr": "Policier", "tr": "Polisiye"},
	"family":      {"en": "Family", "de": "Familie", "es": "Familia", "fr": "Famille", "tr": "Aile"},
	"b_basic":     {"en": "Basic", "de": "Basis", "es": "Básico", "fr": "Essentiel", "tr": "Temel"},
	"b_family":    {"en": "Family", "de": "Familie", "es": "Familia", "fr": "Famille", "tr": "Aile"},
	"b_all":       {"en": "All channels", "de": "Alle Sender", "es": "Todos los canales", "fr": "Toutes les chaînes", "tr": "Tüm kanallar"},
	"b_library":   {"en": "Movies and series", "de": "Filme und Serien", "es": "Películas y series", "fr": "Films et séries", "tr": "Film ve dizi"},
}

var readyTemplates = []struct {
	key        string
	categories [][2]string // type, name
	bouquets   []struct {
		name string
		of   []string // categories by name; nil: all
	}
}{
	{"live", [][2]string{{"live", "general"}, {"live", "news"}, {"live", "sports"}, {"live", "movies"}, {"live", "series"}, {"live", "kids"},
		{"live", "documentary"}, {"live", "music"}, {"live", "regional"}, {"live", "radio"}},
		[]struct {
			name string
			of   []string
		}{{"b_basic", []string{"general", "news", "regional", "radio"}}, {"b_family", []string{"general", "news", "kids", "movies", "series", "documentary"}},
			{"sports", []string{"sports"}}, {"b_all", nil}}},
	{"library", [][2]string{{"vod", "new"}, {"vod", "action"}, {"vod", "comedy"}, {"vod", "drama"}, {"vod", "family"}, {"vod", "documentary"},
		{"series", "new"}, {"series", "crime"}, {"series", "comedy"}, {"series", "drama"}, {"series", "kids"}, {"series", "documentary"}},
		[]struct {
			name string
			of   []string
		}{{"b_library", nil}}},
}

type readyTemplate struct {
	Key string `json:"key"` // the interface names it: admin.tpl_<key>
	store.CatalogContent
}

// readyContent is the ready templates in a language (an unknown one: English).
func readyContent(lang string) []readyTemplate {
	if readyNames["news"][lang] == "" {
		lang = "en"
	}
	out := []readyTemplate{}
	for _, t := range readyTemplates {
		r := readyTemplate{Key: t.key}
		for _, c := range t.categories {
			r.Categories = append(r.Categories, store.TemplateCategory{Type: c[0], Name: readyNames[c[1]][lang]})
		}
		for _, b := range t.bouquets {
			tb := store.TemplateBouquet{Name: readyNames[b.name][lang], Categories: []int{}}
			for i, c := range t.categories {
				if b.of == nil {
					tb.Categories = append(tb.Categories, i)
				}
				for _, n := range b.of {
					if n == c[1] {
						tb.Categories = append(tb.Categories, i)
					}
				}
			}
			r.Bouquets = append(r.Bouquets, tb)
		}
		out = append(out, r)
	}
	return out
}

func (h *Handler) catalogTemplates(w http.ResponseWriter, r *http.Request) {
	own, err := h.st.CatalogTemplates(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ready": readyContent(r.URL.Query().Get("lang")), "own": own})
}

func (h *Handler) saveCatalogTemplate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	name, ok := cleanName(in.Name)
	if !ok {
		h.badRequest(w, r, "name is required (max 100 characters)")
		return
	}
	t, err := h.st.SaveCatalogTemplate(r.Context(), name)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, t)
}

func (h *Handler) deleteCatalogTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteCatalogTemplate(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// templateMax: categories or bouquets made in one go.
const templateMax = 2000

func (h *Handler) applyCatalogTemplate(w http.ResponseWriter, r *http.Request) {
	var in store.CatalogContent
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if msg := h.checkContent(&in); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	cats, bouquets, err := h.st.ApplyCatalogContent(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"categories": cats, "bouquets": bouquets})
}

// checkContent cleans the names and says what is wrong ("" = nothing).
func (h *Handler) checkContent(in *store.CatalogContent) string {
	if n := len(in.Categories); n+len(in.Bouquets) == 0 || n > templateMax || len(in.Bouquets) > templateMax {
		return "categories and bouquets: 1 to " + strconv.Itoa(templateMax)
	}
	var ok bool
	for i := range in.Categories {
		c := &in.Categories[i]
		if c.Name, ok = cleanName(c.Name); !ok {
			return "a category needs a name (max 100 characters)"
		}
		if c.Type != "live" && c.Type != "vod" && c.Type != "series" {
			return "type must be live, vod or series"
		}
		if !vodparse.ValidLanguage(c.Language) {
			return "unknown language"
		}
		if c.Language == "" && c.Type != "live" {
			c.Language = h.contentLanguage(c.Name)
		}
	}
	for i := range in.Bouquets {
		b := &in.Bouquets[i]
		if b.Name, ok = cleanName(b.Name); !ok {
			return "a bouquet needs a name (max 100 characters)"
		}
		for _, p := range b.Categories {
			if p < 0 || p >= len(in.Categories) {
				return "a bouquet names a category that is not in the list"
			}
		}
	}
	return ""
}
