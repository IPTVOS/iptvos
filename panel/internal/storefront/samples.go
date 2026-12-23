package storefront

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A new storefront does not start empty: it gets five pages of sample text
// in its theme's voice, so the owner sees a whole shop and rewrites it. Every
// section is marked Sample (it must be rewritten before publishing), and
// every theme words and orders its pages differently, so two storefronts
// that start from different themes do not look like copies of each other.
//
// The sample text only describes what the product is: no figures, no
// promises, no names of channels, brands or apps. Prices, plans, logos and
// counts come from the panel when the page is rendered.

// sampleLangs are the languages the sample text is written in.
var sampleLangs = []string{"en", "de", "tr", "es", "fr"}

// tx is one sample text in every language of sampleLangs.
func tx(en, de, tr, es, fr string) L {
	return L{"en": en, "de": de, "tr": tr, "es": es, "fr": fr}
}

// sampleSection is a section before it is encoded: its type and a pointer to
// the type's struct.
type sampleSection struct {
	typ  string
	data any
}

// samplePage is a starter page with its texts still in every language.
type samplePage struct {
	path, kind  string
	title, desc L
	sections    []sampleSection
}

// SamplePages returns the starter pages of a theme (home, pricing, faq,
// devices, contact, channels) with their texts in langs only: no language is added
// that the storefront does not have. Without a known language the pages are
// English; an unknown theme gets the first theme's pages. The audience's
// focus moves what matters to it to the top of the home page.
func SamplePages(theme string, langs []string, aud store.SFAudience) []store.StorefrontPage {
	keep := map[string]bool{}
	for _, l := range langs {
		if in(sampleLangs, l) {
			keep[l] = true
		}
	}
	if len(keep) == 0 {
		keep["en"] = true
	}
	var pages []samplePage
	switch theme {
	case "clean":
		pages = cleanSamples()
	case "bold":
		pages = boldSamples()
	case "minimal":
		pages = minimalSamples()
	case "sports":
		pages = sportsSamples()
	case "clarity":
		pages = claritySamples()
	default:
		pages = cinemaSamples()
	}
	pages = append(pages, channelsSample(theme))
	out := make([]store.StorefrontPage, 0, len(pages))
	for i, p := range pages {
		secs := p.sections
		if p.kind == "home" {
			secs = focusOrder(secs, aud.Focus)
		}
		page := store.StorefrontPage{Path: p.path, Kind: p.kind, Title: onlyLangs(p.title, keep), Description: onlyLangs(p.desc, keep),
			Sections: make([]store.SFSection, 0, len(secs)), Enabled: true, SortOrder: i}
		count := map[string]int{} // ids are <type>-<n>, counted per type on the page
		for _, s := range secs {
			filterLangs(reflect.ValueOf(s.data), keep)
			raw, err := json.Marshal(s.data)
			if err != nil {
				continue // plain structs of strings: does not happen
			}
			count[s.typ]++
			page.Sections = append(page.Sections, store.SFSection{Type: s.typ, ID: fmt.Sprintf("%s-%d", s.typ, count[s.typ]), Sample: true, Data: raw})
		}
		out = append(out, page)
	}
	return out
}

// focusOrder adjusts a home page to the audience: what that audience looks
// for first comes directly after the hero.
func focusOrder(secs []sampleSection, focus string) []sampleSection {
	switch focus {
	case "sports":
		return moveUp(moveUp(secs, "stats"), "logos")
	case "movies":
		return moveUp(secs, "stats")
	case "family":
		return moveUp(secs, "devices")
	case "expats":
		return moveUp(secs, "logos")
	}
	return secs
}

// moveUp returns secs with the first section of type typ at index 1 (after
// the hero), the others in their order.
func moveUp(secs []sampleSection, typ string) []sampleSection {
	for i, s := range secs {
		if s.typ != typ {
			continue
		}
		if i < 2 {
			return secs
		}
		out := make([]sampleSection, 0, len(secs))
		out = append(out, secs[0], s)
		out = append(out, secs[1:i]...)
		return append(out, secs[i+1:]...)
	}
	return secs
}

// onlyLangs returns a copy of m with the languages of keep (never nil, so a
// page without a title stores {}).
func onlyLangs(m L, keep map[string]bool) L {
	out := L{}
	for k, v := range m {
		if keep[k] {
			out[k] = v
		}
	}
	return out
}

var lType = reflect.TypeOf(L(nil))

// filterLangs drops the languages not in keep from every text of a section's
// struct. It walks the struct instead of knowing every type, so a new
// section type needs nothing here.
func filterLangs(v reflect.Value, keep map[string]bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			filterLangs(v.Elem(), keep)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			filterLangs(v.Field(i), keep)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			filterLangs(v.Index(i), keep)
		}
	case reflect.Map:
		if v.Type() != lType {
			return
		}
		m := v.Interface().(L)
		for k := range m {
			if !keep[k] {
				delete(m, k)
			}
		}
	}
}

// The helpers below build one section each, so a theme's pages read as a
// list of texts in the order they appear.

// sItems returns a slice like s with n empty items (the item types of the
// section structs have no name to make one with).
func sItems[T any](s []T, n int) []T { return make([]T, n) }

// samplePair is a step (title, text) or a question (q, a).
type samplePair struct{ a, b L }

func sItem(a, b L) samplePair { return samplePair{a, b} }

// samplePoint is a feature point.
type samplePoint struct {
	icon        string
	title, text L
}

func sPoint(icon string, title, text L) samplePoint { return samplePoint{icon, title, text} }

func sPage(path, kind string, title, desc L, sections ...sampleSection) samplePage {
	return samplePage{path: path, kind: kind, title: title, desc: desc, sections: sections}
}

func sHero(headline, subline, label L, target string, badges ...L) sampleSection {
	return sampleSection{"hero", &Hero{Headline: headline, Subline: subline, CTALabel: label, CTATarget: target, Badges: badges}}
}

func sFeatures(title L, points ...samplePoint) sampleSection {
	d := &Features{Title: title}
	d.Items = sItems(d.Items, len(points))
	for i, p := range points {
		d.Items[i].Icon, d.Items[i].Title, d.Items[i].Text = p.icon, p.title, p.text
	}
	return sampleSection{"features", d}
}

// sPricing shows at most max plans (0 = all); compare shows the former
// price crossed out (on the pricing page).
func sPricing(title, intro L, max int, compare bool) sampleSection {
	return sampleSection{"pricing", &Pricing{Title: title, Intro: intro, Max: max, ShowCompare: compare}}
}

// byTerm puts the plans of a pricing section in a tab per term.
func (s sampleSection) byTerm() sampleSection {
	s.data.(*Pricing).ByTerm = true
	return s
}

func sHow(title L, steps ...samplePair) sampleSection {
	d := &How{Title: title}
	d.Steps = sItems(d.Steps, len(steps))
	for i, s := range steps {
		d.Steps[i].Title, d.Steps[i].Text = s.a, s.b
	}
	return sampleSection{"how", d}
}

// sDevices takes a note for every kind of device, in the order shown.
func sDevices(title, smarttv, android, ios, firestick, pc, mag L) sampleSection {
	d := &Devices{Title: title}
	notes := []L{smarttv, android, ios, firestick, pc, mag}
	d.Items = sItems(d.Items, len(notes))
	for i, kind := range []string{"smarttv", "android", "ios", "firestick", "pc", "mag"} {
		d.Items[i].Kind, d.Items[i].Note = kind, notes[i]
	}
	return sampleSection{"devices", d}
}

func sStats() sampleSection {
	return sampleSection{"stats", &Stats{Show: []string{"channels", "movies", "series"}}}
}

func sLogos(title L) sampleSection {
	return sampleSection{"logos", &Logos{Title: title, Source: "main", Max: 18}}
}

func sFAQ(title L, questions ...samplePair) sampleSection {
	d := &FAQ{Title: title}
	d.Items = sItems(d.Items, len(questions))
	for i, q := range questions {
		d.Items[i].Q, d.Items[i].A = q.a, q.b
	}
	return sampleSection{"faq", d}
}

func sPayment(title, note L) sampleSection {
	return sampleSection{"payment", &Payment{Title: title, Note: note}}
}

func sCTA(headline, text, button L, target string) sampleSection {
	return sampleSection{"cta", &CTA{Headline: headline, Text: text, Button: button, Target: target}}
}

func sContact(title, intro L) sampleSection {
	return sampleSection{"contact", &Contact{Title: title, Intro: intro, Form: true}}
}

func sChannels(title, intro L) sampleSection {
	return sampleSection{"channels", &Channels{Title: title, Intro: intro}}
}

// channelsSample is the channels page every theme gets: the line-up by
// category and the logos (both from the panel) and a few questions. Its words are the copy
// bank's, another variant for every theme (empty when the bank cannot be
// read: writing a storefront fails then anyway).
func channelsSample(theme string) samplePage {
	n := 0
	for i, th := range Themes() {
		if th.ID == theme {
			n = i
		}
	}
	b, err := loadBank()
	if err != nil {
		return sPage("channels", "channels", nil, nil, sChannels(nil, nil), sLogos(nil))
	}
	// the n-th variant without a placeholder (a sample text knows no name),
	// in the bank's own voice
	nth := func(list cvList) L {
		var plain []*cv
		for i := range list {
			if en := list[i].Text["en"]; len(list[i].Tone) == 0 && !strings.Contains(en, "{name}") && !strings.Contains(en, "{email}") {
				plain = append(plain, &list[i])
			}
		}
		if len(plain) == 0 {
			return nil
		}
		return maps.Clone(plain[n%len(plain)].Text) // the languages are filtered in place
	}
	// three questions of the bank about what is watched and where, others
	// for every theme (the FAQ's title stays the theme's default)
	var qs []samplePair
	for _, topic := range []string{"quality", "devices", "connections"} {
		k := 0
		for i := range b.FAQ.Items {
			it := &b.FAQ.Items[i]
			if it.Topic != topic || len(it.Tone) > 0 || strings.Contains(it.Q.Text["en"]+it.A.Text["en"], "{") {
				continue
			}
			if k == n {
				qs = append(qs, sItem(maps.Clone(it.Q.Text), maps.Clone(it.A.Text)))
				break
			}
			k++
		}
	}
	pt := b.Pages["channels"]
	return sPage("channels", "channels", nth(pt.Title), nth(pt.Description),
		sChannels(nth(b.Channels.Title), nth(b.Channels.Intro)), sLogos(nth(b.Logos.Title)), sFAQ(nil, qs...))
}

// cinemaSamples: an evening at home, film night; calm and a little dramatic.
func cinemaSamples() []samplePage {
	return []samplePage{
		sPage("", "home", nil,
			tx("Live television, films and series for your evenings at home. Choose a plan, pay, and your access is waiting in your account.",
				"Live-Fernsehen, Filme und Serien für Ihre Abende zu Hause. Tarif wählen, bezahlen – Ihre Zugangsdaten warten dann schon im Kundenkonto.",
				"Evdeki akşamlarınız için canlı televizyon, filmler ve diziler. Paketinizi seçin, ödeyin; erişim bilgileriniz hesabınızda sizi bekler.",
				"Televisión en directo, películas y series para sus noches en casa. Elija un plan, pague y su acceso le estará esperando en su cuenta.",
				"Télévision en direct, films et séries pour vos soirées à la maison. Choisissez une formule, réglez, et vos accès vous attendent dans votre compte."),
			sHero(
				tx("Tonight, the screen is yours", "Heute Abend gehört der Bildschirm Ihnen", "Bu akşam ekran sizin", "Esta noche, la pantalla es suya", "Ce soir, l'écran est à vous"),
				tx("Live television, films and series in one subscription. Dim the lights, pick something, and let the evening begin.",
					"Live-Fernsehen, Filme und Serien in einem Abonnement. Licht dimmen, etwas aussuchen – und der Abend kann beginnen.",
					"Canlı televizyon, filmler ve diziler tek bir abonelikte. Işıkları kısın, bir şey seçin ve akşam başlasın.",
					"Televisión en directo, películas y series en una sola suscripción. Baje las luces, elija algo y que empiece la velada.",
					"Télévision en direct, films et séries dans un seul abonnement. Tamisez la lumière, choisissez un programme, et la soirée peut commencer."),
				tx("View the plans", "Tarife ansehen", "Paketleri görün", "Ver los planes", "Voir les formules"),
				"pricing",
				tx("Live television", "Live-Fernsehen", "Canlı televizyon", "Televisión en directo", "Télévision en direct"),
				tx("Films and series", "Filme und Serien", "Filmler ve diziler", "Películas y series", "Films et séries"),
				tx("On your screens", "Auf Ihren Bildschirmen", "Ekranlarınızda", "En sus pantallas", "Sur vos écrans")),
			sLogos(tx("A glimpse of the line-up", "Ein Blick ins Programm", "Kanal listesinden bir kesit", "Un vistazo a la programación", "Un aperçu des chaînes")),
			sFeatures(
				tx("Made for evenings in", "Gemacht für Abende zu Hause", "Evde geçen akşamlar için", "Pensado para las noches en casa", "Pensé pour les soirées chez soi"),
				sPoint("tv",
					tx("The live programme", "Das laufende Programm", "Canlı yayın akışı", "La programación en directo", "Le programme en direct"),
					tx("Switch on and watch what is being broadcast right now, channel after channel.",
						"Einschalten und sehen, was gerade läuft – Sender für Sender.",
						"Açın ve o anda yayında olanı izleyin; kanal kanal.",
						"Encienda y vea lo que se emite en este momento, canal tras canal.",
						"Allumez et regardez ce qui passe en ce moment, chaîne après chaîne.")),
				sPoint("film",
					tx("A library for film nights", "Eine Bibliothek für Filmabende", "Film geceleri için bir arşiv", "Una videoteca para noches de cine", "Une vidéothèque pour vos soirées cinéma"),
					tx("Films and series are ready whenever you are, so the feature starts when you sit down.",
						"Filme und Serien stehen bereit, wann immer Sie möchten – die Vorstellung beginnt, wenn Sie Platz nehmen.",
						"Filmler ve diziler siz ne zaman isterseniz hazır; gösterim, yerinize oturduğunuzda başlar.",
						"Las películas y las series están listas cuando usted lo esté; la función empieza cuando se sienta.",
						"Films et séries sont prêts quand vous l'êtes : la séance commence quand vous vous installez.")),
				sPoint("devices",
					tx("The big screen, and the small ones", "Der große Bildschirm – und die kleinen", "Büyük ekran ve küçükleri", "La pantalla grande y las pequeñas", "Le grand écran, et les petits"),
					tx("Watch in the living room on the television, or carry on later on a phone, tablet or computer.",
						"Sehen Sie im Wohnzimmer am Fernseher oder später auf Smartphone, Tablet oder Computer weiter.",
						"Oturma odasında televizyondan izleyin, sonra telefonda, tablette veya bilgisayarda devam edin.",
						"Vea en el salón, en el televisor, o continúe más tarde en el teléfono, la tableta o el ordenador.",
						"Regardez au salon sur le téléviseur, puis poursuivez plus tard sur un téléphone, une tablette ou un ordinateur.")),
				sPoint("clock",
					tx("Straight to the programme", "Direkt ins Programm", "Doğrudan yayına", "Directo a la programación", "Droit au programme"),
					tx("Once your payment is confirmed, your access data appear in your account straight away.",
						"Sobald Ihre Zahlung bestätigt ist, erscheinen Ihre Zugangsdaten sofort in Ihrem Kundenkonto.",
						"Ödemeniz onaylanır onaylanmaz erişim bilgileriniz hesabınızda görünür.",
						"En cuanto se confirma su pago, sus datos de acceso aparecen de inmediato en su cuenta.",
						"Dès que votre paiement est confirmé, vos identifiants apparaissent aussitôt dans votre compte."))),
			sPricing(
				tx("Choose your seat", "Wählen Sie Ihren Platz", "Yerinizi seçin", "Elija su butaca", "Choisissez votre fauteuil"),
				tx("Each plan runs for a fixed term and allows a set number of screens at once. Pick the one that suits your household.",
					"Jeder Tarif läuft über eine feste Laufzeit und erlaubt eine bestimmte Zahl gleichzeitiger Bildschirme. Wählen Sie den, der zu Ihrem Haushalt passt.",
					"Her paket belirli bir süre için geçerlidir ve aynı anda belirli sayıda ekrana izin verir. Evinize uygun olanı seçin.",
					"Cada plan tiene una duración fija y permite un número determinado de pantallas a la vez. Elija el que mejor se adapte a su hogar.",
					"Chaque formule court sur une durée fixe et autorise un nombre défini d'écrans en même temps. Choisissez celle qui convient à votre foyer."),
				3, false),
			sStats(),
			sDevices(
				tx("Where the evening plays", "Wo Ihr Abend spielt", "Akşamınızın sahnesi", "Dónde transcurre la velada", "Là où se joue la soirée"),
				tx("The living-room screen, with the app installed.", "Der Bildschirm im Wohnzimmer, mit installierter App.", "Uygulama yüklü oturma odası ekranı.", "La pantalla del salón, con la aplicación instalada.", "L'écran du salon, avec l'application installée."),
				tx("Android phone or tablet, for the sofa or the bedroom.", "Android-Smartphone oder -Tablet, fürs Sofa oder fürs Schlafzimmer.", "Kanepe ya da yatak odası için Android telefon veya tablet.", "Teléfono o tableta Android, para el sofá o el dormitorio.", "Téléphone ou tablette Android, pour le canapé ou la chambre."),
				tx("iPhone and iPad, when the film travels with you.", "iPhone und iPad, wenn der Film mit Ihnen umzieht.", "Film sizinle gelsin diye iPhone ve iPad.", "iPhone y iPad, cuando la película le acompaña.", "iPhone et iPad, quand le film vous suit."),
				tx("A streaming stick turns any television into your screen.", "Ein Streaming-Stick macht jeden Fernseher zu Ihrer Leinwand.", "Bir TV çubuğu her televizyonu perdenize dönüştürür.", "Un stick de streaming convierte cualquier televisor en su pantalla.", "Une clé de streaming fait de n'importe quel téléviseur votre écran."),
				tx("On the computer, right in the browser.", "Am Computer, direkt im Browser.", "Bilgisayarda, doğrudan tarayıcıda.", "En el ordenador, directamente en el navegador.", "Sur l'ordinateur, directement dans le navigateur."),
				tx("MAG box, connected through its portal.", "MAG-Box, über ihr Portal verbunden.", "Portalı üzerinden bağlanan MAG kutusu.", "Caja MAG, conectada a través de su portal.", "Boîtier MAG, relié par son portail.")),
			sHow(
				tx("Three steps to curtain-up", "Drei Schritte bis zum Vorhang", "Perde açılana kadar üç adım", "Tres pasos antes de que se alce el telón", "Trois étapes avant le lever de rideau"),
				sItem(tx("Choose a plan", "Tarif wählen", "Paketinizi seçin", "Elija un plan", "Choisissez une formule"),
					tx("Decide how long you would like to watch and on how many screens at once.",
						"Entscheiden Sie, wie lange Sie sehen möchten und auf wie vielen Bildschirmen gleichzeitig.",
						"Ne kadar süre ve aynı anda kaç ekranda izlemek istediğinize karar verin.",
						"Decida durante cuánto tiempo desea ver y en cuántas pantallas a la vez.",
						"Décidez combien de temps vous souhaitez regarder, et sur combien d'écrans à la fois.")),
				sItem(tx("Pay for your order", "Bestellung bezahlen", "Siparişinizi ödeyin", "Pague su pedido", "Réglez votre commande"),
					tx("Complete the order with one of the payment methods offered at checkout.",
						"Schließen Sie die Bestellung mit einer der Zahlungsarten ab, die an der Kasse angeboten werden.",
						"Siparişi, ödeme adımında sunulan yöntemlerden biriyle tamamlayın.",
						"Complete el pedido con uno de los métodos de pago que se ofrecen al finalizar la compra.",
						"Finalisez la commande avec l'un des moyens de paiement proposés à la caisse.")),
				sItem(tx("Take your seat", "Platz nehmen", "Yerinizi alın", "Tome asiento", "Prenez place"),
					tx("Your access data appear in your account. Enter them in the app and the evening is yours.",
						"Ihre Zugangsdaten erscheinen in Ihrem Kundenkonto. Tragen Sie sie in der App ein – der Abend gehört Ihnen.",
						"Erişim bilgileriniz hesabınızda görünür. Onları uygulamaya girin; akşam sizindir.",
						"Sus datos de acceso aparecen en su cuenta. Introdúzcalos en la aplicación y la velada es suya.",
						"Vos identifiants apparaissent dans votre compte. Saisissez-les dans l'application, et la soirée vous appartient."))),
			sFAQ(
				tx("Before the lights go down", "Bevor das Licht ausgeht", "Işıklar sönmeden önce", "Antes de que se apaguen las luces", "Avant que la lumière ne s'éteigne"),
				sItem(tx("What do I get with a subscription?", "Was erhalte ich mit einem Abonnement?", "Abonelikle neler alıyorum?", "¿Qué incluye una suscripción?", "Que comprend un abonnement ?"),
					tx("Live television channels and a library of films and series, for the term of the plan you choose.",
						"Live-Fernsehsender und eine Bibliothek mit Filmen und Serien – für die Laufzeit des Tarifs, den Sie wählen.",
						"Seçtiğiniz paketin süresi boyunca canlı televizyon kanalları ve bir film ve dizi arşivi.",
						"Canales de televisión en directo y una videoteca de películas y series, durante la vigencia del plan que elija.",
						"Des chaînes de télévision en direct et une vidéothèque de films et de séries, pendant la durée de la formule choisie.")),
				sItem(tx("Does the subscription renew by itself?", "Verlängert sich das Abonnement von selbst?", "Abonelik kendiliğinden yenilenir mi?", "¿Se renueva sola la suscripción?", "L'abonnement se renouvelle-t-il tout seul ?"),
					tx("No. It ends when its term is over. If you would like to keep watching, you renew it in your account.",
						"Nein. Es endet mit Ablauf der Laufzeit. Wenn Sie weitersehen möchten, verlängern Sie es in Ihrem Kundenkonto.",
						"Hayır. Süresi dolduğunda sona erer. İzlemeye devam etmek isterseniz hesabınızdan yenilersiniz.",
						"No. Termina cuando vence su plazo. Si desea seguir viendo, la renueva en su cuenta.",
						"Non. Il prend fin à l'échéance. Si vous souhaitez continuer, vous le renouvelez depuis votre compte.")),
				sItem(tx("Can two rooms watch at the same time?", "Können zwei Zimmer gleichzeitig sehen?", "İki oda aynı anda izleyebilir mi?", "¿Se puede ver en dos habitaciones a la vez?", "Peut-on regarder dans deux pièces en même temps ?"),
					tx("That depends on the plan: each one states how many screens may play at once.",
						"Das hängt vom Tarif ab: Bei jedem steht, wie viele Bildschirme gleichzeitig laufen dürfen.",
						"Bu pakete bağlıdır: her pakette aynı anda kaç ekranın oynatabileceği yazar.",
						"Depende del plan: en cada uno se indica cuántas pantallas pueden reproducir a la vez.",
						"Cela dépend de la formule : chacune indique combien d'écrans peuvent fonctionner en même temps."))),
			sPayment(
				tx("Paying for your evening", "So bezahlen Sie Ihren Abend", "Akşamınızın ödemesi", "El pago de su velada", "Régler votre soirée"),
				tx("The payment methods of this shop are shown at checkout. You pay once for the chosen term; nothing is charged afterwards.",
					"Die Zahlungsarten dieses Shops sehen Sie an der Kasse. Sie zahlen einmal für die gewählte Laufzeit; danach wird nichts abgebucht.",
					"Bu mağazanın ödeme yöntemleri ödeme adımında gösterilir. Seçtiğiniz süre için bir kez ödersiniz; sonrasında hiçbir tahsilat yapılmaz.",
					"Los métodos de pago de esta tienda se muestran al finalizar la compra. Paga una vez por el plazo elegido; después no se cobra nada.",
					"Les moyens de paiement de cette boutique s'affichent à la caisse. Vous payez une fois pour la durée choisie ; rien n'est prélevé ensuite.")),
			sCTA(
				tx("The evening is waiting", "Der Abend wartet", "Akşam sizi bekliyor", "La velada le espera", "La soirée vous attend"),
				tx("See for yourself how a night in can feel.",
					"Erleben Sie selbst, wie sich ein Abend zu Hause anfühlen kann.",
					"Evde geçen bir gecenin nasıl olabileceğini kendiniz görün.",
					"Compruebe por sí mismo cómo puede ser una noche en casa.",
					"Découvrez par vous-même ce que peut être une soirée à la maison."),
				tx("Try it tonight", "Heute Abend ausprobieren", "Bu akşam deneyin", "Pruébelo esta noche", "Essayer ce soir"),
				"trial")),
		sPage("pricing", "pricing",
			tx("Plans and terms", "Tarife und Laufzeiten", "Paketler ve süreler", "Planes y plazos", "Formules et durées"),
			tx("Compare the plans for live television, films and series: term, number of screens at once and what each one includes. Renewal is always your choice.",
				"Vergleichen Sie die Tarife für Live-Fernsehen, Filme und Serien: Laufzeit, gleichzeitige Bildschirme und Umfang. Ob Sie verlängern, entscheiden immer Sie.",
				"Canlı televizyon, film ve dizi paketlerini karşılaştırın: süre, aynı anda izlenebilen ekran sayısı ve kapsam. Yenileme her zaman sizin kararınızdır.",
				"Compare los planes de televisión en directo, películas y series: plazo, pantallas simultáneas y contenido de cada uno. Renovar siempre es decisión suya.",
				"Comparez les formules de télévision en direct, films et séries : durée, écrans simultanés et contenu de chacune. Le renouvellement reste toujours votre choix."),
			sPricing(
				tx("A plan for every living room", "Ein Tarif für jedes Wohnzimmer", "Her oturma odasına bir paket", "Un plan para cada salón", "Une formule pour chaque salon"),
				tx("All plans open the same programme. They differ in how long they run and how many screens may play together.",
					"Alle Tarife öffnen dasselbe Programm. Sie unterscheiden sich in der Laufzeit und darin, wie viele Bildschirme zusammen laufen dürfen.",
					"Tüm paketler aynı yayın akışını açar. Farkları, süreleri ve birlikte kaç ekranın oynatabileceğidir.",
					"Todos los planes abren la misma programación. Se diferencian en su duración y en cuántas pantallas pueden reproducir juntas.",
					"Toutes les formules ouvrent le même programme. Elles diffèrent par leur durée et par le nombre d'écrans pouvant fonctionner ensemble."),
				0, true),
			sPayment(
				tx("At the box office", "An der Kasse", "Gişede", "En la taquilla", "Au guichet"),
				tx("At checkout you see which payment methods this shop accepts. As soon as the payment is confirmed, your access is in your account.",
					"An der Kasse sehen Sie, welche Zahlungsarten dieser Shop annimmt. Sobald die Zahlung bestätigt ist, liegt Ihr Zugang in Ihrem Kundenkonto.",
					"Ödeme adımında bu mağazanın hangi ödeme yöntemlerini kabul ettiğini görürsünüz. Ödeme onaylanır onaylanmaz erişiminiz hesabınızdadır.",
					"Al finalizar la compra verá qué métodos de pago acepta esta tienda. En cuanto se confirma el pago, su acceso está en su cuenta.",
					"À la caisse, vous voyez quels moyens de paiement cette boutique accepte. Dès que le paiement est confirmé, votre accès se trouve dans votre compte.")),
			sFAQ(
				tx("About paying and renewing", "Rund ums Bezahlen und Verlängern", "Ödeme ve yenileme hakkında", "Sobre el pago y la renovación", "À propos du paiement et du renouvellement"),
				sItem(tx("How do I pay for a plan?", "Wie bezahle ich einen Tarif?", "Bir paketi nasıl öderim?", "¿Cómo pago un plan?", "Comment régler une formule ?"),
					tx("Add the plan to your order and choose one of the payment methods listed at checkout. The steps are shown there.",
						"Legen Sie den Tarif in Ihre Bestellung und wählen Sie eine der Zahlungsarten, die an der Kasse aufgeführt sind. Die Schritte werden dort gezeigt.",
						"Paketi siparişinize ekleyin ve ödeme adımında listelenen yöntemlerden birini seçin. Adımlar orada gösterilir.",
						"Añada el plan a su pedido y elija uno de los métodos de pago indicados al finalizar la compra. Allí se muestran los pasos.",
						"Ajoutez la formule à votre commande et choisissez l'un des moyens de paiement indiqués à la caisse. Les étapes y sont décrites.")),
				sItem(tx("What happens when the term ends?", "Was geschieht, wenn die Laufzeit endet?", "Süre dolduğunda ne olur?", "¿Qué ocurre cuando termina el plazo?", "Que se passe-t-il à la fin de la durée ?"),
					tx("The curtain falls quietly: the subscription stops and nothing is charged. To continue, renew it in your account whenever you like.",
						"Der Vorhang fällt leise: Das Abonnement endet, und es wird nichts abgebucht. Zum Weitersehen verlängern Sie es jederzeit in Ihrem Kundenkonto.",
						"Perde sessizce kapanır: abonelik sona erer ve hiçbir tahsilat yapılmaz. Devam etmek için dilediğiniz zaman hesabınızdan yenileyin.",
						"El telón cae en silencio: la suscripción se detiene y no se cobra nada. Para continuar, renuévela en su cuenta cuando lo desee.",
						"Le rideau tombe sans bruit : l'abonnement s'arrête et rien n'est prélevé. Pour continuer, renouvelez-le dans votre compte quand vous le souhaitez.")),
				sItem(tx("Can I move to another plan later?", "Kann ich später in einen anderen Tarif wechseln?", "Daha sonra başka bir pakete geçebilir miyim?", "¿Puedo pasar a otro plan más adelante?", "Puis-je passer à une autre formule plus tard ?"),
					tx("When you renew, you are welcome to choose a different plan. For a change during a running term, please write to us.",
						"Bei der Verlängerung können Sie gern einen anderen Tarif wählen. Für einen Wechsel während der Laufzeit schreiben Sie uns bitte.",
						"Yenileme sırasında dilerseniz farklı bir paket seçebilirsiniz. Süre devam ederken değişiklik için lütfen bize yazın.",
						"Al renovar puede elegir otro plan si lo desea. Para un cambio durante un plazo en curso, le rogamos que nos escriba.",
						"Au moment du renouvellement, vous pouvez choisir une autre formule. Pour un changement en cours de durée, écrivez-nous.")))),
		sPage("faq", "faq",
			tx("Questions and answers", "Fragen und Antworten", "Sorular ve yanıtlar", "Preguntas y respuestas", "Questions et réponses"),
			tx("What you need for an evening of live television, films and series: devices, screens at once, payment, renewal and how to reach our support.",
				"Was Sie für einen Abend mit Live-Fernsehen, Filmen und Serien brauchen: Geräte, gleichzeitige Bildschirme, Zahlung, Verlängerung und der Weg zum Support.",
				"Canlı televizyon, film ve dizilerle bir akşam için gerekenler: cihazlar, aynı anda izlenen ekranlar, ödeme, yenileme ve destek ekibimize ulaşma.",
				"Lo que necesita para una noche de televisión en directo, películas y series: dispositivos, pantallas a la vez, pago, renovación y contacto con soporte.",
				"Ce qu'il faut pour une soirée de télévision en direct, de films et de séries : appareils, écrans simultanés, paiement, renouvellement et assistance."),
			sFAQ(
				tx("Questions, answered quietly", "Fragen, in Ruhe beantwortet", "Sakince yanıtlanan sorular", "Preguntas, respondidas con calma", "Vos questions, en toute tranquillité"),
				sItem(tx("What do I need for my first evening?", "Was brauche ich für meinen ersten Abend?", "İlk akşamım için neye ihtiyacım var?", "¿Qué necesito para mi primera noche?", "De quoi ai-je besoin pour ma première soirée ?"),
					tx("An internet connection, a device that can run the app or a browser, and a subscription. Nothing else has to arrive by post.",
						"Eine Internetverbindung, ein Gerät, auf dem die App oder ein Browser läuft, und ein Abonnement. Per Post muss nichts kommen.",
						"Bir internet bağlantısı, uygulamayı veya bir tarayıcıyı çalıştırabilen bir cihaz ve bir abonelik. Postayla gelmesi gereken hiçbir şey yoktur.",
						"Una conexión a internet, un dispositivo que pueda ejecutar la aplicación o un navegador, y una suscripción. No hace falta recibir nada por correo.",
						"Une connexion internet, un appareil capable de lancer l'application ou un navigateur, et un abonnement. Rien d'autre ne doit arriver par la poste.")),
				sItem(tx("On which screens can I watch?", "Auf welchen Bildschirmen kann ich sehen?", "Hangi ekranlarda izleyebilirim?", "¿En qué pantallas puedo ver?", "Sur quels écrans puis-je regarder ?"),
					tx("On Smart TVs, Android phones and tablets, iPhone and iPad, streaming sticks, computers in the browser, and MAG boxes.",
						"Auf Smart-TVs, Android-Smartphones und -Tablets, iPhone und iPad, Streaming-Sticks, am Computer im Browser und auf MAG-Boxen.",
						"Akıllı TV'lerde, Android telefon ve tabletlerde, iPhone ve iPad'de, TV çubuklarında, bilgisayarda tarayıcıda ve MAG kutularında.",
						"En Smart TV, teléfonos y tabletas Android, iPhone y iPad, sticks de streaming, ordenadores a través del navegador y cajas MAG.",
						"Sur les Smart TV, les téléphones et tablettes Android, l'iPhone et l'iPad, les clés de streaming, l'ordinateur via le navigateur et les boîtiers MAG.")),
				sItem(tx("How many screens may play at once?", "Wie viele Bildschirme dürfen gleichzeitig laufen?", "Aynı anda kaç ekran oynatabilir?", "¿Cuántas pantallas pueden reproducir a la vez?", "Combien d'écrans peuvent fonctionner en même temps ?"),
					tx("As many as your plan states. If one film runs in the living room and another in the bedroom, choose a plan with enough connections.",
						"So viele, wie Ihr Tarif angibt. Wenn im Wohnzimmer ein Film läuft und im Schlafzimmer ein anderer, wählen Sie einen Tarif mit genügend Verbindungen.",
						"Paketinizde belirtildiği kadar. Oturma odasında bir film, yatak odasında başka bir film oynayacaksa yeterli bağlantısı olan bir paket seçin.",
						"Tantas como indique su plan. Si en el salón se ve una película y en el dormitorio otra, elija un plan con conexiones suficientes.",
						"Autant que l'indique votre formule. Si un film passe au salon et un autre dans la chambre, choisissez une formule avec assez de connexions.")),
				sItem(tx("How soon after paying can I watch?", "Wie schnell nach der Zahlung kann ich sehen?", "Ödemeden ne kadar sonra izleyebilirim?", "¿Cuánto tardo en poder ver después de pagar?", "Combien de temps après le paiement puis-je regarder ?"),
					tx("As soon as your payment is confirmed, the access data are in your account. With some payment methods the confirmation takes a little while.",
						"Sobald Ihre Zahlung bestätigt ist, stehen die Zugangsdaten in Ihrem Kundenkonto. Bei manchen Zahlungsarten dauert die Bestätigung einen Moment.",
						"Ödemeniz onaylanır onaylanmaz erişim bilgileri hesabınızda yer alır. Bazı ödeme yöntemlerinde onay biraz zaman alabilir.",
						"En cuanto se confirma su pago, los datos de acceso están en su cuenta. Con algunos métodos de pago la confirmación tarda un poco.",
						"Dès que votre paiement est confirmé, les identifiants sont dans votre compte. Avec certains moyens de paiement, la confirmation prend un peu de temps.")),
				sItem(tx("How do I renew for another season?", "Wie verlängere ich für eine weitere Saison?", "Yeni bir sezon için nasıl yenilerim?", "¿Cómo renuevo para otra temporada?", "Comment renouveler pour une nouvelle saison ?"),
					tx("Open your account and renew the subscription there. It never renews on its own, so the decision stays with you.",
						"Öffnen Sie Ihr Kundenkonto und verlängern Sie das Abonnement dort. Es verlängert sich nie von allein – die Entscheidung bleibt bei Ihnen.",
						"Hesabınızı açın ve aboneliği oradan yenileyin. Asla kendiliğinden yenilenmez; karar sizde kalır.",
						"Abra su cuenta y renueve allí la suscripción. Nunca se renueva por sí sola, de modo que la decisión es siempre suya.",
						"Ouvrez votre compte et renouvelez-y l'abonnement. Il ne se renouvelle jamais de lui-même : la décision vous revient.")),
				sItem(tx("Who helps if the picture stays dark?", "Wer hilft, wenn das Bild dunkel bleibt?", "Görüntü gelmezse kim yardımcı olur?", "¿Quién me ayuda si la pantalla se queda en negro?", "Qui m'aide si l'écran reste noir ?"),
					tx("Our support does. Write to us through the contact form or by e-mail and describe your device and what you see.",
						"Unser Support. Schreiben Sie uns über das Kontaktformular oder per E-Mail und beschreiben Sie Ihr Gerät und das, was Sie sehen.",
						"Destek ekibimiz. İletişim formu veya e-posta ile bize yazın; cihazınızı ve ekranda gördüğünüzü anlatın.",
						"Nuestro equipo de soporte. Escríbanos mediante el formulario de contacto o por correo electrónico y describa su dispositivo y lo que ve.",
						"Notre assistance. Écrivez-nous via le formulaire de contact ou par e-mail en décrivant votre appareil et ce que vous voyez."))),
			sCTA(
				tx("Ready for the opening scene?", "Bereit für die erste Szene?", "Açılış sahnesine hazır mısınız?", "¿Listo para la primera escena?", "Prêt pour la première scène ?"),
				tx("Have a look at the plans and settle in.",
					"Werfen Sie einen Blick auf die Tarife und machen Sie es sich bequem.",
					"Paketlere göz atın ve yerinize yerleşin.",
					"Eche un vistazo a los planes y póngase cómodo.",
					"Jetez un œil aux formules et installez-vous."),
				tx("To the plans", "Zu den Tarifen", "Paketlere gidin", "Ir a los planes", "Vers les formules"),
				"pricing")),
		sPage("devices", "devices",
			tx("Devices and set-up", "Geräte und Einrichtung", "Cihazlar ve kurulum", "Dispositivos y configuración", "Appareils et installation"),
			tx("From the television in the living room to the tablet in bed: the devices our service runs on, and how to set each of them up for your evening.",
				"Vom Fernseher im Wohnzimmer bis zum Tablet im Bett: auf welchen Geräten unser Angebot läuft und wie Sie jedes davon für Ihren Abend einrichten.",
				"Oturma odasındaki televizyondan yataktaki tablete: hizmetimizin çalıştığı cihazlar ve her birini akşamınız için nasıl kuracağınız.",
				"Del televisor del salón a la tableta en la cama: los dispositivos en los que funciona nuestro servicio y cómo preparar cada uno para su velada.",
				"Du téléviseur du salon à la tablette au lit : les appareils compatibles avec notre service, et comment préparer chacun d'eux pour votre soirée."),
			sDevices(
				tx("Every screen in the house", "Jeder Bildschirm im Haus", "Evdeki her ekran", "Todas las pantallas de la casa", "Tous les écrans de la maison"),
				tx("The natural home of a film night. Install the app on your Smart TV and sign in with the access data from your account.",
					"Der natürliche Ort für einen Filmabend. Installieren Sie die App auf Ihrem Smart-TV und melden Sie sich mit den Zugangsdaten aus Ihrem Kundenkonto an.",
					"Film gecesinin doğal mekânı. Uygulamayı Akıllı TV'nize yükleyin ve hesabınızdaki erişim bilgileriyle oturum açın.",
					"El lugar natural de una noche de cine. Instale la aplicación en su Smart TV e inicie sesión con los datos de acceso de su cuenta.",
					"Le lieu naturel d'une soirée cinéma. Installez l'application sur votre Smart TV et connectez-vous avec les identifiants de votre compte."),
				tx("For an episode on the sofa or in bed. The app runs on Android phones and tablets; your access data unlock it.",
					"Für eine Folge auf dem Sofa oder im Bett. Die App läuft auf Android-Smartphones und -Tablets; Ihre Zugangsdaten schalten sie frei.",
					"Kanepede ya da yatakta bir bölüm için. Uygulama Android telefon ve tabletlerde çalışır; erişim bilgileriniz onu açar.",
					"Para un episodio en el sofá o en la cama. La aplicación funciona en teléfonos y tabletas Android; sus datos de acceso la desbloquean.",
					"Pour un épisode sur le canapé ou au lit. L'application fonctionne sur les téléphones et tablettes Android ; vos identifiants la déverrouillent."),
				tx("The same programme on iPhone and iPad. Install the app, enter your access data, and the film goes wherever you go.",
					"Dasselbe Programm auf iPhone und iPad. App installieren, Zugangsdaten eintragen – und der Film geht mit, wohin Sie gehen.",
					"Aynı yayın akışı iPhone ve iPad'de. Uygulamayı yükleyin, erişim bilgilerinizi girin; film gittiğiniz her yere sizinle gelir.",
					"La misma programación en iPhone y iPad. Instale la aplicación, introduzca sus datos de acceso y la película irá adonde usted vaya.",
					"Le même programme sur iPhone et iPad. Installez l'application, saisissez vos identifiants, et le film vous accompagne partout."),
				tx("A streaming stick in a spare socket of the television is enough. Install the app on the stick and sign in.",
					"Ein Streaming-Stick an einem freien Anschluss des Fernsehers genügt. Installieren Sie die App auf dem Stick und melden Sie sich an.",
					"Televizyonun boş bir girişine takılı bir TV çubuğu yeterlidir. Uygulamayı çubuğa yükleyin ve oturum açın.",
					"Basta un stick de streaming en una entrada libre del televisor. Instale la aplicación en el stick e inicie sesión.",
					"Une clé de streaming sur une prise libre du téléviseur suffit. Installez l'application sur la clé et connectez-vous."),
				tx("Nothing to install on a computer: open the web player in your browser and sign in.",
					"Am Computer müssen Sie nichts installieren: Öffnen Sie den Web-Player im Browser und melden Sie sich an.",
					"Bilgisayara bir şey yüklemeniz gerekmez: web oynatıcıyı tarayıcınızda açın ve oturum açın.",
					"En el ordenador no hay que instalar nada: abra el reproductor web en su navegador e inicie sesión.",
					"Rien à installer sur l'ordinateur : ouvrez le lecteur web dans votre navigateur et connectez-vous."),
				tx("A MAG box connects through its portal. You will find the portal address for the box's settings in your account.",
					"Eine MAG-Box verbindet sich über ihr Portal. Die Portal-Adresse für die Einstellungen der Box finden Sie in Ihrem Kundenkonto.",
					"MAG kutusu portalı üzerinden bağlanır. Kutunun ayarlarına gireceğiniz portal adresini hesabınızda bulursunuz.",
					"Una caja MAG se conecta a través de su portal. Encontrará en su cuenta la dirección del portal para los ajustes de la caja.",
					"Un boîtier MAG se connecte par son portail. Vous trouverez dans votre compte l'adresse du portail à saisir dans ses réglages.")),
			sHow(
				tx("Setting the stage", "Die Bühne bereiten", "Sahneyi hazırlamak", "Preparar el escenario", "Préparer la scène"),
				sItem(tx("Open your account", "Kundenkonto öffnen", "Hesabınızı açın", "Abra su cuenta", "Ouvrez votre compte"),
					tx("After your order you find your access data there, ready to be copied.",
						"Nach Ihrer Bestellung finden Sie dort Ihre Zugangsdaten, bereit zum Kopieren.",
						"Siparişinizden sonra erişim bilgilerinizi orada, kopyalamaya hazır bulursunuz.",
						"Tras su pedido encontrará allí sus datos de acceso, listos para copiar.",
						"Après votre commande, vous y trouvez vos identifiants, prêts à être copiés.")),
				sItem(tx("Prepare the device", "Gerät vorbereiten", "Cihazı hazırlayın", "Prepare el dispositivo", "Préparez l'appareil"),
					tx("Install the app on your television, phone, tablet or stick, or open the web player on a computer.",
						"Installieren Sie die App auf Fernseher, Smartphone, Tablet oder Stick – oder öffnen Sie am Computer den Web-Player.",
						"Uygulamayı televizyonunuza, telefonunuza, tabletinize veya çubuğunuza yükleyin ya da bilgisayarda web oynatıcıyı açın.",
						"Instale la aplicación en su televisor, teléfono, tableta o stick, o abra el reproductor web en un ordenador.",
						"Installez l'application sur votre téléviseur, téléphone, tablette ou clé, ou ouvrez le lecteur web sur un ordinateur.")),
				sItem(tx("Enter your access data", "Zugangsdaten eintragen", "Erişim bilgilerinizi girin", "Introduzca sus datos de acceso", "Saisissez vos identifiants"),
					tx("Type them in once. The device remembers them for the evenings to come.",
						"Tragen Sie sie einmal ein. Das Gerät merkt sie sich für die kommenden Abende.",
						"Bir kez yazmanız yeterli. Cihaz, gelecek akşamlar için onları hatırlar.",
						"Escríbalos una sola vez. El dispositivo los recuerda para las próximas veladas.",
						"Saisissez-les une seule fois. L'appareil les retient pour les soirées à venir.")),
				sItem(tx("Dim the lights", "Licht dimmen", "Işıkları kısın", "Baje las luces", "Tamisez la lumière"),
					tx("Choose a channel, a film or a series and lean back.",
						"Wählen Sie einen Sender, einen Film oder eine Serie und lehnen Sie sich zurück.",
						"Bir kanal, bir film veya bir dizi seçin ve arkanıza yaslanın.",
						"Elija un canal, una película o una serie y acomódese.",
						"Choisissez une chaîne, un film ou une série, et détendez-vous."))),
			sCTA(
				tx("Is your device not listed?", "Ihr Gerät ist nicht dabei?", "Cihazınız listede yok mu?", "¿Su dispositivo no aparece?", "Votre appareil n'apparaît pas ?"),
				tx("Tell us what you would like to watch on, and we will tell you whether it works.",
					"Schreiben Sie uns, worauf Sie sehen möchten – wir sagen Ihnen, ob es funktioniert.",
					"Hangi cihazda izlemek istediğinizi bize yazın; çalışıp çalışmadığını size bildirelim.",
					"Díganos en qué desea ver y le indicaremos si funciona.",
					"Dites-nous sur quel appareil vous souhaitez regarder, et nous vous dirons si cela fonctionne."),
				tx("Ask us", "Fragen Sie uns", "Bize sorun", "Pregúntenos", "Nous demander"),
				"contact")),
		sPage("contact", "contact",
			tx("Contact", "Kontakt", "İletişim", "Contacto", "Contact"),
			tx("Something stands between you and your film night? Write to our support through the contact form or by e-mail, and we will look into it.",
				"Steht etwas zwischen Ihnen und Ihrem Filmabend? Schreiben Sie unserem Support über das Kontaktformular oder per E-Mail – wir kümmern uns darum.",
				"Film gecenizle aranıza bir şey mi girdi? İletişim formu veya e-posta ile destek ekibimize yazın; konuyla ilgilenelim.",
				"¿Algo se interpone entre usted y su noche de cine? Escriba a nuestro soporte mediante el formulario de contacto o por correo y lo revisaremos.",
				"Quelque chose vous sépare de votre soirée cinéma ? Écrivez à notre assistance via le formulaire de contact ou par e-mail, nous nous en occupons."),
			sContact(
				tx("A word with us", "Ein Wort mit uns", "Bize bir çift söz", "Unas palabras con nosotros", "Un mot avec nous"),
				tx("Questions before ordering, or trouble on the evening itself: write to us here. Please name your device and the e-mail address of your account.",
					"Fragen vor der Bestellung oder Schwierigkeiten am Abend selbst: Schreiben Sie uns hier. Nennen Sie bitte Ihr Gerät und die E-Mail-Adresse Ihres Kundenkontos.",
					"Sipariş öncesi sorular ya da akşamın ortasında bir sorun: bize buradan yazın. Lütfen cihazınızı ve hesabınızın e-posta adresini belirtin.",
					"Dudas antes de pedir o problemas en plena velada: escríbanos aquí. Indique, por favor, su dispositivo y el correo electrónico de su cuenta.",
					"Des questions avant de commander, ou un souci le soir même : écrivez-nous ici. Merci d'indiquer votre appareil et l'adresse e-mail de votre compte.")),
			sFAQ(
				tx("Before you write", "Bevor Sie schreiben", "Yazmadan önce", "Antes de escribir", "Avant d'écrire"),
				sItem(tx("Where do I find my access data?", "Wo finde ich meine Zugangsdaten?", "Erişim bilgilerimi nerede bulurum?", "¿Dónde encuentro mis datos de acceso?", "Où trouver mes identifiants ?"),
					tx("In your account, next to your subscription. They appear there as soon as the payment is confirmed.",
						"In Ihrem Kundenkonto, bei Ihrem Abonnement. Dort erscheinen sie, sobald die Zahlung bestätigt ist.",
						"Hesabınızda, aboneliğinizin yanında. Ödeme onaylanır onaylanmaz orada görünürler.",
						"En su cuenta, junto a su suscripción. Aparecen allí en cuanto se confirma el pago.",
						"Dans votre compte, à côté de votre abonnement. Ils y apparaissent dès que le paiement est confirmé.")),
				sItem(tx("What should my message contain?", "Was sollte in meiner Nachricht stehen?", "Mesajımda neler bulunmalı?", "¿Qué debe incluir mi mensaje?", "Que doit contenir mon message ?"),
					tx("The device you watch on, what you tried, and what appeared on the screen. That lets us help without asking twice.",
						"Das Gerät, auf dem Sie sehen, was Sie versucht haben und was auf dem Bildschirm erschien. So können wir helfen, ohne nachfragen zu müssen.",
						"İzlediğiniz cihaz, denedikleriniz ve ekranda görünen şey. Böylece tekrar sormadan yardımcı olabiliriz.",
						"El dispositivo en el que ve, lo que ha probado y lo que apareció en pantalla. Así podremos ayudarle sin preguntar dos veces.",
						"L'appareil utilisé, ce que vous avez essayé et ce qui s'est affiché à l'écran. Nous pourrons ainsi vous aider sans vous redemander.")))),
	}
}

// cleanSamples: friendly, plain, like a service desk; short sentences.
func cleanSamples() []samplePage {
	return []samplePage{
		sPage("", "home", nil,
			tx("Television, films and series in one simple subscription. Order online, find your access in your account and start watching on your own devices.",
				"Fernsehen, Filme und Serien in einem einfachen Abonnement. Online bestellen, Zugang im Kundenkonto finden und auf den eigenen Geräten losschauen.",
				"Televizyon, film ve diziler tek ve sade bir abonelikte. İnternetten sipariş verin, erişiminizi hesabınızda bulun ve kendi cihazlarınızda izleyin.",
				"Televisión, películas y series en una suscripción sencilla. Haga su pedido en línea, encuentre el acceso en su cuenta y véalo en sus dispositivos.",
				"Télévision, films et séries dans un abonnement simple. Commandez en ligne, retrouvez vos accès dans votre compte et regardez sur vos appareils."),
			sHero(
				tx("Television made simple", "Fernsehen, ganz einfach", "Televizyon, sade haliyle", "La televisión, así de sencilla", "La télévision, tout simplement"),
				tx("Live channels, films and series in one place. Order in a few minutes. We are here if you need help.",
					"Live-Sender, Filme und Serien an einem Ort. In wenigen Minuten bestellt. Wenn Sie Hilfe brauchen, sind wir da.",
					"Canlı kanallar, filmler ve diziler tek bir yerde. Birkaç dakikada sipariş verin. Yardıma ihtiyacınız olursa buradayız.",
					"Canales en directo, películas y series en un solo lugar. El pedido lleva unos minutos. Si necesita ayuda, aquí estamos.",
					"Chaînes en direct, films et séries au même endroit. La commande prend quelques minutes. Besoin d'aide ? Nous sommes là."),
				tx("See our plans", "Unsere Tarife ansehen", "Paketlerimizi inceleyin", "Ver nuestros planes", "Voir nos formules"),
				"pricing",
				tx("Live channels", "Live-Sender", "Canlı kanallar", "Canales en directo", "Chaînes en direct"),
				tx("Film library", "Filmbibliothek", "Film arşivi", "Videoteca", "Vidéothèque"),
				tx("Easy set-up", "Einfache Einrichtung", "Kolay kurulum", "Configuración fácil", "Installation facile")),
			sFeatures(
				tx("What you get", "Das bekommen Sie", "Size sunduklarımız", "Lo que recibe", "Ce que vous obtenez"),
				sPoint("tv",
					tx("Live TV channels", "Live-TV-Sender", "Canlı TV kanalları", "Canales de TV en directo", "Chaînes de TV en direct"),
					tx("Open the app and watch live television. The channels are sorted into groups.",
						"Öffnen Sie die App und sehen Sie live fern. Die Sender sind in Gruppen sortiert.",
						"Uygulamayı açın ve canlı televizyon izleyin. Kanallar gruplara ayrılmıştır.",
						"Abra la aplicación y vea la televisión en directo. Los canales están ordenados por grupos.",
						"Ouvrez l'application et regardez la télévision en direct. Les chaînes sont classées par groupes.")),
				sPoint("film",
					tx("Films and series on demand", "Filme und Serien auf Abruf", "İstediğiniz zaman film ve dizi", "Películas y series a la carta", "Films et séries à la demande"),
					tx("The library is part of your subscription. Start a title when it suits you.",
						"Die Bibliothek gehört zu Ihrem Abonnement. Starten Sie einen Titel, wann es Ihnen passt.",
						"Arşiv aboneliğinize dahildir. Size uygun olduğunda bir yapımı başlatın.",
						"La videoteca forma parte de su suscripción. Empiece un título cuando le venga bien.",
						"La vidéothèque fait partie de votre abonnement. Lancez un titre quand cela vous convient.")),
				sPoint("devices",
					tx("Works on your devices", "Läuft auf Ihren Geräten", "Cihazlarınızda çalışır", "Funciona en sus dispositivos", "Fonctionne sur vos appareils"),
					tx("Use a Smart TV, a phone, a tablet, a streaming stick, a computer or a MAG box.",
						"Nutzen Sie Smart-TV, Smartphone, Tablet, Streaming-Stick, Computer oder MAG-Box.",
						"Akıllı TV, telefon, tablet, TV çubuğu, bilgisayar veya MAG kutusu kullanın.",
						"Utilice un Smart TV, un teléfono, una tableta, un stick de streaming, un ordenador o una caja MAG.",
						"Utilisez une Smart TV, un téléphone, une tablette, une clé de streaming, un ordinateur ou un boîtier MAG.")),
				sPoint("headset",
					tx("Help when you need it", "Hilfe, wenn Sie sie brauchen", "İhtiyaç duyduğunuzda yardım", "Ayuda cuando la necesite", "De l'aide quand il le faut"),
					tx("Stuck somewhere? Send us a message. We read every one.",
						"Kommen Sie nicht weiter? Schicken Sie uns eine Nachricht. Wir lesen jede.",
						"Bir yerde mi takıldınız? Bize bir mesaj gönderin. Her mesajı okuyoruz.",
						"¿Se ha quedado atascado? Envíenos un mensaje. Los leemos todos.",
						"Vous êtes bloqué ? Envoyez-nous un message. Nous les lisons tous."))),
			sHow(
				tx("How it works", "So funktioniert es", "Nasıl çalışır?", "Cómo funciona", "Comment ça marche"),
				sItem(tx("Pick a plan", "Tarif aussuchen", "Bir paket seçin", "Escoja un plan", "Sélectionnez une formule"),
					tx("Choose the term and the number of connections you need.",
						"Wählen Sie die Laufzeit und die Zahl der Verbindungen, die Sie brauchen.",
						"İhtiyacınız olan süreyi ve bağlantı sayısını seçin.",
						"Elija el plazo y el número de conexiones que necesita.",
						"Choisissez la durée et le nombre de connexions dont vous avez besoin.")),
				sItem(tx("Order and pay", "Bestellen und bezahlen", "Sipariş verin ve ödeyin", "Haga el pedido y pague", "Commandez et payez"),
					tx("Create your account and pay with a method this shop offers.",
						"Legen Sie Ihr Kundenkonto an und zahlen Sie mit einer Zahlungsart, die dieser Shop anbietet.",
						"Hesabınızı oluşturun ve bu mağazanın sunduğu bir yöntemle ödeyin.",
						"Cree su cuenta y pague con un método que ofrezca esta tienda.",
						"Créez votre compte et payez avec un moyen proposé par cette boutique.")),
				sItem(tx("Start watching", "Losschauen", "İzlemeye başlayın", "Empiece a ver", "Commencez à regarder"),
					tx("Your access data are in your account. Put them into the app. That is all.",
						"Ihre Zugangsdaten stehen im Kundenkonto. Geben Sie sie in der App ein. Das ist alles.",
						"Erişim bilgileriniz hesabınızdadır. Onları uygulamaya yazın. Hepsi bu.",
						"Sus datos de acceso están en su cuenta. Introdúzcalos en la aplicación. Eso es todo.",
						"Vos identifiants sont dans votre compte. Entrez-les dans l'application. C'est tout."))),
			sPricing(
				tx("Our plans", "Unsere Tarife", "Paketlerimiz", "Nuestros planes", "Nos formules"),
				tx("Every plan has a clear term and a clear number of connections. You see the price before you order.",
					"Jeder Tarif hat eine klare Laufzeit und eine klare Zahl an Verbindungen. Den Preis sehen Sie, bevor Sie bestellen.",
					"Her paketin net bir süresi ve net bir bağlantı sayısı vardır. Fiyatı sipariş vermeden önce görürsünüz.",
					"Cada plan tiene un plazo claro y un número claro de conexiones. Verá el precio antes de hacer el pedido.",
					"Chaque formule a une durée claire et un nombre clair de connexions. Vous voyez le prix avant de commander."),
				3, false),
			sDevices(
				tx("Supported devices", "Unterstützte Geräte", "Desteklenen cihazlar", "Dispositivos compatibles", "Appareils compatibles"),
				tx("Smart TV: install the app and sign in.", "Smart-TV: App installieren und anmelden.", "Akıllı TV: uygulamayı yükleyin ve oturum açın.", "Smart TV: instale la aplicación e inicie sesión.", "Smart TV : installez l'application et connectez-vous."),
				tx("Android phone or tablet: the app is all you need.", "Android-Smartphone oder -Tablet: Sie brauchen nur die App.", "Android telefon veya tablet: yalnızca uygulama yeterli.", "Teléfono o tableta Android: solo necesita la aplicación.", "Téléphone ou tablette Android : l'application suffit."),
				tx("iPhone and iPad: same app, same access data.", "iPhone und iPad: dieselbe App, dieselben Zugangsdaten.", "iPhone ve iPad: aynı uygulama, aynı erişim bilgileri.", "iPhone y iPad: la misma aplicación, los mismos datos de acceso.", "iPhone et iPad : même application, mêmes identifiants."),
				tx("Streaming stick: plug it in and install the app.", "Streaming-Stick: einstecken und App installieren.", "TV çubuğu: takın ve uygulamayı yükleyin.", "Stick de streaming: conéctelo e instale la aplicación.", "Clé de streaming : branchez-la et installez l'application."),
				tx("Computer: use the web player in your browser.", "Computer: Nutzen Sie den Web-Player im Browser.", "Bilgisayar: tarayıcınızdaki web oynatıcıyı kullanın.", "Ordenador: use el reproductor web en su navegador.", "Ordinateur : utilisez le lecteur web dans votre navigateur."),
				tx("MAG box: enter the portal address from your account.", "MAG-Box: Portal-Adresse aus dem Kundenkonto eintragen.", "MAG kutusu: hesabınızdaki portal adresini girin.", "Caja MAG: introduzca la dirección del portal de su cuenta.", "Boîtier MAG : saisissez l'adresse du portail indiquée dans votre compte.")),
			sStats(),
			sFAQ(
				tx("Good to know", "Gut zu wissen", "Bilmeniz gerekenler", "Conviene saber", "Bon à savoir"),
				sItem(tx("Is this a contract that keeps running?", "Ist das ein Vertrag, der immer weiterläuft?", "Bu, sürekli devam eden bir sözleşme mi?", "¿Es un contrato que sigue en marcha indefinidamente?", "Est-ce un contrat qui continue sans fin ?"),
					tx("No. Your subscription has a fixed term. It ends on its own. You decide if you want a new one.",
						"Nein. Ihr Abonnement hat eine feste Laufzeit. Es endet von selbst. Sie entscheiden, ob Sie ein neues möchten.",
						"Hayır. Aboneliğinizin sabit bir süresi vardır. Kendiliğinden biter. Yenisini isteyip istemediğinize siz karar verirsiniz.",
						"No. Su suscripción tiene un plazo fijo. Termina por sí sola. Usted decide si quiere una nueva.",
						"Non. Votre abonnement a une durée fixe. Il se termine de lui-même. Vous décidez si vous en voulez un nouveau.")),
				sItem(tx("When do I receive my access?", "Wann erhalte ich meinen Zugang?", "Erişimimi ne zaman alırım?", "¿Cuándo recibo mi acceso?", "Quand vais-je recevoir mes accès ?"),
					tx("Right after your payment is confirmed. You will find the data in your account.",
						"Gleich nachdem Ihre Zahlung bestätigt wurde. Die Daten finden Sie in Ihrem Kundenkonto.",
						"Ödemeniz onaylandıktan hemen sonra. Bilgileri hesabınızda bulursunuz.",
						"Justo después de que se confirme su pago. Encontrará los datos en su cuenta.",
						"Juste après la confirmation de votre paiement. Vous trouverez les données dans votre compte.")),
				sItem(tx("Can my family watch too?", "Kann meine Familie mitschauen?", "Ailem de izleyebilir mi?", "¿Puede ver también mi familia?", "Ma famille peut-elle regarder aussi ?"),
					tx("Yes. Check the number of connections in the plan. It tells you how many devices can watch together.",
						"Ja. Achten Sie auf die Zahl der Verbindungen im Tarif. Sie zeigt, wie viele Geräte zusammen schauen können.",
						"Evet. Paketteki bağlantı sayısına bakın. Kaç cihazın birlikte izleyebileceğini gösterir.",
						"Sí. Fíjese en el número de conexiones del plan. Indica cuántos dispositivos pueden ver al mismo tiempo.",
						"Oui. Vérifiez le nombre de connexions de la formule. Il indique combien d'appareils peuvent regarder ensemble."))),
			sPayment(
				tx("Ways to pay", "Zahlungsarten", "Ödeme seçenekleri", "Formas de pago", "Moyens de paiement"),
				tx("You choose your payment method at checkout. You pay once per term. There are no automatic charges.",
					"Ihre Zahlungsart wählen Sie an der Kasse. Sie zahlen einmal pro Laufzeit. Es gibt keine automatischen Abbuchungen.",
					"Ödeme yönteminizi ödeme adımında seçersiniz. Her süre için bir kez ödersiniz. Otomatik tahsilat yoktur.",
					"Usted elige el método de pago al finalizar la compra. Paga una vez por plazo. No hay cargos automáticos.",
					"Vous choisissez votre moyen de paiement à la caisse. Vous payez une fois par durée. Il n'y a aucun prélèvement automatique.")),
			sLogos(tx("Some of the channels", "Einige der Sender", "Kanallardan bazıları", "Algunos de los canales", "Quelques-unes des chaînes")),
			sCTA(
				tx("Shall we get you started?", "Sollen wir loslegen?", "Başlayalım mı?", "¿Empezamos?", "On commence ?"),
				tx("Take a look at the plans. Choose the one that fits.",
					"Schauen Sie sich die Tarife an. Wählen Sie den, der passt.",
					"Paketlere bir göz atın. Size uyanı seçin.",
					"Eche un vistazo a los planes. Elija el que le convenga.",
					"Regardez les formules. Choisissez celle qui vous convient."),
				tx("Choose a plan now", "Jetzt Tarif wählen", "Şimdi paket seçin", "Elegir un plan ahora", "Choisir une formule"),
				"pricing")),
		sPage("pricing", "pricing",
			tx("Plans and prices", "Tarife und Preise", "Paketler ve fiyatlar", "Planes y precios", "Formules et tarifs"),
			tx("All plans at a glance: term, connections and price. Each subscription ends on its own, and you renew it in your account only if you want to.",
				"Alle Tarife auf einen Blick: Laufzeit, Verbindungen und Preis. Jedes Abonnement endet von selbst; verlängert wird nur, wenn Sie es im Kundenkonto tun.",
				"Tüm paketler tek bakışta: süre, bağlantı sayısı ve fiyat. Her abonelik kendiliğinden biter; yalnızca isterseniz hesabınızdan yenilersiniz.",
				"Todos los planes de un vistazo: plazo, conexiones y precio. Cada suscripción termina sola, y usted la renueva en su cuenta solo si quiere.",
				"Toutes les formules en un coup d'œil : durée, connexions et prix. Chaque abonnement prend fin seul ; vous le renouvelez dans votre compte si vous le voulez."),
			sPricing(
				tx("Compare the plans", "Tarife vergleichen", "Paketleri karşılaştırın", "Compare los planes", "Comparez les formules"),
				tx("The table shows what each plan includes. Not sure which one fits? Ask us. We are happy to help.",
					"Die Tabelle zeigt, was jeder Tarif enthält. Unsicher, welcher passt? Fragen Sie uns. Wir helfen gern.",
					"Tablo her paketin neleri içerdiğini gösterir. Hangisinin uygun olduğundan emin değil misiniz? Bize sorun. Memnuniyetle yardımcı oluruz.",
					"La tabla muestra lo que incluye cada plan. ¿No sabe cuál le conviene? Pregúntenos. Le ayudamos con gusto.",
					"Le tableau montre ce que comprend chaque formule. Vous hésitez ? Demandez-nous. Nous vous aidons volontiers."),
				0, true),
			sPayment(
				tx("How to pay", "So bezahlen Sie", "Nasıl ödeme yapılır?", "Cómo pagar", "Comment payer"),
				tx("The checkout lists the payment methods of this shop. Follow the steps shown there. Your access appears once the payment is confirmed.",
					"Die Kasse zeigt die Zahlungsarten dieses Shops. Folgen Sie den Schritten dort. Ihr Zugang erscheint, sobald die Zahlung bestätigt ist.",
					"Ödeme adımı bu mağazanın ödeme yöntemlerini listeler. Orada gösterilen adımları izleyin. Ödeme onaylanınca erişiminiz görünür.",
					"En la caja figuran los métodos de pago de esta tienda. Siga los pasos indicados. Su acceso aparece cuando se confirma el pago.",
					"La caisse affiche les moyens de paiement de cette boutique. Suivez les étapes indiquées. Vos accès apparaissent une fois le paiement confirmé.")),
			sFAQ(
				tx("Questions about payment", "Fragen zur Zahlung", "Ödemeyle ilgili sorular", "Preguntas sobre el pago", "Questions sur le paiement"),
				sItem(tx("Which payment methods can I use?", "Welche Zahlungsarten kann ich nutzen?", "Hangi ödeme yöntemlerini kullanabilirim?", "¿Qué métodos de pago puedo utilizar?", "Quels moyens de paiement puis-je utiliser ?"),
					tx("The ones shown at checkout. They depend on this shop. Choose one and you will see what to do next.",
						"Die an der Kasse gezeigten. Sie hängen von diesem Shop ab. Wählen Sie eine aus, dann sehen Sie die nächsten Schritte.",
						"Ödeme adımında gösterilenleri. Bunlar bu mağazaya göre değişir. Birini seçin; sonraki adımı görürsünüz.",
						"Los que se muestran en la caja. Dependen de esta tienda. Elija uno y verá qué hacer a continuación.",
						"Ceux affichés à la caisse. Ils dépendent de cette boutique. Choisissez-en un et vous verrez la marche à suivre.")),
				sItem(tx("Do I have to cancel at the end?", "Muss ich am Ende kündigen?", "Sonunda iptal etmem gerekir mi?", "¿Tengo que cancelar al final?", "Dois-je résilier à la fin ?"),
					tx("No. There is nothing to cancel. The subscription simply ends. To keep watching, renew it in your account.",
						"Nein. Es gibt nichts zu kündigen. Das Abonnement endet einfach. Zum Weiterschauen verlängern Sie es im Kundenkonto.",
						"Hayır. İptal edilecek bir şey yok. Abonelik kendiliğinden sona erer. İzlemeye devam etmek için hesabınızdan yenileyin.",
						"No. No hay nada que cancelar. La suscripción simplemente termina. Para seguir viendo, renuévela en su cuenta.",
						"Non. Il n'y a rien à résilier. L'abonnement se termine simplement. Pour continuer, renouvelez-le dans votre compte.")),
				sItem(tx("Can I switch to a different plan?", "Kann ich den Tarif wechseln?", "Farklı bir pakete geçebilir miyim?", "¿Puedo cambiar de plan?", "Puis-je changer de formule ?"),
					tx("Yes, at your next renewal you can pick any plan. Need a change earlier? Contact us and we will look at it together.",
						"Ja, bei der nächsten Verlängerung können Sie jeden Tarif wählen. Früher wechseln? Melden Sie sich, wir schauen es uns gemeinsam an.",
						"Evet, bir sonraki yenilemede istediğiniz paketi seçebilirsiniz. Daha erken mi değiştirmek istiyorsunuz? Bize ulaşın, birlikte bakalım.",
						"Sí, en la próxima renovación puede elegir cualquier plan. ¿Necesita cambiar antes? Contáctenos y lo vemos juntos.",
						"Oui, au prochain renouvellement vous pouvez prendre n'importe quelle formule. Besoin de changer avant ? Contactez-nous, nous verrons cela ensemble.")))),
		sPage("faq", "faq",
			tx("Help and FAQ", "Hilfe und FAQ", "Yardım ve SSS", "Ayuda y preguntas frecuentes", "Aide et FAQ"),
			tx("Short answers to the usual questions: what you need, which devices work, how many can watch together, payment, renewal and how to contact us.",
				"Kurze Antworten auf die üblichen Fragen: was Sie brauchen, welche Geräte gehen, wie viele zusammen schauen können, Zahlung, Verlängerung und Kontakt.",
				"Sık sorulan sorulara kısa yanıtlar: neye ihtiyacınız var, hangi cihazlar çalışır, kaç kişi birlikte izleyebilir, ödeme, yenileme ve bize ulaşma.",
				"Respuestas breves a las dudas habituales: qué necesita, qué dispositivos sirven, cuántos pueden ver a la vez, pago, renovación y cómo contactarnos.",
				"Des réponses courtes aux questions courantes : le nécessaire, les appareils, le nombre de personnes en même temps, paiement, renouvellement et contact."),
			sFAQ(
				tx("Help and answers", "Hilfe und Antworten", "Yardım ve yanıtlar", "Ayuda y respuestas", "Aide et réponses"),
				sItem(tx("What do I need to get started?", "Was brauche ich für den Start?", "Başlamak için neye ihtiyacım var?", "¿Qué necesito para empezar?", "Que faut-il pour commencer ?"),
					tx("Three things: internet, a supported device and a plan. We do not send any hardware.",
						"Drei Dinge: Internet, ein unterstütztes Gerät und einen Tarif. Wir verschicken keine Hardware.",
						"Üç şey: internet, desteklenen bir cihaz ve bir paket. Herhangi bir donanım göndermiyoruz.",
						"Tres cosas: internet, un dispositivo compatible y un plan. No enviamos ningún aparato.",
						"Trois choses : internet, un appareil compatible et une formule. Nous n'envoyons aucun matériel.")),
				sItem(tx("Which devices are supported?", "Welche Geräte werden unterstützt?", "Hangi cihazlar destekleniyor?", "¿Qué dispositivos son compatibles?", "Quels appareils sont pris en charge ?"),
					tx("Smart TVs, Android phones and tablets, iPhone and iPad, streaming sticks and MAG boxes. On a computer you watch in the browser.",
						"Smart-TVs, Android-Smartphones und -Tablets, iPhone und iPad, Streaming-Sticks und MAG-Boxen. Am Computer schauen Sie im Browser.",
						"Akıllı TV'ler, Android telefon ve tabletler, iPhone ve iPad, TV çubukları ve MAG kutuları. Bilgisayarda tarayıcıdan izlersiniz.",
						"Smart TV, teléfonos y tabletas Android, iPhone y iPad, sticks de streaming y cajas MAG. En un ordenador se ve desde el navegador.",
						"Smart TV, téléphones et tablettes Android, iPhone et iPad, clés de streaming et boîtiers MAG. Sur ordinateur, vous regardez dans le navigateur.")),
				sItem(tx("How many devices can watch together?", "Wie viele Geräte können zusammen schauen?", "Kaç cihaz birlikte izleyebilir?", "¿Cuántos dispositivos pueden ver a la vez?", "Combien d'appareils peuvent regarder ensemble ?"),
					tx("That is the number of connections in your plan. One connection means one device at a time. Need more? Take a plan with more connections.",
						"Das ist die Zahl der Verbindungen in Ihrem Tarif. Eine Verbindung heißt: ein Gerät zur selben Zeit. Mehr nötig? Nehmen Sie einen Tarif mit mehr Verbindungen.",
						"Bu, paketinizdeki bağlantı sayısıdır. Bir bağlantı, aynı anda bir cihaz demektir. Daha fazlası mı gerekli? Daha çok bağlantılı bir paket alın.",
						"Es el número de conexiones de su plan. Una conexión equivale a un dispositivo a la vez. ¿Necesita más? Elija un plan con más conexiones.",
						"C'est le nombre de connexions de votre formule. Une connexion, c'est un appareil à la fois. Il en faut plus ? Prenez une formule avec plus de connexions.")),
				sItem(tx("How fast do I get access after paying?", "Wie schnell erhalte ich nach der Zahlung Zugang?", "Ödemeden sonra erişimi ne kadar çabuk alırım?", "¿Con qué rapidez recibo el acceso tras pagar?", "En combien de temps ai-je mes accès après le paiement ?"),
					tx("Your access data show up in your account when the payment is confirmed. Some methods need a short moment for that.",
						"Ihre Zugangsdaten erscheinen im Kundenkonto, wenn die Zahlung bestätigt ist. Manche Zahlungsarten brauchen dafür einen kurzen Moment.",
						"Ödeme onaylandığında erişim bilgileriniz hesabınızda belirir. Bazı yöntemlerde bu kısa bir süre alır.",
						"Sus datos de acceso se muestran en su cuenta cuando el pago queda confirmado. Algunos métodos requieren un breve momento.",
						"Vos identifiants s'affichent dans votre compte quand le paiement est confirmé. Certains moyens demandent un court instant.")),
				sItem(tx("How do I renew my subscription?", "Wie verlängere ich mein Abonnement?", "Aboneliğimi nasıl yenilerim?", "¿Cómo renuevo mi suscripción?", "Comment renouveler mon abonnement ?"),
					tx("Sign in to your account and choose renew. Nothing renews automatically. If you do nothing, the subscription just ends.",
						"Melden Sie sich im Kundenkonto an und wählen Sie Verlängern. Nichts verlängert sich automatisch. Wenn Sie nichts tun, endet das Abonnement einfach.",
						"Hesabınıza giriş yapın ve yenilemeyi seçin. Hiçbir şey otomatik yenilenmez. Bir şey yapmazsanız abonelik sona erer.",
						"Entre en su cuenta y elija renovar. Nada se renueva automáticamente. Si no hace nada, la suscripción termina sin más.",
						"Connectez-vous à votre compte et choisissez de renouveler. Rien ne se renouvelle automatiquement. Sans action de votre part, l'abonnement s'arrête.")),
				sItem(tx("How can I reach support?", "Wie erreiche ich den Support?", "Desteğe nasıl ulaşabilirim?", "¿Cómo contacto con soporte?", "Comment joindre l'assistance ?"),
					tx("Use the contact form on this site or send us an e-mail. Tell us your device and your account e-mail.",
						"Nutzen Sie das Kontaktformular auf dieser Seite oder schreiben Sie uns eine E-Mail. Nennen Sie uns Ihr Gerät und die E-Mail Ihres Kundenkontos.",
						"Bu sitedeki iletişim formunu kullanın veya bize e-posta gönderin. Cihazınızı ve hesap e-postanızı bize bildirin.",
						"Use el formulario de contacto de este sitio o envíenos un correo. Indíquenos su dispositivo y el correo de su cuenta.",
						"Utilisez le formulaire de contact de ce site ou envoyez-nous un e-mail. Indiquez votre appareil et l'e-mail de votre compte."))),
			sCTA(
				tx("Everything clear?", "Alles klar?", "Her şey anlaşıldı mı?", "¿Todo claro?", "Tout est clair ?"),
				tx("Then find the plan that fits you.",
					"Dann finden Sie den Tarif, der zu Ihnen passt.",
					"O zaman size uygun paketi bulun.",
					"Entonces encuentre el plan que le encaja.",
					"Alors trouvez la formule qui vous correspond."),
				tx("Show plans", "Tarife anzeigen", "Paketleri göster", "Mostrar planes", "Afficher les formules"),
				"pricing")),
		sPage("devices", "devices",
			tx("Supported devices", "Unterstützte Geräte", "Desteklenen cihazlar", "Dispositivos compatibles", "Appareils compatibles"),
			tx("See which devices work with our service and how to set them up: Smart TV, Android, iPhone and iPad, streaming stick, computer and MAG box.",
				"Hier sehen Sie, welche Geräte mit unserem Angebot funktionieren und wie Sie sie einrichten: Smart-TV, Android, iPhone und iPad, Stick, Computer, MAG-Box.",
				"Hizmetimizle hangi cihazların çalıştığını ve nasıl kurulduğunu görün: Akıllı TV, Android, iPhone ve iPad, TV çubuğu, bilgisayar ve MAG kutusu.",
				"Vea qué dispositivos funcionan con nuestro servicio y cómo configurarlos: Smart TV, Android, iPhone y iPad, stick de streaming, ordenador y caja MAG.",
				"Voyez quels appareils fonctionnent avec notre service et comment les régler : Smart TV, Android, iPhone et iPad, clé de streaming, ordinateur et boîtier MAG."),
			sDevices(
				tx("Your device, step by step", "Ihr Gerät, Schritt für Schritt", "Cihazınız, adım adım", "Su dispositivo, paso a paso", "Votre appareil, pas à pas"),
				tx("Install the app on your Smart TV. Open it and type in the access data from your account.",
					"Installieren Sie die App auf Ihrem Smart-TV. Öffnen Sie sie und geben Sie die Zugangsdaten aus dem Kundenkonto ein.",
					"Uygulamayı Akıllı TV'nize yükleyin. Açın ve hesabınızdaki erişim bilgilerini yazın.",
					"Instale la aplicación en su Smart TV. Ábrala y escriba los datos de acceso de su cuenta.",
					"Installez l'application sur votre Smart TV. Ouvrez-la et entrez les identifiants de votre compte."),
				tx("Install the app on your Android phone or tablet. Sign in once and you are set.",
					"Installieren Sie die App auf Ihrem Android-Smartphone oder -Tablet. Einmal anmelden, fertig.",
					"Uygulamayı Android telefonunuza veya tabletinize yükleyin. Bir kez oturum açın, hazırsınız.",
					"Instale la aplicación en su teléfono o tableta Android. Inicie sesión una vez y listo.",
					"Installez l'application sur votre téléphone ou tablette Android. Connectez-vous une fois et c'est prêt."),
				tx("Install the app on your iPhone or iPad. Your access data work here too.",
					"Installieren Sie die App auf iPhone oder iPad. Ihre Zugangsdaten gelten auch hier.",
					"Uygulamayı iPhone veya iPad'inize yükleyin. Erişim bilgileriniz burada da geçerlidir.",
					"Instale la aplicación en su iPhone o iPad. Sus datos de acceso también sirven aquí.",
					"Installez l'application sur votre iPhone ou iPad. Vos identifiants fonctionnent ici aussi."),
				tx("Plug the streaming stick into your television. Install the app on it and sign in.",
					"Stecken Sie den Streaming-Stick an Ihren Fernseher. Installieren Sie darauf die App und melden Sie sich an.",
					"TV çubuğunu televizyonunuza takın. Üzerine uygulamayı yükleyin ve oturum açın.",
					"Conecte el stick de streaming a su televisor. Instale en él la aplicación e inicie sesión.",
					"Branchez la clé de streaming sur votre téléviseur. Installez-y l'application et connectez-vous."),
				tx("On a computer you need no app. Open the web player in your browser and sign in.",
					"Am Computer brauchen Sie keine App. Öffnen Sie den Web-Player im Browser und melden Sie sich an.",
					"Bilgisayarda uygulamaya gerek yoktur. Tarayıcınızda web oynatıcıyı açın ve oturum açın.",
					"En un ordenador no necesita aplicación. Abra el reproductor web en el navegador e inicie sesión.",
					"Sur ordinateur, aucune application n'est nécessaire. Ouvrez le lecteur web dans le navigateur et connectez-vous."),
				tx("Open the settings of your MAG box. Enter the portal address shown in your account and restart the box.",
					"Öffnen Sie die Einstellungen Ihrer MAG-Box. Tragen Sie die Portal-Adresse aus dem Kundenkonto ein und starten Sie die Box neu.",
					"MAG kutunuzun ayarlarını açın. Hesabınızda gösterilen portal adresini girin ve kutuyu yeniden başlatın.",
					"Abra los ajustes de su caja MAG. Introduzca la dirección del portal que figura en su cuenta y reinicie la caja.",
					"Ouvrez les réglages de votre boîtier MAG. Saisissez l'adresse du portail affichée dans votre compte et redémarrez le boîtier.")),
			sHow(
				tx("Set-up in three steps", "Einrichtung in drei Schritten", "Üç adımda kurulum", "Configuración en tres pasos", "Installation en trois étapes"),
				sItem(tx("Get your access data", "Zugangsdaten holen", "Erişim bilgilerinizi alın", "Obtenga sus datos de acceso", "Récupérez vos identifiants"),
					tx("Sign in to your account. The data are listed with your subscription.",
						"Melden Sie sich im Kundenkonto an. Die Daten stehen bei Ihrem Abonnement.",
						"Hesabınıza giriş yapın. Bilgiler aboneliğinizle birlikte listelenir.",
						"Entre en su cuenta. Los datos figuran junto a su suscripción.",
						"Connectez-vous à votre compte. Les données figurent avec votre abonnement.")),
				sItem(tx("Install the app", "App installieren", "Uygulamayı yükleyin", "Instale la aplicación", "Installez l'application"),
					tx("Put the app on your device. On a computer, just open the web player.",
						"Laden Sie die App auf Ihr Gerät. Am Computer öffnen Sie einfach den Web-Player.",
						"Uygulamayı cihazınıza kurun. Bilgisayarda yalnızca web oynatıcıyı açın.",
						"Ponga la aplicación en su dispositivo. En un ordenador, basta con abrir el reproductor web.",
						"Mettez l'application sur votre appareil. Sur ordinateur, ouvrez simplement le lecteur web.")),
				sItem(tx("Sign in and watch", "Anmelden und schauen", "Oturum açın ve izleyin", "Inicie sesión y vea", "Connectez-vous et regardez"),
					tx("Enter the data and choose a channel or a title. Done.",
						"Geben Sie die Daten ein und wählen Sie einen Sender oder einen Titel. Fertig.",
						"Bilgileri girin ve bir kanal ya da yapım seçin. Tamam.",
						"Introduzca los datos y elija un canal o un título. Listo.",
						"Entrez les données et choisissez une chaîne ou un titre. C'est fait."))),
			sCTA(
				tx("Need a hand with the set-up?", "Brauchen Sie Hilfe bei der Einrichtung?", "Kurulumda yardıma mı ihtiyacınız var?", "¿Necesita ayuda con la configuración?", "Besoin d'aide pour l'installation ?"),
				tx("Write to us. Tell us your device and we will guide you.",
					"Schreiben Sie uns. Nennen Sie Ihr Gerät, und wir begleiten Sie.",
					"Bize yazın. Cihazınızı söyleyin, size yol gösterelim.",
					"Escríbanos. Díganos qué dispositivo tiene y le guiaremos.",
					"Écrivez-nous. Indiquez votre appareil et nous vous guiderons."),
				tx("Contact support", "Support kontaktieren", "Destekle iletişime geçin", "Contactar con soporte", "Contacter l'assistance"),
				"contact")),
		sPage("contact", "contact",
			tx("Contact and support", "Kontakt und Support", "İletişim ve destek", "Contacto y soporte", "Contact et assistance"),
			tx("Do you have a question about a plan, your order or the set-up? Send us a message with the contact form or by e-mail. We are glad to help.",
				"Haben Sie eine Frage zu einem Tarif, Ihrer Bestellung oder der Einrichtung? Schreiben Sie uns über das Kontaktformular oder per E-Mail. Wir helfen gern.",
				"Bir paket, siparişiniz veya kurulum hakkında sorunuz mu var? İletişim formuyla veya e-postayla bize mesaj gönderin. Yardımcı olmaktan memnuniyet duyarız.",
				"¿Tiene alguna pregunta sobre un plan, su pedido o la configuración? Envíenos un mensaje con el formulario de contacto o por correo. Le ayudamos encantados.",
				"Une question sur une formule, votre commande ou l'installation ? Envoyez-nous un message par le formulaire de contact ou par e-mail. Nous vous aidons avec plaisir."),
			sContact(
				tx("How can we help?", "Wie können wir helfen?", "Nasıl yardımcı olabiliriz?", "¿En qué podemos ayudarle?", "Comment pouvons-nous vous aider ?"),
				tx("Fill in the form. Add your device and your account e-mail if you already have an account. We will reply by e-mail.",
					"Füllen Sie das Formular aus. Nennen Sie Ihr Gerät und die E-Mail Ihres Kundenkontos, falls Sie schon eines haben. Wir antworten per E-Mail.",
					"Formu doldurun. Hesabınız varsa cihazınızı ve hesap e-postanızı ekleyin. Size e-postayla yanıt veririz.",
					"Rellene el formulario. Añada su dispositivo y el correo de su cuenta si ya tiene una. Le responderemos por correo electrónico.",
					"Remplissez le formulaire. Ajoutez votre appareil et l'e-mail de votre compte si vous en avez déjà un. Nous répondrons par e-mail.")),
			sFAQ(
				tx("Quick answers", "Schnelle Antworten", "Hızlı yanıtlar", "Respuestas rápidas", "Réponses rapides"),
				sItem(tx("I paid. Where is my access?", "Ich habe bezahlt. Wo ist mein Zugang?", "Ödeme yaptım. Erişimim nerede?", "He pagado. ¿Dónde está mi acceso?", "J'ai payé. Où sont mes accès ?"),
					tx("Look in your account under your subscription. If the payment is still being confirmed, please wait a little and check again.",
						"Schauen Sie im Kundenkonto bei Ihrem Abonnement nach. Wird die Zahlung noch bestätigt, warten Sie bitte kurz und sehen Sie erneut nach.",
						"Hesabınızda aboneliğinizin altına bakın. Ödeme hâlâ onaylanıyorsa lütfen biraz bekleyip tekrar kontrol edin.",
						"Mire en su cuenta, en su suscripción. Si el pago aún se está confirmando, espere un poco y vuelva a comprobarlo.",
						"Regardez dans votre compte, sous votre abonnement. Si le paiement est encore en cours de confirmation, patientez un peu puis vérifiez de nouveau.")),
				sItem(tx("What helps you help me?", "Was hilft Ihnen, mir zu helfen?", "Bana yardım edebilmeniz için ne gerekli?", "¿Qué les ayuda a ayudarme?", "Qu'est-ce qui vous aide à m'aider ?"),
					tx("Your device and a short description of the problem. If the screen shows a message, please copy it for us.",
						"Ihr Gerät und eine kurze Beschreibung des Problems. Zeigt der Bildschirm eine Meldung, schreiben Sie sie bitte für uns ab.",
						"Cihazınız ve sorunun kısa bir açıklaması. Ekranda bir ileti görünüyorsa lütfen onu bize yazın.",
						"Su dispositivo y una breve descripción del problema. Si la pantalla muestra un mensaje, cópielo para nosotros, por favor.",
						"Votre appareil et une courte description du problème. Si l'écran affiche un message, merci de le recopier pour nous.")))),
	}
}

// boldSamples: punchy and direct; very short lines.
func boldSamples() []samplePage {
	return []samplePage{
		sPage("", "home", nil,
			tx("Live TV. Films. Series. One subscription, your screens. Pick a plan, pay, get your access in your account and press play. No auto-renewal.",
				"Live-TV. Filme. Serien. Ein Abo, Ihre Bildschirme. Tarif wählen, zahlen, Zugang im Kundenkonto abholen, Play drücken. Keine automatische Verlängerung.",
				"Canlı TV. Film. Dizi. Tek abonelik, sizin ekranlarınız. Paketi seçin, ödeyin, erişiminizi hesabınızdan alın, oynata basın. Otomatik yenileme yok.",
				"TV en directo. Cine. Series. Una suscripción, sus pantallas. Elija plan, pague, recoja su acceso en su cuenta y pulse play. Sin renovación automática.",
				"TV en direct. Films. Séries. Un abonnement, vos écrans. Choisissez, payez, récupérez vos accès dans votre compte, appuyez sur lecture. Sans reconduction."),
			sHero(
				tx("Press play. That's it.", "Play drücken. Fertig.", "Oynata basın. Bu kadar.", "Pulse play. Nada más.", "Appuyez sur lecture. C'est tout."),
				tx("Live TV, films, series. One subscription. Your screens.",
					"Live-TV, Filme, Serien. Ein Abo. Ihre Bildschirme.",
					"Canlı TV, film, dizi. Tek abonelik. Sizin ekranlarınız.",
					"TV en directo, cine, series. Una suscripción. Sus pantallas.",
					"TV en direct, films, séries. Un abonnement. Vos écrans."),
				tx("Choose now", "Jetzt wählen", "Paket seçin", "Elegir plan", "Choisir"),
				"pricing",
				tx("Live", "Live", "Canlı", "En directo", "En direct"),
				tx("On demand", "Auf Abruf", "İsteğe bağlı", "A la carta", "À la demande"),
				tx("Any screen", "Jeder Bildschirm", "Her ekran", "Cualquier pantalla", "Tout écran")),
			sPricing(
				tx("Pick. Pay. Play.", "Wählen. Zahlen. Schauen.", "Seçin. Ödeyin. İzleyin.", "Elija. Pague. Vea.", "Choisir. Payer. Regarder."),
				tx("Fixed term. Fixed connections. No surprises later.",
					"Feste Laufzeit. Feste Verbindungen. Keine Überraschungen danach.",
					"Sabit süre. Sabit bağlantı sayısı. Sonradan sürpriz yok.",
					"Plazo fijo. Conexiones fijas. Sin sorpresas después.",
					"Durée fixe. Connexions fixes. Aucune surprise ensuite."),
				3, false),
			sFeatures(
				tx("What's inside", "Was drin ist", "İçinde ne var?", "Qué hay dentro", "Ce qu'il y a dedans"),
				sPoint("signal",
					tx("Live TV", "Live-TV", "Canlı TV", "TV en directo", "TV en direct"),
					tx("Tune in. Watch now.", "Einschalten. Jetzt schauen.", "Açın. Hemen izleyin.", "Sintonice. Vea ya.", "Allumez. Regardez maintenant.")),
				sPoint("film",
					tx("Films. Series.", "Filme. Serien.", "Film. Dizi.", "Cine. Series.", "Films. Séries."),
					tx("A whole library. Your call, your time.", "Eine ganze Bibliothek. Ihre Wahl, Ihre Zeit.", "Koca bir arşiv. Seçim sizin, zaman sizin.", "Toda una videoteca. Usted decide qué y cuándo.", "Toute une vidéothèque. Votre choix, votre moment.")),
				sPoint("bolt",
					tx("Fast start", "Schneller Start", "Hızlı başlangıç", "Arranque rápido", "Départ rapide"),
					tx("Payment confirmed? Access is in your account.", "Zahlung bestätigt? Der Zugang liegt im Kundenkonto.", "Ödeme onaylandı mı? Erişim hesabınızda.", "¿Pago confirmado? El acceso está en su cuenta.", "Paiement confirmé ? Les accès sont dans votre compte.")),
				sPoint("lock",
					tx("No auto-renewal", "Keine Auto-Verlängerung", "Otomatik yenileme yok", "Sin renovación automática", "Pas de reconduction"),
					tx("The term ends. The charges end. You renew, or you don't.", "Laufzeit vorbei. Kosten vorbei. Sie verlängern – oder nicht.", "Süre biter. Ödeme biter. Yenilersiniz ya da yenilemezsiniz.", "Acaba el plazo. Acaban los cargos. Usted renueva, o no.", "La durée s'arrête. Les frais aussi. Vous renouvelez, ou pas."))),
			sStats(),
			sHow(
				tx("Three moves", "Drei Schritte", "Üç hamle", "Tres movimientos", "Trois gestes"),
				sItem(tx("Pick", "Wählen", "Seçin", "Elija", "Choisissez"),
					tx("One plan. Your term. Your connections.", "Ein Tarif. Ihre Laufzeit. Ihre Verbindungen.", "Tek paket. Sizin süreniz. Sizin bağlantılarınız.", "Un plan. Su plazo. Sus conexiones.", "Une formule. Votre durée. Vos connexions.")),
				sItem(tx("Pay", "Zahlen", "Ödeyin", "Pague", "Payez"),
					tx("Check out. Use a method this shop takes.", "Zur Kasse. Mit einer Zahlungsart dieses Shops.", "Ödemeye geçin. Bu mağazanın kabul ettiği bir yöntemle.", "Pase por caja. Con un método que admita esta tienda.", "Passez en caisse. Avec un moyen accepté par cette boutique.")),
				sItem(tx("Play", "Schauen", "İzleyin", "Vea", "Regardez"),
					tx("Grab your access from your account. Sign in. Go.", "Zugang aus dem Kundenkonto holen. Anmelden. Los.", "Erişiminizi hesabınızdan alın. Oturum açın. Başlayın.", "Recoja su acceso en su cuenta. Inicie sesión. Adelante.", "Prenez vos accès dans votre compte. Connectez-vous. C'est parti."))),
			sDevices(
				tx("Runs on your gear", "Läuft auf Ihrer Technik", "Cihazlarınızda çalışır, nokta", "Funciona en sus equipos", "Tourne sur votre matériel"),
				tx("Smart TV. App on, sign in.", "Smart-TV. App an, anmelden.", "Akıllı TV. Uygulamayı açın, giriş yapın.", "Smart TV. Abra la app, entre.", "Smart TV. Appli lancée, connexion."),
				tx("Android phone. Android tablet. Both.", "Android-Smartphone. Android-Tablet. Beides.", "Android telefon. Android tablet. İkisi de.", "Teléfono Android. Tableta Android. Ambos.", "Téléphone Android. Tablette Android. Les deux."),
				tx("iPhone. iPad. Sorted.", "iPhone. iPad. Läuft.", "iPhone. iPad. Tamam.", "iPhone. iPad. Hecho.", "iPhone. iPad. Réglé."),
				tx("Streaming stick. Plug in, play.", "Streaming-Stick. Einstecken, schauen.", "TV çubuğu. Takın, izleyin.", "Stick de streaming. Conecte y vea.", "Clé de streaming. Branchez, regardez."),
				tx("Computer. Browser. Nothing to install.", "Computer. Browser. Nichts zu installieren.", "Bilgisayar. Tarayıcı. Kurulum yok.", "Ordenador. Navegador. Nada que instalar.", "Ordinateur. Navigateur. Rien à installer."),
				tx("MAG box. Portal in, done.", "MAG-Box. Portal eintragen, fertig.", "MAG kutusu. Portalı girin, bitti.", "Caja MAG. Ponga el portal y listo.", "Boîtier MAG. Portail saisi, terminé.")),
			sLogos(tx("On the dial", "Im Programm", "Listede neler var?", "En la parrilla", "Au programme")),
			sPayment(
				tx("Pay your way", "Zahlen, wie es passt", "Size uyan ödeme", "Pague a su manera", "Payez à votre façon"),
				tx("Methods are listed at checkout. One payment. One term.",
					"Zahlungsarten stehen an der Kasse. Eine Zahlung. Eine Laufzeit.",
					"Yöntemler ödeme adımında. Tek ödeme. Tek süre.",
					"Los métodos están en la caja. Un pago. Un plazo.",
					"Les moyens sont listés à la caisse. Un paiement. Une durée.")),
			sFAQ(
				tx("Straight answers", "Klare Antworten", "Net yanıtlar", "Respuestas directas", "Réponses nettes"),
				sItem(tx("What is it?", "Was ist das?", "Bu nedir?", "¿Qué es?", "C'est quoi ?"),
					tx("A subscription. Live TV plus films and series. Watched in an app.",
						"Ein Abo. Live-TV plus Filme und Serien. Geschaut in einer App.",
						"Bir abonelik. Canlı TV, üstüne film ve dizi. Bir uygulamada izlenir.",
						"Una suscripción. TV en directo más cine y series. Se ve en una app.",
						"Un abonnement. TV en direct, plus films et séries. À regarder dans une appli.")),
				sItem(tx("Any auto-renewal?", "Automatische Verlängerung?", "Otomatik yenileme var mı?", "¿Hay renovación automática?", "Une reconduction automatique ?"),
					tx("None. It ends. You renew in your account if you want more.",
						"Keine. Es endet. Wer mehr will, verlängert im Kundenkonto.",
						"Yok. Biter. Devam etmek isterseniz hesabınızdan yenilersiniz.",
						"Ninguna. Se acaba. Si quiere más, renueva en su cuenta.",
						"Aucune. Il s'arrête. Pour continuer, vous renouvelez dans votre compte.")),
				sItem(tx("How many screens?", "Wie viele Bildschirme?", "Kaç ekran?", "¿Cuántas pantallas?", "Combien d'écrans ?"),
					tx("Depends on the plan. The number is on it.",
						"Kommt auf den Tarif an. Die Zahl steht dabei.",
						"Pakete göre değişir. Sayı paketin üzerinde yazar.",
						"Depende del plan. El número figura en él.",
						"Selon la formule. Le nombre est indiqué dessus."))),
			sCTA(
				tx("Stop scrolling. Start watching.", "Schluss mit Scrollen. Losschauen.", "Kaydırmayı bırakın. İzlemeye başlayın.", "Deje de bajar. Empiece a ver.", "Assez défilé. Regardez."),
				tx("Plans are one click away.", "Die Tarife sind einen Klick entfernt.", "Paketler bir tık ötede.", "Los planes están a un clic.", "Les formules sont à un clic."),
				tx("Get a plan", "Tarif holen", "Paket alın", "Quiero un plan", "Prendre une formule"),
				"pricing")),
		sPage("pricing", "pricing",
			tx("Plans", "Tarife", "Paketler", "Planes", "Formules"),
			tx("Every plan, side by side. Term, connections, price. One payment per term, no auto-renewal. Pick yours and get access in your account.",
				"Alle Tarife nebeneinander. Laufzeit, Verbindungen, Preis. Eine Zahlung pro Laufzeit, keine automatische Verlängerung. Wählen, Zugang im Kundenkonto holen.",
				"Tüm paketler yan yana. Süre, bağlantı, fiyat. Her süre için tek ödeme, otomatik yenileme yok. Paketinizi seçin, erişiminizi hesabınızdan alın.",
				"Todos los planes, lado a lado. Plazo, conexiones, precio. Un pago por plazo, sin renovación automática. Elija el suyo y recoja el acceso en su cuenta.",
				"Toutes les formules, côte à côte. Durée, connexions, prix. Un paiement par durée, sans reconduction. Choisissez et récupérez vos accès dans votre compte."),
			sPricing(
				tx("All plans. Side by side.", "Alle Tarife. Nebeneinander.", "Tüm paketler. Yan yana.", "Todos los planes. Lado a lado.", "Toutes les formules. Côte à côte."),
				tx("Same TV. Same library. Different term, different connections.",
					"Gleiches TV. Gleiche Bibliothek. Andere Laufzeit, andere Verbindungen.",
					"Aynı TV. Aynı arşiv. Farklı süre, farklı bağlantı sayısı.",
					"La misma TV. La misma videoteca. Distinto plazo, distintas conexiones.",
					"Même TV. Même vidéothèque. Autre durée, autres connexions."),
				0, true),
			sPayment(
				tx("Checkout, quick", "Kasse, kurz", "Ödeme, kısaca", "Caja, rápido", "La caisse, vite fait"),
				tx("Choose a method at checkout. Pay. Access lands in your account once it's confirmed.",
					"Zahlungsart an der Kasse wählen. Zahlen. Nach der Bestätigung landet der Zugang im Kundenkonto.",
					"Ödeme adımında yöntemi seçin. Ödeyin. Onaylanınca erişim hesabınıza düşer.",
					"Elija método en la caja. Pague. Una vez confirmado, el acceso llega a su cuenta.",
					"Choisissez un moyen à la caisse. Payez. Une fois confirmé, l'accès arrive dans votre compte.")),
			sFAQ(
				tx("Money questions", "Fragen zum Geld", "Para soruları", "Preguntas de dinero", "Questions d'argent"),
				sItem(tx("How do I pay?", "Wie zahle ich?", "Nasıl öderim?", "¿Cómo pago?", "Comment payer ?"),
					tx("At checkout. The shop's methods are listed there. Pick one.",
						"An der Kasse. Dort stehen die Zahlungsarten des Shops. Eine auswählen.",
						"Ödeme adımında. Mağazanın yöntemleri orada listelenir. Birini seçin.",
						"En la caja. Allí están los métodos de la tienda. Elija uno.",
						"À la caisse. Les moyens de la boutique y sont listés. Prenez-en un.")),
				sItem(tx("Term over. Now what?", "Laufzeit vorbei. Und jetzt?", "Süre bitti. Şimdi ne olacak?", "Se acabó el plazo. ¿Y ahora?", "Durée terminée. Et maintenant ?"),
					tx("Nothing happens. No charge. Renew in your account to keep going.",
						"Nichts passiert. Keine Abbuchung. Zum Weitermachen im Kundenkonto verlängern.",
						"Hiçbir şey olmaz. Tahsilat yok. Devam için hesabınızdan yenileyin.",
						"No pasa nada. Ningún cargo. Renueve en su cuenta para seguir.",
						"Rien ne se passe. Aucun prélèvement. Renouvelez dans votre compte pour poursuivre.")),
				sItem(tx("Bigger plan later?", "Später ein größerer Tarif?", "Sonra daha büyük paket?", "¿Un plan mayor más adelante?", "Une formule plus grande plus tard ?"),
					tx("Sure. Choose it when you renew. Mid-term? Message us.",
						"Klar. Beim Verlängern auswählen. Mitten in der Laufzeit? Schreiben Sie uns.",
						"Elbette. Yenilerken seçin. Süre ortasında mı? Bize yazın.",
						"Claro. Elíjalo al renovar. ¿A mitad de plazo? Escríbanos.",
						"Bien sûr. Prenez-la au renouvellement. En cours de durée ? Écrivez-nous.")))),
		sPage("faq", "faq",
			tx("FAQ", "FAQ", "SSS", "Preguntas frecuentes", "FAQ"),
			tx("Six questions, six short answers. What you need, where it runs, screens at once, speed after payment, renewal, support. Read it in a minute.",
				"Sechs Fragen, sechs kurze Antworten. Was Sie brauchen, wo es läuft, gleichzeitige Bildschirme, Tempo nach der Zahlung, Verlängerung, Support. In einer Minute gelesen.",
				"Altı soru, altı kısa yanıt. Ne gerekli, nerede çalışır, aynı anda kaç ekran, ödeme sonrası hız, yenileme, destek. Bir dakikada okunur.",
				"Seis preguntas, seis respuestas cortas. Qué necesita, dónde funciona, pantallas a la vez, rapidez tras el pago, renovación, soporte. Se lee en un minuto.",
				"Six questions, six réponses courtes. Le nécessaire, les appareils, les écrans simultanés, le délai après paiement, le renouvellement, l'assistance. Lu en une minute."),
			sFAQ(
				tx("Ask. Answered.", "Gefragt. Beantwortet.", "Soruldu. Yanıtlandı.", "Pregunta. Respuesta.", "Question. Réponse."),
				sItem(tx("What do I need?", "Was brauche ich?", "Ne gerekli?", "¿Qué necesito?", "Il me faut quoi ?"),
					tx("Internet. A device. A plan. Done.",
						"Internet. Ein Gerät. Einen Tarif. Fertig.",
						"İnternet. Bir cihaz. Bir paket. Tamam.",
						"Internet. Un dispositivo. Un plan. Listo.",
						"Internet. Un appareil. Une formule. Terminé.")),
				sItem(tx("Where does it run?", "Wo läuft es?", "Nerede çalışır?", "¿Dónde funciona?", "Ça tourne où ?"),
					tx("Smart TV. Android. iPhone and iPad. Streaming stick. Computer browser. MAG box.",
						"Smart-TV. Android. iPhone und iPad. Streaming-Stick. Browser am Computer. MAG-Box.",
						"Akıllı TV. Android. iPhone ve iPad. TV çubuğu. Bilgisayarda tarayıcı. MAG kutusu.",
						"Smart TV. Android. iPhone y iPad. Stick de streaming. Navegador del ordenador. Caja MAG.",
						"Smart TV. Android. iPhone et iPad. Clé de streaming. Navigateur de l'ordinateur. Boîtier MAG.")),
				sItem(tx("How many at once?", "Wie viele gleichzeitig?", "Aynı anda kaç tane?", "¿Cuántos a la vez?", "Combien à la fois ?"),
					tx("Your plan sets it. One connection, one screen. More screens, bigger plan.",
						"Ihr Tarif legt es fest. Eine Verbindung, ein Bildschirm. Mehr Bildschirme, größerer Tarif.",
						"Paketiniz belirler. Bir bağlantı, bir ekran. Daha çok ekran, daha büyük paket.",
						"Lo marca su plan. Una conexión, una pantalla. Más pantallas, plan mayor.",
						"Votre formule le fixe. Une connexion, un écran. Plus d'écrans, formule plus grande.")),
				sItem(tx("Paid. How long now?", "Bezahlt. Wie lange noch?", "Ödedim. Ne kadar sürer?", "Pagado. ¿Cuánto falta?", "Payé. C'est long ?"),
					tx("Confirmed means ready. Access shows in your account. Some methods take a moment to confirm.",
						"Bestätigt heißt bereit. Der Zugang steht im Kundenkonto. Manche Zahlungsarten brauchen kurz für die Bestätigung.",
						"Onaylandıysa hazır. Erişim hesabınızda görünür. Bazı yöntemlerde onay biraz sürer.",
						"Confirmado es listo. El acceso sale en su cuenta. Algunos métodos tardan un momento en confirmarse.",
						"Confirmé veut dire prêt. L'accès s'affiche dans votre compte. Certains moyens mettent un instant à se confirmer.")),
				sItem(tx("How do I renew?", "Wie verlängere ich?", "Nasıl yenilerim?", "¿Cómo renuevo?", "Comment renouveler ?"),
					tx("Account. Renew. Pay. Never automatic.",
						"Kundenkonto. Verlängern. Zahlen. Nie automatisch.",
						"Hesap. Yenile. Öde. Asla otomatik değil.",
						"Cuenta. Renovar. Pagar. Nunca automático.",
						"Compte. Renouveler. Payer. Jamais automatique.")),
				sItem(tx("Something's off. Who do I ask?", "Etwas hakt. Wen frage ich?", "Bir sorun var. Kime sorayım?", "Algo falla. ¿A quién pregunto?", "Un souci. À qui m'adresser ?"),
					tx("Us. Contact form or e-mail. Name your device.",
						"Uns. Kontaktformular oder E-Mail. Gerät nennen.",
						"Bize. İletişim formu ya da e-posta. Cihazınızı yazın.",
						"A nosotros. Formulario de contacto o correo. Diga su dispositivo.",
						"À nous. Formulaire de contact ou e-mail. Précisez votre appareil."))),
			sCTA(
				tx("Enough reading.", "Genug gelesen.", "Bu kadar okuma yeter.", "Basta de leer.", "Assez lu."),
				tx("The plans are right here.", "Die Tarife sind gleich hier.", "Paketler hemen burada.", "Los planes están aquí mismo.", "Les formules sont juste ici."),
				tx("See plans", "Tarife zeigen", "Paketlere bakın", "Ver planes", "Aux formules"),
				"pricing")),
		sPage("devices", "devices",
			tx("Devices", "Geräte", "Cihazlar", "Dispositivos", "Appareils"),
			tx("Six kinds of device, one subscription. Smart TV, Android, iPhone and iPad, streaming stick, computer, MAG box. Set-up takes a few short steps.",
				"Sechs Gerätearten, ein Abo. Smart-TV, Android, iPhone und iPad, Streaming-Stick, Computer, MAG-Box. Die Einrichtung braucht nur ein paar kurze Schritte.",
				"Altı cihaz türü, tek abonelik. Akıllı TV, Android, iPhone ve iPad, TV çubuğu, bilgisayar, MAG kutusu. Kurulum birkaç kısa adımdan ibaret.",
				"Seis tipos de dispositivo, una suscripción. Smart TV, Android, iPhone y iPad, stick de streaming, ordenador, caja MAG. Se configura en pocos pasos.",
				"Six types d'appareils, un abonnement. Smart TV, Android, iPhone et iPad, clé de streaming, ordinateur, boîtier MAG. L'installation tient en quelques étapes."),
			sDevices(
				tx("Your screen. Your rules.", "Ihr Bildschirm. Ihre Regeln.", "Ekran sizin. Kurallar sizin.", "Su pantalla. Sus reglas.", "Votre écran. Vos règles."),
				tx("Get the app on the TV. Sign in with your access data. Watch.",
					"App auf den Fernseher. Mit den Zugangsdaten anmelden. Schauen.",
					"Uygulamayı TV'ye kurun. Erişim bilgilerinizle giriş yapın. İzleyin.",
					"Ponga la app en la tele. Entre con sus datos de acceso. Vea.",
					"L'appli sur la télé. Connexion avec vos identifiants. Regardez."),
				tx("Phone or tablet. Get the app. Sign in. Watch anywhere with internet.",
					"Smartphone oder Tablet. App holen. Anmelden. Schauen, wo es Internet gibt.",
					"Telefon ya da tablet. Uygulamayı indirin. Giriş yapın. İnternet olan her yerde izleyin.",
					"Teléfono o tableta. Consiga la app. Entre. Vea donde haya internet.",
					"Téléphone ou tablette. Prenez l'appli. Connectez-vous. Regardez partout où il y a internet."),
				tx("Same deal on iPhone and iPad. App. Access data. Go.",
					"Genauso auf iPhone und iPad. App. Zugangsdaten. Los.",
					"iPhone ve iPad'de de aynısı. Uygulama. Erişim bilgileri. Başlayın.",
					"Lo mismo en iPhone y iPad. App. Datos de acceso. Adelante.",
					"Pareil sur iPhone et iPad. Appli. Identifiants. Allez-y."),
				tx("Stick in the TV. App on the stick. Sign in. Any TV becomes yours.",
					"Stick in den Fernseher. App auf den Stick. Anmelden. Jeder Fernseher wird Ihrer.",
					"Çubuk TV'ye. Uygulama çubuğa. Giriş yapın. Her TV sizin olur.",
					"Stick en la tele. App en el stick. Entre. Cualquier tele pasa a ser suya.",
					"La clé dans la télé. L'appli sur la clé. Connexion. N'importe quelle télé devient la vôtre."),
				tx("No app. Open the web player in the browser. Sign in. Watch.",
					"Keine App. Web-Player im Browser öffnen. Anmelden. Schauen.",
					"Uygulama yok. Web oynatıcıyı tarayıcıda açın. Giriş yapın. İzleyin.",
					"Sin app. Abra el reproductor web en el navegador. Entre. Vea.",
					"Pas d'appli. Ouvrez le lecteur web dans le navigateur. Connexion. Regardez."),
				tx("Portal address from your account. Into the box settings. Restart. Watch.",
					"Portal-Adresse aus dem Kundenkonto. In die Einstellungen der Box. Neu starten. Schauen.",
					"Portal adresi hesabınızda. Kutunun ayarlarına girin. Yeniden başlatın. İzleyin.",
					"Dirección del portal, en su cuenta. A los ajustes de la caja. Reinicie. Vea.",
					"L'adresse du portail est dans votre compte. Dans les réglages du boîtier. Redémarrez. Regardez.")),
			sHow(
				tx("Set up. Fast.", "Einrichten. Schnell.", "Kurun. Hızlıca.", "Configure. Rápido.", "Installez. Vite."),
				sItem(tx("Access", "Zugang", "Erişim", "Acceso", "Accès"),
					tx("Copy your access data from your account.", "Zugangsdaten aus dem Kundenkonto kopieren.", "Erişim bilgilerinizi hesabınızdan kopyalayın.", "Copie sus datos de acceso desde su cuenta.", "Copiez vos identifiants depuis votre compte.")),
				sItem(tx("App", "App", "Uygulama", "App", "Appli"),
					tx("App on the device. Or the web player on a computer.", "App aufs Gerät. Oder Web-Player am Computer.", "Uygulama cihaza. Ya da bilgisayarda web oynatıcı.", "App en el dispositivo. O el reproductor web en un ordenador.", "L'appli sur l'appareil. Ou le lecteur web sur ordinateur.")),
				sItem(tx("Go", "Los", "Başlayın", "Adelante", "Go"),
					tx("Paste. Sign in. Play.", "Einfügen. Anmelden. Schauen.", "Yapıştırın. Giriş yapın. Oynatın.", "Pegue. Entre. Reproduzca.", "Collez. Connectez-vous. Lecture."))),
			sCTA(
				tx("Device missing?", "Gerät fehlt?", "Cihazınız yok mu?", "¿Falta su dispositivo?", "Appareil absent ?"),
				tx("Ask. We'll tell you straight.", "Fragen Sie. Wir sagen es Ihnen direkt.", "Sorun. Açıkça söyleriz.", "Pregunte. Se lo decimos claro.", "Demandez. On vous répond franchement."),
				tx("Message us", "Schreiben Sie uns", "Bize yazın", "Escríbanos", "Écrivez-nous"),
				"contact")),
		sPage("contact", "contact",
			tx("Talk to us", "Sprechen Sie uns an", "Bize ulaşın", "Hable con nosotros", "Parlez-nous"),
			tx("Question? Problem? Write to us. Contact form or e-mail. Name your device and your account e-mail and we get straight to the point.",
				"Frage? Problem? Schreiben Sie uns. Kontaktformular oder E-Mail. Gerät und E-Mail des Kundenkontos nennen – dann kommen wir direkt zur Sache.",
				"Soru mu? Sorun mu? Bize yazın. İletişim formu ya da e-posta. Cihazınızı ve hesap e-postanızı belirtin; doğrudan konuya girelim.",
				"¿Duda? ¿Problema? Escríbanos. Formulario de contacto o correo. Diga su dispositivo y el correo de su cuenta y vamos al grano.",
				"Une question ? Un problème ? Écrivez-nous. Formulaire de contact ou e-mail. Précisez votre appareil et l'e-mail du compte, et nous allons droit au but."),
			sContact(
				tx("Say it. We read it.", "Sagen Sie es. Wir lesen es.", "Yazın. Okuyoruz.", "Dígalo. Lo leemos.", "Dites-le. Nous lisons."),
				tx("One form. Your question. Your device. Your account e-mail. Send.",
					"Ein Formular. Ihre Frage. Ihr Gerät. Die E-Mail Ihres Kundenkontos. Senden.",
					"Tek form. Sorunuz. Cihazınız. Hesap e-postanız. Gönderin.",
					"Un formulario. Su pregunta. Su dispositivo. El correo de su cuenta. Enviar.",
					"Un formulaire. Votre question. Votre appareil. L'e-mail de votre compte. Envoyez.")),
			sFAQ(
				tx("Fast answers first", "Erst die schnellen Antworten", "Önce hızlı yanıtlar", "Primero, lo rápido", "D'abord, les réponses rapides"),
				sItem(tx("Where's my access?", "Wo ist mein Zugang?", "Erişimim nerede?", "¿Dónde está mi acceso?", "Où sont mes accès ?"),
					tx("In your account. With your subscription. Not there? The payment isn't confirmed yet.",
						"Im Kundenkonto. Bei Ihrem Abo. Nicht da? Dann ist die Zahlung noch nicht bestätigt.",
						"Hesabınızda. Aboneliğinizin yanında. Yok mu? Ödeme henüz onaylanmamıştır.",
						"En su cuenta. Con su suscripción. ¿No está? El pago aún no se ha confirmado.",
						"Dans votre compte. Avec votre abonnement. Rien ? Le paiement n'est pas encore confirmé.")),
				sItem(tx("What do I send you?", "Was schicke ich Ihnen?", "Size ne göndermeliyim?", "¿Qué les envío?", "Je vous envoie quoi ?"),
					tx("Device. What you did. What you saw. Short is fine.",
						"Gerät. Was Sie getan haben. Was Sie gesehen haben. Kurz reicht.",
						"Cihaz. Ne yaptınız. Ne gördünüz. Kısa olması yeterli.",
						"Dispositivo. Qué hizo. Qué vio. Con poco basta.",
						"L'appareil. Ce que vous avez fait. Ce que vous avez vu. Court, ça suffit.")))),
	}
}

// minimalSamples: text first; calm, explanatory full sentences without a
// marketing tone.
func minimalSamples() []samplePage {
	return []samplePage{
		sPage("", "home", nil,
			tx("An internet television subscription with live channels and a library of films and series. This page explains what it includes and how it works.",
				"Ein Internet-Fernsehabonnement mit Live-Sendern und einer Bibliothek aus Filmen und Serien. Diese Seite erklärt, was es umfasst und wie es funktioniert.",
				"Canlı kanalları ve film ile dizi arşivi bulunan bir internet televizyonu aboneliği. Bu sayfa neleri kapsadığını ve nasıl çalıştığını açıklar.",
				"Una suscripción de televisión por internet con canales en directo y una videoteca de películas y series. Esta página explica qué incluye y cómo funciona.",
				"Un abonnement de télévision par internet, avec des chaînes en direct et une vidéothèque de films et de séries. Cette page explique son contenu et son usage."),
			sHero(
				tx("Television over the internet, explained", "Fernsehen über das Internet, erklärt", "İnternet üzerinden televizyon, açıklamasıyla", "La televisión por internet, explicada", "La télévision par internet, expliquée"),
				tx("This is a subscription for live television channels and a library of films and series. You watch it in an app on devices you already own. The sections below describe how it works.",
					"Dies ist ein Abonnement für Live-Fernsehsender und eine Bibliothek aus Filmen und Serien. Sie sehen es in einer App auf Geräten, die Sie bereits besitzen. Die folgenden Abschnitte beschreiben, wie es funktioniert.",
					"Bu, canlı televizyon kanalları ile film ve dizi arşivi için bir aboneliktir. Zaten sahip olduğunuz cihazlarda bir uygulama üzerinden izlersiniz. Aşağıdaki bölümler nasıl çalıştığını anlatır.",
					"Esta es una suscripción a canales de televisión en directo y a una videoteca de películas y series. Se ve en una aplicación, en dispositivos que usted ya tiene. Las secciones siguientes describen su funcionamiento.",
					"Il s'agit d'un abonnement à des chaînes de télévision en direct et à une vidéothèque de films et de séries. Vous le regardez dans une application, sur des appareils que vous possédez déjà. Les sections ci-dessous en décrivent le fonctionnement."),
				tx("Read the plans", "Tarife lesen", "Paketleri okuyun", "Leer los planes", "Lire les formules"),
				"pricing",
				tx("Television", "Fernsehen", "Televizyon", "Televisión", "Télévision"),
				tx("Library", "Bibliothek", "Arşiv", "Catálogo", "Catalogue"),
				tx("Fixed term", "Feste Laufzeit", "Sabit süre", "Plazo fijo", "Durée fixe")),
			sHow(
				tx("From order to first programme", "Von der Bestellung zur ersten Sendung", "Siparişten ilk programa", "Del pedido al primer programa", "De la commande au premier programme"),
				sItem(tx("You choose a plan.", "Sie wählen einen Tarif.", "Bir paket seçersiniz.", "Usted elige un plan.", "Vous choisissez une formule."),
					tx("A plan is defined by two things: the length of its term and the number of devices that may be connected at the same time.",
						"Ein Tarif wird durch zwei Dinge bestimmt: die Länge seiner Laufzeit und die Zahl der Geräte, die gleichzeitig verbunden sein dürfen.",
						"Bir paketi iki şey belirler: süresinin uzunluğu ve aynı anda bağlanabilecek cihaz sayısı.",
						"Un plan se define por dos cosas: la duración de su plazo y el número de dispositivos que pueden estar conectados al mismo tiempo.",
						"Une formule se définit par deux éléments : la longueur de sa durée et le nombre d'appareils pouvant être connectés au même moment.")),
				sItem(tx("You place the order and pay.", "Sie bestellen und bezahlen.", "Siparişi verir ve ödersiniz.", "Usted hace el pedido y paga.", "Vous passez commande et payez."),
					tx("The order creates a customer account. Payment is made with one of the methods that this shop lists at checkout.",
						"Mit der Bestellung entsteht ein Kundenkonto. Bezahlt wird mit einer der Zahlungsarten, die dieser Shop an der Kasse aufführt.",
						"Siparişle birlikte bir müşteri hesabı oluşur. Ödeme, bu mağazanın ödeme adımında listelediği yöntemlerden biriyle yapılır.",
						"Con el pedido se crea una cuenta de cliente. El pago se realiza con uno de los métodos que esta tienda indica en la caja.",
						"La commande crée un compte client. Le paiement s'effectue avec l'un des moyens que cette boutique indique à la caisse.")),
				sItem(tx("You receive your access data.", "Sie erhalten Ihre Zugangsdaten.", "Erişim bilgilerinizi alırsınız.", "Usted recibe sus datos de acceso.", "Vous recevez vos identifiants."),
					tx("When the payment has been confirmed, the access data are displayed in the account. You enter them in the app, and the subscription is in use.",
						"Wenn die Zahlung bestätigt wurde, werden die Zugangsdaten im Kundenkonto angezeigt. Sie tragen sie in der App ein, und das Abonnement ist in Gebrauch.",
						"Ödeme onaylandığında erişim bilgileri hesapta görüntülenir. Bunları uygulamaya girersiniz ve abonelik kullanıma hazır olur.",
						"Cuando el pago ha sido confirmado, los datos de acceso se muestran en la cuenta. Usted los introduce en la aplicación y la suscripción queda en uso.",
						"Lorsque le paiement a été confirmé, les identifiants s'affichent dans le compte. Vous les saisissez dans l'application, et l'abonnement est en service."))),
			sPricing(
				tx("The plans", "Die Tarife", "Paketler", "Los planes", "Les formules"),
				tx("The plans differ in term and in the number of simultaneous connections. Each plan is shown with the price of its whole term.",
					"Die Tarife unterscheiden sich in der Laufzeit und in der Zahl gleichzeitiger Verbindungen. Jeder Tarif wird mit dem Preis für seine gesamte Laufzeit gezeigt.",
					"Paketler, süre ve eşzamanlı bağlantı sayısı bakımından farklılık gösterir. Her paket, tüm süresinin fiyatıyla birlikte gösterilir.",
					"Los planes se distinguen por el plazo y por el número de conexiones simultáneas. Cada plan se muestra con el precio de todo su plazo.",
					"Les formules se distinguent par leur durée et par le nombre de connexions simultanées. Chaque formule est présentée avec le prix de toute sa durée."),
				3, false),
			sFeatures(
				tx("What the subscription consists of", "Woraus das Abonnement besteht", "Abonelik nelerden oluşur?", "En qué consiste la suscripción", "De quoi se compose l'abonnement"),
				sPoint("tv",
					tx("Live television channels", "Live-Fernsehsender", "Canlı televizyon kanalları", "Canales de televisión en directo", "Chaînes de télévision en direct"),
					tx("Television channels are transmitted over your internet connection and shown in the app as they are broadcast.",
						"Fernsehsender werden über Ihre Internetverbindung übertragen und in der App so gezeigt, wie sie ausgestrahlt werden.",
						"Televizyon kanalları internet bağlantınız üzerinden iletilir ve uygulamada yayınlandıkları anda gösterilir.",
						"Los canales de televisión se transmiten por su conexión a internet y se muestran en la aplicación tal como se emiten.",
						"Les chaînes de télévision sont transmises par votre connexion internet et affichées dans l'application au moment de leur diffusion.")),
				sPoint("film",
					tx("A library of films and series", "Eine Bibliothek aus Filmen und Serien", "Film ve dizi arşivi", "Una videoteca de películas y series", "Une vidéothèque de films et de séries"),
					tx("In addition to the live channels there is a library. Its titles can be started, paused and continued at any time.",
						"Zusätzlich zu den Live-Sendern gibt es eine Bibliothek. Ihre Titel lassen sich jederzeit starten, anhalten und fortsetzen.",
						"Canlı kanallara ek olarak bir arşiv bulunur. Buradaki yapımlar istenildiği zaman başlatılabilir, duraklatılabilir ve sürdürülebilir.",
						"Además de los canales en directo hay una videoteca. Sus títulos pueden iniciarse, pausarse y continuarse en cualquier momento.",
						"En plus des chaînes en direct, il existe une vidéothèque. Ses titres peuvent être lancés, mis en pause et repris à tout moment.")),
				sPoint("calendar",
					tx("A term with a clear end", "Eine Laufzeit mit klarem Ende", "Sonu belli bir süre", "Un plazo con un final claro", "Une durée à l'échéance claire"),
					tx("A subscription runs for the term you paid for and then stops. It is not extended unless you extend it yourself.",
						"Ein Abonnement läuft über die bezahlte Laufzeit und endet dann. Es wird nicht verlängert, es sei denn, Sie verlängern es selbst.",
						"Abonelik, ödediğiniz süre boyunca devam eder ve sonra durur. Siz uzatmadıkça uzatılmaz.",
						"Una suscripción dura el plazo que usted ha pagado y después se detiene. No se prorroga a menos que usted mismo la prorrogue.",
						"Un abonnement court sur la durée que vous avez payée, puis s'arrête. Il n'est pas prolongé, sauf si vous le prolongez vous-même.")),
				sPoint("devices",
					tx("Simultaneous connections", "Gleichzeitige Verbindungen", "Eşzamanlı bağlantılar", "Conexiones simultáneas", "Connexions simultanées"),
					tx("Each plan permits a fixed number of devices to be connected at once. The number is stated with every plan.",
						"Jeder Tarif erlaubt eine feste Zahl gleichzeitig verbundener Geräte. Die Zahl ist bei jedem Tarif angegeben.",
						"Her paket, aynı anda bağlı olabilecek sabit sayıda cihaza izin verir. Bu sayı her pakette belirtilir.",
						"Cada plan permite un número fijo de dispositivos conectados a la vez. Ese número se indica en cada plan.",
						"Chaque formule autorise un nombre fixe d'appareils connectés à la fois. Ce nombre est précisé pour chaque formule."))),
			sFAQ(
				tx("Common questions", "Häufige Fragen", "Sık sorulan sorular", "Preguntas habituales", "Questions courantes"),
				sItem(tx("What exactly am I buying?", "Was genau kaufe ich?", "Tam olarak ne satın alıyorum?", "¿Qué estoy comprando exactamente?", "Qu'est-ce que j'achète exactement ?"),
					tx("You are buying access, for a fixed term, to live television channels and to a library of films and series. No device is included.",
						"Sie kaufen für eine feste Laufzeit den Zugang zu Live-Fernsehsendern und zu einer Bibliothek aus Filmen und Serien. Ein Gerät ist nicht enthalten.",
						"Belirli bir süre için canlı televizyon kanallarına ve bir film ve dizi arşivine erişim satın alırsınız. Herhangi bir cihaz dahil değildir.",
						"Usted compra, por un plazo fijo, el acceso a canales de televisión en directo y a una videoteca de películas y series. No se incluye ningún dispositivo.",
						"Vous achetez, pour une durée fixe, l'accès à des chaînes de télévision en direct et à une vidéothèque de films et de séries. Aucun appareil n'est inclus.")),
				sItem(tx("Will I be charged again when the term is over?", "Wird nach Ablauf der Laufzeit erneut abgebucht?", "Süre dolduğunda yeniden ücret alınır mı?", "¿Se me volverá a cobrar cuando termine el plazo?", "Serai-je de nouveau débité à la fin de la durée ?"),
					tx("You will not. The subscription does not renew itself, and no further payment is taken. A renewal happens only when you order it in your account.",
						"Nein. Das Abonnement verlängert sich nicht selbst, und es wird keine weitere Zahlung eingezogen. Eine Verlängerung findet nur statt, wenn Sie sie im Kundenkonto bestellen.",
						"Hayır, alınmaz. Abonelik kendiliğinden yenilenmez ve başka bir ödeme tahsil edilmez. Yenileme yalnızca siz hesabınızdan sipariş ettiğinizde gerçekleşir.",
						"No. La suscripción no se renueva por sí misma y no se efectúa ningún otro cobro. La renovación solo tiene lugar cuando usted la solicita en su cuenta.",
						"Non. L'abonnement ne se renouvelle pas de lui-même et aucun autre paiement n'est prélevé. Un renouvellement n'a lieu que si vous le commandez dans votre compte.")),
				sItem(tx("Is a particular app required?", "Ist eine bestimmte App erforderlich?", "Belirli bir uygulama gerekli mi?", "¿Se requiere una aplicación concreta?", "Une application particulière est-elle requise ?"),
					tx("The subscription is watched in an app on the device, or in the web player on a computer. The devices page lists what is supported.",
						"Das Abonnement wird in einer App auf dem Gerät gesehen oder am Computer im Web-Player. Die Geräteseite führt auf, was unterstützt wird.",
						"Abonelik, cihazdaki bir uygulamada veya bilgisayarda web oynatıcıda izlenir. Cihazlar sayfası nelerin desteklendiğini listeler.",
						"La suscripción se ve en una aplicación en el dispositivo o, en un ordenador, en el reproductor web. La página de dispositivos detalla lo que es compatible.",
						"L'abonnement se regarde dans une application sur l'appareil ou, sur ordinateur, dans le lecteur web. La page des appareils précise ce qui est pris en charge."))),
			sDevices(
				tx("Devices it can be watched on", "Geräte, auf denen es gesehen werden kann", "İzlenebildiği cihazlar", "Dispositivos en los que se puede ver", "Appareils sur lesquels le regarder"),
				tx("A Smart TV runs the app directly.", "Ein Smart-TV führt die App direkt aus.", "Akıllı TV, uygulamayı doğrudan çalıştırır.", "Un Smart TV ejecuta la aplicación directamente.", "Une Smart TV exécute directement l'application."),
				tx("Android phones and tablets use the app.", "Android-Smartphones und -Tablets verwenden die App.", "Android telefonlar ve tabletler uygulamayı kullanır.", "Los teléfonos y tabletas Android utilizan la aplicación.", "Les téléphones et tablettes Android utilisent l'application."),
				tx("The app is also available for iPhone and iPad.", "Die App gibt es auch für iPhone und iPad.", "Uygulama iPhone ve iPad için de mevcuttur.", "La aplicación también está disponible para iPhone y iPad.", "L'application existe également pour iPhone et iPad."),
				tx("A streaming stick adds the app to an ordinary television.", "Ein Streaming-Stick bringt die App auf einen gewöhnlichen Fernseher.", "Bir TV çubuğu, uygulamayı sıradan bir televizyona ekler.", "Un stick de streaming añade la aplicación a un televisor corriente.", "Une clé de streaming ajoute l'application à un téléviseur ordinaire."),
				tx("A computer needs only a browser, because there is a web player.", "Ein Computer braucht nur einen Browser, denn es gibt einen Web-Player.", "Bir web oynatıcı bulunduğu için bilgisayarda yalnızca tarayıcı gerekir.", "Un ordenador solo necesita un navegador, porque existe un reproductor web.", "Un ordinateur n'a besoin que d'un navigateur, puisqu'il existe un lecteur web."),
				tx("A MAG box is connected by entering a portal address.", "Eine MAG-Box wird durch Eingabe einer Portal-Adresse verbunden.", "MAG kutusu, bir portal adresi girilerek bağlanır.", "Una caja MAG se conecta introduciendo una dirección de portal.", "Un boîtier MAG se connecte en saisissant une adresse de portail.")),
			sPayment(
				tx("Payment", "Zahlung", "Ödeme", "Pago", "Paiement"),
				tx("The payment methods accepted by this shop are listed at checkout. Each payment covers one term; there is no standing authorisation for later payments.",
					"Die von diesem Shop akzeptierten Zahlungsarten sind an der Kasse aufgeführt. Jede Zahlung deckt eine Laufzeit; eine Dauerermächtigung für spätere Zahlungen gibt es nicht.",
					"Bu mağazanın kabul ettiği ödeme yöntemleri ödeme adımında listelenir. Her ödeme tek bir süreyi kapsar; sonraki ödemeler için sürekli bir yetki verilmez.",
					"Los métodos de pago que acepta esta tienda figuran en la caja. Cada pago cubre un plazo; no existe una autorización permanente para pagos posteriores.",
					"Les moyens de paiement acceptés par cette boutique sont indiqués à la caisse. Chaque paiement couvre une durée ; il n'existe aucune autorisation permanente pour des paiements ultérieurs.")),
			sStats(),
			sLogos(tx("A selection from the channel list", "Eine Auswahl aus der Senderliste", "Kanal listesinden bir seçki", "Una selección de la lista de canales", "Une sélection de la liste des chaînes")),
			sCTA(
				tx("The next step is the list of plans", "Der nächste Schritt ist die Tarifübersicht", "Sonraki adım paket listesidir", "El siguiente paso es la lista de planes", "L'étape suivante est la liste des formules"),
				tx("There you can compare terms and connections at your own pace.",
					"Dort können Sie Laufzeiten und Verbindungen in Ruhe vergleichen.",
					"Orada süreleri ve bağlantı sayılarını acele etmeden karşılaştırabilirsiniz.",
					"Allí puede comparar plazos y conexiones con tranquilidad.",
					"Vous pourrez y comparer durées et connexions à votre rythme."),
				tx("Go to the plans", "Zur Tarifübersicht", "Paket listesine gidin", "Ir a la lista de planes", "Aller aux formules"),
				"pricing")),
		sPage("pricing", "pricing",
			tx("Plans, terms and prices", "Tarife, Laufzeiten und Preise", "Paketler, süreler ve fiyatlar", "Planes, plazos y precios", "Formules, durées et prix"),
			tx("An overview of the available plans with their terms, simultaneous connections and prices, and an explanation of payment and renewal.",
				"Eine Übersicht der verfügbaren Tarife mit Laufzeiten, gleichzeitigen Verbindungen und Preisen sowie eine Erläuterung zu Zahlung und Verlängerung.",
				"Mevcut paketlerin süreleri, eşzamanlı bağlantı sayıları ve fiyatlarıyla birlikte genel görünümü; ayrıca ödeme ve yenilemeye ilişkin açıklama.",
				"Un resumen de los planes disponibles, con sus plazos, conexiones simultáneas y precios, y una explicación del pago y de la renovación.",
				"Une vue d'ensemble des formules disponibles, avec leurs durées, connexions simultanées et prix, ainsi qu'une explication du paiement et du renouvellement."),
			sPricing(
				tx("Overview of the plans", "Übersicht der Tarife", "Paketlere genel bakış", "Resumen de los planes", "Vue d'ensemble des formules"),
				tx("The comparison below lists every plan with its term and its number of connections. The content you can watch is the same in all of them.",
					"Der folgende Vergleich führt jeden Tarif mit Laufzeit und Zahl der Verbindungen auf. Die Inhalte, die Sie sehen können, sind in allen dieselben.",
					"Aşağıdaki karşılaştırma, her paketi süresi ve bağlantı sayısıyla listeler. İzleyebileceğiniz içerik hepsinde aynıdır.",
					"La comparación siguiente recoge cada plan con su plazo y su número de conexiones. El contenido que puede ver es el mismo en todos ellos.",
					"La comparaison ci-dessous présente chaque formule avec sa durée et son nombre de connexions. Le contenu accessible est le même dans toutes."),
				0, true),
			sPayment(
				tx("How payment works", "Wie die Zahlung abläuft", "Ödeme nasıl işler?", "Cómo funciona el pago", "Comment se déroule le paiement"),
				tx("At checkout you select one of the listed payment methods and follow its instructions. The access data are released when the payment has been confirmed, which can take a short while with some methods.",
					"An der Kasse wählen Sie eine der aufgeführten Zahlungsarten und folgen deren Hinweisen. Die Zugangsdaten werden freigegeben, wenn die Zahlung bestätigt wurde; bei manchen Zahlungsarten kann das eine kurze Weile dauern.",
					"Ödeme adımında listelenen yöntemlerden birini seçer ve yönergelerini izlersiniz. Erişim bilgileri ödeme onaylandığında açılır; bazı yöntemlerde bu kısa bir süre alabilir.",
					"En la caja usted selecciona uno de los métodos de pago indicados y sigue sus instrucciones. Los datos de acceso se liberan cuando el pago ha sido confirmado, lo que con algunos métodos puede tardar un poco.",
					"À la caisse, vous sélectionnez l'un des moyens de paiement indiqués et suivez ses instructions. Les identifiants sont délivrés lorsque le paiement a été confirmé, ce qui peut prendre un moment avec certains moyens.")),
			sFAQ(
				tx("Questions about payment and terms", "Fragen zu Zahlung und Laufzeit", "Ödeme ve süreye ilişkin sorular", "Preguntas sobre el pago y los plazos", "Questions sur le paiement et les durées"),
				sItem(tx("Which ways of paying are available?", "Welche Zahlungswege stehen zur Verfügung?", "Hangi ödeme yolları mevcut?", "¿Qué formas de pago están disponibles?", "Quels modes de paiement sont disponibles ?"),
					tx("That is decided by this shop, and the current list is shown at checkout before you commit to anything.",
						"Das legt dieser Shop fest; die aktuelle Liste wird an der Kasse gezeigt, bevor Sie sich zu etwas verpflichten.",
						"Bunu bu mağaza belirler; güncel liste, siz herhangi bir taahhütte bulunmadan önce ödeme adımında gösterilir.",
						"Eso lo decide esta tienda, y la lista vigente se muestra en la caja antes de que usted se comprometa a nada.",
						"Cela relève de cette boutique ; la liste en vigueur est affichée à la caisse avant tout engagement de votre part.")),
				sItem(tx("How is a subscription renewed?", "Wie wird ein Abonnement verlängert?", "Bir abonelik nasıl yenilenir?", "¿Cómo se renueva una suscripción?", "Comment un abonnement est-il renouvelé ?"),
					tx("You renew it yourself in your customer account, by ordering a further term and paying for it. Without that step the subscription ends on the stated date.",
						"Sie verlängern es selbst in Ihrem Kundenkonto, indem Sie eine weitere Laufzeit bestellen und bezahlen. Ohne diesen Schritt endet das Abonnement zum genannten Datum.",
						"Müşteri hesabınızdan yeni bir süre sipariş edip ödeyerek kendiniz yenilersiniz. Bu adım atılmazsa abonelik belirtilen tarihte sona erer.",
						"Usted mismo la renueva en su cuenta de cliente, solicitando un nuevo plazo y pagándolo. Sin ese paso, la suscripción termina en la fecha indicada.",
						"Vous le renouvelez vous-même dans votre compte client, en commandant une nouvelle durée et en la réglant. Sans cette démarche, l'abonnement prend fin à la date indiquée.")),
				sItem(tx("Is it possible to change to another plan?", "Ist ein Wechsel in einen anderen Tarif möglich?", "Başka bir pakete geçmek mümkün mü?", "¿Es posible cambiar a otro plan?", "Est-il possible de changer de formule ?"),
					tx("A different plan can be chosen at each renewal. If you would like to change during a term, please contact support, who will explain the options.",
						"Bei jeder Verlängerung kann ein anderer Tarif gewählt werden. Wenn Sie während einer Laufzeit wechseln möchten, wenden Sie sich bitte an den Support, der Ihnen die Möglichkeiten erläutert.",
						"Her yenilemede farklı bir paket seçilebilir. Süre içinde değişiklik yapmak isterseniz lütfen destek ekibiyle iletişime geçin; seçenekleri size açıklayacaklardır.",
						"En cada renovación puede elegirse un plan distinto. Si desea cambiar durante un plazo, póngase en contacto con soporte, que le explicará las opciones.",
						"Une autre formule peut être choisie à chaque renouvellement. Si vous souhaitez changer en cours de durée, veuillez contacter l'assistance, qui vous exposera les possibilités.")))),
		sPage("faq", "faq",
			tx("Frequently asked questions", "Häufig gestellte Fragen", "Sıkça sorulan sorular", "Preguntas frecuentes", "Foire aux questions"),
			tx("Answers to six questions that are asked before ordering: requirements, devices, simultaneous connections, time until access, renewal and support.",
				"Antworten auf sechs Fragen, die vor einer Bestellung gestellt werden: Voraussetzungen, Geräte, gleichzeitige Verbindungen, Zeit bis zum Zugang, Verlängerung und Support.",
				"Sipariş öncesinde sorulan altı soruya yanıtlar: gereksinimler, cihazlar, eşzamanlı bağlantılar, erişime kadar geçen süre, yenileme ve destek.",
				"Respuestas a seis preguntas que se plantean antes de pedir: requisitos, dispositivos, conexiones simultáneas, tiempo hasta el acceso, renovación y soporte.",
				"Les réponses à six questions posées avant de commander : prérequis, appareils, connexions simultanées, délai d'accès, renouvellement et assistance."),
			sFAQ(
				tx("Questions and their answers", "Fragen und ihre Antworten", "Sorular ve yanıtları", "Preguntas y sus respuestas", "Les questions et leurs réponses"),
				sItem(tx("What is required to use the subscription?", "Was ist für die Nutzung des Abonnements erforderlich?", "Aboneliği kullanmak için neler gerekir?", "¿Qué se requiere para usar la suscripción?", "Que faut-il pour utiliser l'abonnement ?"),
					tx("You need an internet connection and one of the supported devices. Everything else, including the access data, is provided through your customer account.",
						"Sie benötigen eine Internetverbindung und eines der unterstützten Geräte. Alles Weitere, auch die Zugangsdaten, erhalten Sie über Ihr Kundenkonto.",
						"Bir internet bağlantısına ve desteklenen cihazlardan birine ihtiyacınız vardır. Erişim bilgileri dahil geri kalan her şey müşteri hesabınız üzerinden sağlanır.",
						"Necesita una conexión a internet y uno de los dispositivos compatibles. Todo lo demás, incluidos los datos de acceso, se facilita a través de su cuenta de cliente.",
						"Il vous faut une connexion internet et l'un des appareils pris en charge. Tout le reste, y compris les identifiants, est fourni par l'intermédiaire de votre compte client.")),
				sItem(tx("On which devices does it work?", "Auf welchen Geräten funktioniert es?", "Hangi cihazlarda çalışır?", "¿En qué dispositivos funciona?", "Sur quels appareils fonctionne-t-il ?"),
					tx("It works on Smart TVs, on Android phones and tablets, on iPhone and iPad, on streaming sticks, on MAG boxes, and on computers by way of a web player in the browser.",
						"Es funktioniert auf Smart-TVs, auf Android-Smartphones und -Tablets, auf iPhone und iPad, auf Streaming-Sticks, auf MAG-Boxen sowie am Computer über einen Web-Player im Browser.",
						"Akıllı TV'lerde, Android telefon ve tabletlerde, iPhone ve iPad'de, TV çubuklarında, MAG kutularında ve tarayıcıdaki web oynatıcı aracılığıyla bilgisayarlarda çalışır.",
						"Funciona en Smart TV, en teléfonos y tabletas Android, en iPhone y iPad, en sticks de streaming, en cajas MAG y en ordenadores mediante un reproductor web en el navegador.",
						"Il fonctionne sur les Smart TV, sur les téléphones et tablettes Android, sur iPhone et iPad, sur les clés de streaming, sur les boîtiers MAG et sur ordinateur grâce à un lecteur web dans le navigateur.")),
				sItem(tx("How many connections can be used at the same time?", "Wie viele Verbindungen können gleichzeitig genutzt werden?", "Aynı anda kaç bağlantı kullanılabilir?", "¿Cuántas conexiones pueden usarse al mismo tiempo?", "Combien de connexions peuvent être utilisées simultanément ?"),
					tx("The number is fixed by the plan. If the plan allows two connections, two devices can play at the same moment; a third would have to wait until one of them stops.",
						"Die Zahl ist durch den Tarif festgelegt. Erlaubt der Tarif zwei Verbindungen, können zwei Geräte im selben Moment abspielen; ein drittes müsste warten, bis eines davon stoppt.",
						"Bu sayı paketle belirlenir. Paket iki bağlantıya izin veriyorsa iki cihaz aynı anda oynatabilir; üçüncü bir cihaz, biri durana kadar beklemek zorundadır.",
						"El número lo fija el plan. Si el plan permite dos conexiones, dos dispositivos pueden reproducir en el mismo momento; un tercero tendría que esperar a que uno de ellos se detenga.",
						"Ce nombre est fixé par la formule. Si elle autorise deux connexions, deux appareils peuvent lire au même instant ; un troisième devrait attendre que l'un d'eux s'arrête.")),
				sItem(tx("How long does it take until access is available after payment?", "Wie lange dauert es nach der Zahlung, bis der Zugang verfügbar ist?", "Ödemeden sonra erişimin hazır olması ne kadar sürer?", "¿Cuánto tarda en estar disponible el acceso después del pago?", "Combien de temps faut-il pour que l'accès soit disponible après le paiement ?"),
					tx("The access data are shown in your account as soon as the payment is confirmed. How long the confirmation itself takes depends on the payment method.",
						"Die Zugangsdaten werden in Ihrem Kundenkonto angezeigt, sobald die Zahlung bestätigt ist. Wie lange die Bestätigung selbst dauert, hängt von der Zahlungsart ab.",
						"Erişim bilgileri, ödeme onaylanır onaylanmaz hesabınızda gösterilir. Onayın kendisinin ne kadar süreceği ödeme yöntemine bağlıdır.",
						"Los datos de acceso se muestran en su cuenta en cuanto el pago queda confirmado. Lo que tarda la propia confirmación depende del método de pago.",
						"Les identifiants s'affichent dans votre compte dès que le paiement est confirmé. La durée de la confirmation elle-même dépend du moyen de paiement.")),
				sItem(tx("What has to be done to renew?", "Was ist für eine Verlängerung zu tun?", "Yenilemek için ne yapılmalı?", "¿Qué hay que hacer para renovar?", "Que faut-il faire pour renouveler ?"),
					tx("Renewal is an order like the first one: you select a term in your account and pay for it. Because nothing renews automatically, doing nothing ends the subscription.",
						"Die Verlängerung ist eine Bestellung wie die erste: Sie wählen im Kundenkonto eine Laufzeit und bezahlen sie. Da sich nichts automatisch verlängert, endet das Abonnement, wenn Sie nichts unternehmen.",
						"Yenileme, ilki gibi bir sipariştir: hesabınızda bir süre seçer ve ödersiniz. Hiçbir şey otomatik yenilenmediğinden, bir şey yapmamak aboneliği sona erdirir.",
						"La renovación es un pedido como el primero: usted selecciona un plazo en su cuenta y lo paga. Como nada se renueva automáticamente, no hacer nada pone fin a la suscripción.",
						"Le renouvellement est une commande comme la première : vous sélectionnez une durée dans votre compte et la réglez. Rien n'étant renouvelé automatiquement, ne rien faire met fin à l'abonnement.")),
				sItem(tx("Where can help be obtained?", "Wo ist Hilfe erhältlich?", "Yardım nereden alınabilir?", "¿Dónde se puede obtener ayuda?", "Où obtenir de l'aide ?"),
					tx("Support is reached through the contact form on this site or by e-mail. A description of the device and of the problem makes a useful first message.",
						"Der Support ist über das Kontaktformular dieser Website oder per E-Mail erreichbar. Eine Beschreibung des Geräts und des Problems ist eine hilfreiche erste Nachricht.",
						"Desteğe bu sitedeki iletişim formu veya e-posta yoluyla ulaşılır. Cihazın ve sorunun tarifi, yararlı bir ilk mesaj olur.",
						"Se accede a soporte mediante el formulario de contacto de este sitio o por correo electrónico. Una descripción del dispositivo y del problema constituye un primer mensaje útil.",
						"L'assistance est joignable par le formulaire de contact de ce site ou par e-mail. Une description de l'appareil et du problème constitue un premier message utile."))),
			sCTA(
				tx("If your question is answered", "Wenn Ihre Frage beantwortet ist", "Sorunuz yanıtlandıysa", "Si su pregunta ha quedado resuelta", "Si votre question a trouvé réponse"),
				tx("The plans are described on their own page, with terms and connections side by side.",
					"Die Tarife sind auf einer eigenen Seite beschrieben, mit Laufzeiten und Verbindungen im direkten Vergleich.",
					"Paketler, süreleri ve bağlantı sayıları yan yana olacak şekilde kendi sayfalarında anlatılır.",
					"Los planes se describen en su propia página, con plazos y conexiones en paralelo.",
					"Les formules sont décrites sur leur propre page, durées et connexions mises en regard."),
				tx("View the overview", "Übersicht ansehen", "Genel bakışı görün", "Ver el resumen", "Voir la vue d'ensemble"),
				"pricing")),
		sPage("devices", "devices",
			tx("Devices and how to set them up", "Geräte und ihre Einrichtung", "Cihazlar ve kurulumları", "Dispositivos y su configuración", "Les appareils et leur installation"),
			tx("A description of the six kinds of device the subscription can be watched on, and of the steps needed to set up each one with your access data.",
				"Eine Beschreibung der sechs Gerätearten, auf denen das Abonnement gesehen werden kann, und der Schritte, mit denen Sie jedes davon mit Ihren Zugangsdaten einrichten.",
				"Aboneliğin izlenebildiği altı cihaz türünün ve her birini erişim bilgilerinizle kurmak için gereken adımların açıklaması.",
				"Una descripción de los seis tipos de dispositivo en los que puede verse la suscripción y de los pasos necesarios para configurar cada uno con sus datos de acceso.",
				"Une description des six types d'appareils sur lesquels l'abonnement peut être regardé, et des étapes nécessaires pour régler chacun avec vos identifiants."),
			sDevices(
				tx("Supported kinds of device", "Unterstützte Gerätearten", "Desteklenen cihaz türleri", "Tipos de dispositivo compatibles", "Types d'appareils pris en charge"),
				tx("On a Smart TV the app is installed on the television itself. After the first start it asks for the access data from your account.",
					"Auf einem Smart-TV wird die App auf dem Fernseher selbst installiert. Nach dem ersten Start fragt sie nach den Zugangsdaten aus Ihrem Kundenkonto.",
					"Akıllı TV'de uygulama doğrudan televizyona yüklenir. İlk açılışta hesabınızdaki erişim bilgilerini ister.",
					"En un Smart TV la aplicación se instala en el propio televisor. Tras el primer inicio solicita los datos de acceso de su cuenta.",
					"Sur une Smart TV, l'application s'installe sur le téléviseur lui-même. Au premier lancement, elle demande les identifiants de votre compte."),
				tx("On Android phones and tablets the app is installed in the usual way. One sign-in with the access data is sufficient.",
					"Auf Android-Smartphones und -Tablets wird die App auf dem üblichen Weg installiert. Eine einmalige Anmeldung mit den Zugangsdaten genügt.",
					"Android telefon ve tabletlerde uygulama alışıldık yoldan yüklenir. Erişim bilgileriyle bir kez oturum açmak yeterlidir.",
					"En teléfonos y tabletas Android la aplicación se instala de la manera habitual. Basta con iniciar sesión una vez con los datos de acceso.",
					"Sur les téléphones et tablettes Android, l'application s'installe de la manière habituelle. Une seule connexion avec les identifiants suffit."),
				tx("iPhone and iPad are supported by an app as well. The access data are the same as on any other device.",
					"iPhone und iPad werden ebenfalls durch eine App unterstützt. Die Zugangsdaten sind dieselben wie auf jedem anderen Gerät.",
					"iPhone ve iPad de bir uygulamayla desteklenir. Erişim bilgileri diğer tüm cihazlardakiyle aynıdır.",
					"iPhone y iPad también cuentan con una aplicación. Los datos de acceso son los mismos que en cualquier otro dispositivo.",
					"L'iPhone et l'iPad sont également pris en charge par une application. Les identifiants sont les mêmes que sur tout autre appareil."),
				tx("A streaming stick is plugged into a television that has no suitable app of its own. The app is then installed on the stick.",
					"Ein Streaming-Stick wird an einen Fernseher angeschlossen, der selbst keine passende App hat. Die App wird dann auf dem Stick installiert.",
					"TV çubuğu, kendi uygun uygulaması bulunmayan bir televizyona takılır. Uygulama bu durumda çubuğa yüklenir.",
					"Un stick de streaming se conecta a un televisor que no dispone de una aplicación adecuada. La aplicación se instala entonces en el stick.",
					"Une clé de streaming se branche sur un téléviseur qui ne dispose pas lui-même d'une application adaptée. L'application s'installe alors sur la clé."),
				tx("On a computer no installation is necessary. The web player opens in the browser and accepts the same access data.",
					"Am Computer ist keine Installation nötig. Der Web-Player öffnet sich im Browser und nimmt dieselben Zugangsdaten an.",
					"Bilgisayarda kurulum gerekmez. Web oynatıcı tarayıcıda açılır ve aynı erişim bilgilerini kabul eder.",
					"En un ordenador no es necesaria ninguna instalación. El reproductor web se abre en el navegador y admite los mismos datos de acceso.",
					"Sur ordinateur, aucune installation n'est nécessaire. Le lecteur web s'ouvre dans le navigateur et accepte les mêmes identifiants."),
				tx("A MAG box does not use the app. Instead, the portal address from your account is entered in the settings of the box.",
					"Eine MAG-Box verwendet die App nicht. Stattdessen wird die Portal-Adresse aus Ihrem Kundenkonto in den Einstellungen der Box eingetragen.",
					"MAG kutusu uygulamayı kullanmaz. Bunun yerine hesabınızdaki portal adresi kutunun ayarlarına girilir.",
					"Una caja MAG no utiliza la aplicación. En su lugar, la dirección del portal de su cuenta se introduce en los ajustes de la caja.",
					"Un boîtier MAG n'utilise pas l'application. À la place, l'adresse du portail figurant dans votre compte est saisie dans les réglages du boîtier.")),
			sHow(
				tx("The set-up, in order", "Die Einrichtung der Reihe nach", "Sırasıyla kurulum", "La configuración, por orden", "L'installation, dans l'ordre"),
				sItem(tx("Look up the access data.", "Zugangsdaten nachschlagen.", "Erişim bilgilerine bakın.", "Consulte los datos de acceso.", "Consultez les identifiants."),
					tx("They are shown in your customer account next to the subscription they belong to.",
						"Sie werden in Ihrem Kundenkonto neben dem Abonnement angezeigt, zu dem sie gehören.",
						"Müşteri hesabınızda, ait oldukları aboneliğin yanında gösterilirler.",
						"Se muestran en su cuenta de cliente junto a la suscripción a la que pertenecen.",
						"Ils sont affichés dans votre compte client, à côté de l'abonnement auquel ils se rapportent.")),
				sItem(tx("Install the app, or open the web player.", "App installieren oder Web-Player öffnen.", "Uygulamayı yükleyin veya web oynatıcıyı açın.", "Instale la aplicación o abra el reproductor web.", "Installez l'application ou ouvrez le lecteur web."),
					tx("Which of the two applies depends on the device, as described in the list above.",
						"Welches von beiden zutrifft, hängt vom Gerät ab, wie in der Liste oben beschrieben.",
						"Hangisinin geçerli olduğu, yukarıdaki listede açıklandığı gibi cihaza bağlıdır.",
						"Cuál de las dos opciones corresponde depende del dispositivo, como se describe en la lista anterior.",
						"Le choix entre les deux dépend de l'appareil, comme décrit dans la liste ci-dessus.")),
				sItem(tx("Enter the access data.", "Zugangsdaten eingeben.", "Erişim bilgilerini girin.", "Introduzca los datos de acceso.", "Saisissez les identifiants."),
					tx("They are entered once per device and are kept until you remove them.",
						"Sie werden einmal pro Gerät eingegeben und bleiben gespeichert, bis Sie sie entfernen.",
						"Her cihaza bir kez girilir ve siz kaldırana kadar saklanır.",
						"Se introducen una vez por dispositivo y se conservan hasta que usted los elimine.",
						"Ils sont saisis une fois par appareil et conservés jusqu'à ce que vous les retiriez.")),
				sItem(tx("Select a channel or a title.", "Sender oder Titel auswählen.", "Bir kanal veya yapım seçin.", "Seleccione un canal o un título.", "Sélectionnez une chaîne ou un titre."),
					tx("Live channels and the library are listed separately in the app.",
						"Live-Sender und Bibliothek sind in der App getrennt aufgeführt.",
						"Canlı kanallar ve arşiv uygulamada ayrı ayrı listelenir.",
						"Los canales en directo y la videoteca aparecen por separado en la aplicación.",
						"Les chaînes en direct et la vidéothèque sont présentées séparément dans l'application."))),
			sCTA(
				tx("If a device is not described here", "Wenn ein Gerät hier nicht beschrieben ist", "Bir cihaz burada anlatılmıyorsa", "Si un dispositivo no se describe aquí", "Si un appareil n'est pas décrit ici"),
				tx("Support can say whether it is suitable. Please mention the kind of device and its age.",
					"Der Support kann sagen, ob es geeignet ist. Bitte nennen Sie die Art des Geräts und sein Alter.",
					"Destek ekibi uygun olup olmadığını söyleyebilir. Lütfen cihazın türünü ve yaşını belirtin.",
					"Soporte puede indicarle si es adecuado. Mencione, por favor, el tipo de dispositivo y su antigüedad.",
					"L'assistance peut dire s'il convient. Veuillez préciser le type d'appareil et son ancienneté."),
				tx("Write to support", "An den Support schreiben", "Desteğe yazın", "Escribir a soporte", "Écrire à l'assistance"),
				"contact")),
		sPage("contact", "contact",
			tx("Contact and support", "Kontakt und Support", "İletişim ve destek", "Contacto y soporte", "Contact et assistance"),
			tx("How to reach support: a contact form and an e-mail address for questions about plans, orders, payment, access data and the set-up of devices.",
				"So erreichen Sie den Support: ein Kontaktformular und eine E-Mail-Adresse für Fragen zu Tarifen, Bestellungen, Zahlung, Zugangsdaten und zur Einrichtung von Geräten.",
				"Desteğe nasıl ulaşılır: paketler, siparişler, ödeme, erişim bilgileri ve cihaz kurulumuna ilişkin sorular için bir iletişim formu ve bir e-posta adresi.",
				"Cómo contactar con soporte: un formulario de contacto y una dirección de correo para dudas sobre planes, pedidos, pago, datos de acceso y configuración de dispositivos.",
				"Comment joindre l'assistance : un formulaire de contact et une adresse e-mail pour les questions sur les formules, commandes, paiements, identifiants et réglages d'appareils."),
			sContact(
				tx("Writing to support", "An den Support schreiben", "Desteğe yazmak", "Escribir a soporte", "Écrire à l'assistance"),
				tx("The form below sends your message to support, and the reply arrives by e-mail. If you already have an account, please give its e-mail address so that your subscription can be found.",
					"Das folgende Formular sendet Ihre Nachricht an den Support; die Antwort kommt per E-Mail. Wenn Sie bereits ein Kundenkonto haben, geben Sie bitte dessen E-Mail-Adresse an, damit Ihr Abonnement gefunden werden kann.",
					"Aşağıdaki form mesajınızı destek ekibine iletir; yanıt e-postayla gelir. Hesabınız varsa aboneliğinizin bulunabilmesi için lütfen hesabın e-posta adresini belirtin.",
					"El formulario siguiente envía su mensaje a soporte, y la respuesta llega por correo electrónico. Si ya tiene una cuenta, indique su dirección de correo para que pueda localizarse su suscripción.",
					"Le formulaire ci-dessous transmet votre message à l'assistance ; la réponse arrive par e-mail. Si vous avez déjà un compte, veuillez indiquer son adresse e-mail afin que votre abonnement puisse être retrouvé.")),
			sFAQ(
				tx("Often asked before writing", "Oft gefragt vor dem Schreiben", "Yazmadan önce sıkça sorulanlar", "Lo que suele preguntarse antes de escribir", "Souvent demandé avant d'écrire"),
				sItem(tx("The access data are not visible in my account. Why?", "Die Zugangsdaten sind in meinem Kundenkonto nicht sichtbar. Warum?", "Erişim bilgileri hesabımda görünmüyor. Neden?", "Los datos de acceso no aparecen en mi cuenta. ¿Por qué?", "Les identifiants ne sont pas visibles dans mon compte. Pourquoi ?"),
					tx("In most cases the payment has not been confirmed yet. Once it has, the data appear without any further step on your part.",
						"In den meisten Fällen ist die Zahlung noch nicht bestätigt. Sobald das geschehen ist, erscheinen die Daten ohne weiteres Zutun Ihrerseits.",
						"Çoğu durumda ödeme henüz onaylanmamıştır. Onaylandığında bilgiler, sizin başka bir şey yapmanıza gerek kalmadan görünür.",
						"En la mayoría de los casos el pago aún no ha sido confirmado. Una vez confirmado, los datos aparecen sin que usted tenga que hacer nada más.",
						"Dans la plupart des cas, le paiement n'a pas encore été confirmé. Une fois que c'est fait, les données apparaissent sans autre démarche de votre part.")),
				sItem(tx("Which details are useful in a message?", "Welche Angaben sind in einer Nachricht hilfreich?", "Bir mesajda hangi ayrıntılar yararlıdır?", "¿Qué detalles son útiles en un mensaje?", "Quelles précisions sont utiles dans un message ?"),
					tx("The kind of device, the point at which the problem occurs, and the wording of any message shown on the screen.",
						"Die Art des Geräts, die Stelle, an der das Problem auftritt, und der Wortlaut einer etwaigen Meldung auf dem Bildschirm.",
						"Cihazın türü, sorunun ortaya çıktığı nokta ve ekranda görünen bir ileti varsa onun tam metni.",
						"El tipo de dispositivo, el punto en que se produce el problema y el texto de cualquier mensaje que aparezca en pantalla.",
						"Le type d'appareil, le moment où le problème survient et le texte exact de tout message affiché à l'écran.")))),
	}
}

// sportsSamples: match day (kick-off, the weekend, game night) without
// naming a sport, a competition or a channel.
func sportsSamples() []samplePage {
	return []samplePage{
		sPage("", "home", nil,
			tx("Live television for match day, plus films and series for the days in between. Get your plan sorted before kick-off and watch on your own screens.",
				"Live-Fernsehen für den Spieltag, dazu Filme und Serien für die Tage dazwischen. Tarif vor dem Anpfiff klären und auf den eigenen Bildschirmen mitfiebern.",
				"Maç günü için canlı televizyon, aradaki günler için film ve diziler. Paketinizi başlama düdüğünden önce ayarlayın, kendi ekranlarınızda izleyin.",
				"Televisión en directo para el día de partido, y películas y series para los días entre medias. Tenga su plan listo antes del pitido inicial.",
				"La télévision en direct pour les jours de match, des films et des séries pour les autres. Réglez votre formule avant le coup d'envoi et suivez sur vos écrans."),
			sHero(
				tx("Be ready before kick-off", "Bereit sein vor dem Anpfiff", "Başlama düdüğünden önce hazır olun", "Todo listo antes del pitido inicial", "Soyez prêt avant le coup d'envoi"),
				tx("Live television for game night, with films and series for the quiet days. Sort your plan now and the weekend can come.",
					"Live-Fernsehen für den Spielabend, dazu Filme und Serien für die ruhigen Tage. Jetzt den Tarif klären – dann kann das Wochenende kommen.",
					"Maç gecesi için canlı televizyon, sakin günler için film ve diziler. Paketinizi şimdi ayarlayın; hafta sonu gelsin.",
					"Televisión en directo para la noche de partido, con películas y series para los días tranquilos. Deje su plan resuelto ahora y que llegue el fin de semana.",
					"La télévision en direct pour les soirs de match, des films et des séries pour les jours calmes. Réglez votre formule maintenant, et que le week-end arrive."),
				tx("Get match-ready", "Startklar machen", "Maça hazırlanın", "Prepararse para el partido", "Se préparer au match"),
				"pricing",
				tx("Live action", "Live dabei", "Canlı heyecan", "Emoción en directo", "L'action en direct"),
				tx("Big screen", "Großer Bildschirm", "Büyük ekran", "Pantalla grande", "Grand écran"),
				tx("Game night", "Spielabend", "Maç gecesi", "Noche de partido", "Soir de match")),
			sStats(),
			sPricing(
				tx("Choose your line-up", "Wählen Sie Ihre Aufstellung", "Kadronuzu seçin", "Elija su alineación", "Choisissez votre composition"),
				tx("One screen for yourself or several for the whole crew: every plan shows its term and how many can watch at once.",
					"Ein Bildschirm für Sie allein oder mehrere für die ganze Runde: Jeder Tarif zeigt seine Laufzeit und wie viele gleichzeitig zusehen können.",
					"Yalnız kendiniz için tek ekran ya da bütün ekip için birkaç ekran: her paket süresini ve aynı anda kaç kişinin izleyebileceğini gösterir.",
					"Una pantalla para usted o varias para toda la peña: cada plan muestra su plazo y cuántos pueden ver a la vez.",
					"Un écran pour vous seul ou plusieurs pour toute la bande : chaque formule indique sa durée et combien peuvent regarder en même temps."),
				3, false),
			sLogos(tx("Channels on the team sheet", "Sender auf dem Spielberichtsbogen", "Maç kadrosundaki kanallar", "Canales en la convocatoria", "Les chaînes sur la feuille de match")),
			sFeatures(
				tx("Built for match day", "Gemacht für den Spieltag", "Maç günü için hazırlandı", "Hecho para el día de partido", "Conçu pour les jours de match"),
				sPoint("trophy",
					tx("Live when it counts", "Live, wenn es zählt", "Önemli anda canlı", "En directo cuando importa", "En direct quand ça compte"),
					tx("Live television channels in the app, so you are in front of the screen when the whistle goes.",
						"Live-Fernsehsender in der App – damit Sie vor dem Bildschirm sitzen, wenn der Pfiff ertönt.",
						"Uygulamada canlı televizyon kanalları; düdük çaldığında ekran başında olun.",
						"Canales de televisión en directo en la aplicación, para estar frente a la pantalla cuando suene el silbato.",
						"Des chaînes de télévision en direct dans l'application, pour être devant l'écran au coup de sifflet.")),
				sPoint("devices",
					tx("Home ground or away", "Heimspiel oder auswärts", "İç sahada da deplasmanda da", "En casa o fuera", "À domicile ou à l'extérieur"),
					tx("The television at home, the phone on the road: the same subscription follows you to both.",
						"Der Fernseher zu Hause, das Smartphone unterwegs: Dasselbe Abonnement begleitet Sie an beide Orte.",
						"Evde televizyon, yolda telefon: aynı abonelik ikisinde de sizinle.",
						"El televisor en casa, el teléfono en la calle: la misma suscripción le sigue a ambos sitios.",
						"Le téléviseur à la maison, le téléphone en déplacement : le même abonnement vous suit aux deux endroits.")),
				sPoint("film",
					tx("Something for the off days", "Etwas für die spielfreien Tage", "Maç olmayan günler için", "Algo para los días sin partido", "De quoi occuper les jours sans match"),
					tx("No game on? The library of films and series fills the gap until the next one.",
						"Kein Spiel heute? Die Bibliothek mit Filmen und Serien überbrückt die Zeit bis zum nächsten.",
						"Bugün maç yok mu? Film ve dizi arşivi bir sonrakine kadar arayı doldurur.",
						"¿Hoy no hay partido? La videoteca de películas y series llena el hueco hasta el siguiente.",
						"Pas de match aujourd'hui ? La vidéothèque de films et de séries comble l'attente jusqu'au prochain.")),
				sPoint("bolt",
					tx("Quick off the bench", "Schnell von der Bank", "Kulübeden hızlı çıkış", "Rápido desde el banquillo", "Vite sorti du banc"),
					tx("When your payment is confirmed, your access data are in your account, in time to warm up.",
						"Ist Ihre Zahlung bestätigt, liegen Ihre Zugangsdaten im Kundenkonto – rechtzeitig zum Aufwärmen.",
						"Ödemeniz onaylandığında erişim bilgileriniz hesabınızdadır; ısınmaya vakit kalır.",
						"Cuando su pago se confirma, sus datos de acceso están en su cuenta, a tiempo para calentar.",
						"Une fois votre paiement confirmé, vos identifiants sont dans votre compte, à temps pour l'échauffement."))),
			sDevices(
				tx("Your stands at home", "Ihre Tribüne zu Hause", "Evdeki tribününüz", "Su grada en casa", "Votre tribune à domicile"),
				tx("Smart TV: the main stand in the living room.", "Smart-TV: die Haupttribüne im Wohnzimmer.", "Akıllı TV: oturma odasındaki ana tribün.", "Smart TV: la tribuna principal del salón.", "Smart TV : la tribune principale du salon."),
				tx("Android phone or tablet: for the score on the move.", "Android-Smartphone oder -Tablet: für den Spielstand unterwegs.", "Android telefon veya tablet: yoldayken skor için.", "Teléfono o tableta Android: para el marcador fuera de casa.", "Téléphone ou tablette Android : pour le score en déplacement."),
				tx("iPhone and iPad: the second half in the garden.", "iPhone und iPad: die zweite Halbzeit im Garten.", "iPhone ve iPad: ikinci yarı bahçede.", "iPhone y iPad: la segunda parte en el jardín.", "iPhone et iPad : la seconde période au jardin."),
				tx("Streaming stick: game night on any television.", "Streaming-Stick: Spielabend an jedem Fernseher.", "TV çubuğu: her televizyonda maç gecesi.", "Stick de streaming: noche de partido en cualquier televisor.", "Clé de streaming : soir de match sur n'importe quel téléviseur."),
				tx("Computer: a second screen, straight from the browser.", "Computer: ein zweiter Bildschirm, direkt aus dem Browser.", "Bilgisayar: doğrudan tarayıcıdan ikinci bir ekran.", "Ordenador: una segunda pantalla, directamente desde el navegador.", "Ordinateur : un deuxième écran, directement depuis le navigateur."),
				tx("MAG box: wired up through the portal and ready.", "MAG-Box: über das Portal verbunden und bereit.", "MAG kutusu: portal üzerinden bağlı ve hazır.", "Caja MAG: conectada por el portal y lista.", "Boîtier MAG : relié par le portail, et prêt.")),
			sHow(
				tx("Warm-up in three steps", "Aufwärmen in drei Schritten", "Üç adımda ısınma", "Calentamiento en tres pasos", "L'échauffement en trois temps"),
				sItem(tx("Name your squad", "Kader festlegen", "Kadronuzu belirleyin", "Defina su plantilla", "Formez votre équipe"),
					tx("How many screens will be watching on game night? Choose the plan with that many connections.",
						"Wie viele Bildschirme schauen am Spielabend zu? Wählen Sie den Tarif mit entsprechend vielen Verbindungen.",
						"Maç gecesi kaç ekran izleyecek? O kadar bağlantısı olan paketi seçin.",
						"¿Cuántas pantallas estarán viendo la noche del partido? Elija el plan con ese número de conexiones.",
						"Combien d'écrans regarderont le soir du match ? Choisissez la formule qui compte autant de connexions.")),
				sItem(tx("Get through the turnstile", "Durchs Drehkreuz", "Turnikeden geçin", "Pase por el torno", "Passez le tourniquet"),
					tx("Order and pay with one of the methods on offer at checkout.",
						"Bestellen und bezahlen Sie mit einer der Zahlungsarten, die an der Kasse zur Wahl stehen.",
						"Sipariş verin ve ödeme adımındaki yöntemlerden biriyle ödeyin.",
						"Haga su pedido y pague con uno de los métodos disponibles en la caja.",
						"Commandez et payez avec l'un des moyens disponibles à la caisse.")),
				sItem(tx("Take your place for kick-off", "Platz nehmen zum Anpfiff", "Başlama düdüğü için yerinizi alın", "Ocupe su sitio para el pitido inicial", "Prenez place pour le coup d'envoi"),
					tx("Pick up your access data in your account, sign in to the app and settle in.",
						"Holen Sie Ihre Zugangsdaten im Kundenkonto ab, melden Sie sich in der App an und machen Sie es sich bequem.",
						"Erişim bilgilerinizi hesabınızdan alın, uygulamada oturum açın ve yerinize kurulun.",
						"Recoja sus datos de acceso en su cuenta, inicie sesión en la aplicación y acomódese.",
						"Récupérez vos identifiants dans votre compte, connectez-vous à l'application et installez-vous."))),
			sFAQ(
				tx("Pre-match questions", "Fragen vor dem Spiel", "Maç öncesi sorular", "Preguntas antes del partido", "Questions d'avant-match"),
				sItem(tx("What is in the subscription?", "Was steckt im Abonnement?", "Abonelikte neler var?", "¿Qué hay en la suscripción?", "Que contient l'abonnement ?"),
					tx("Live television channels and a library of films and series. Which channels are in the list is shown on this site.",
						"Live-Fernsehsender und eine Bibliothek mit Filmen und Serien. Welche Sender auf der Liste stehen, sehen Sie auf dieser Website.",
						"Canlı televizyon kanalları ve bir film ve dizi arşivi. Listede hangi kanalların olduğu bu sitede gösterilir.",
						"Canales de televisión en directo y una videoteca de películas y series. Los canales que figuran en la lista se muestran en este sitio.",
						"Des chaînes de télévision en direct et une vidéothèque de films et de séries. Les chaînes de la liste sont présentées sur ce site.")),
				sItem(tx("Can I get set up shortly before a game?", "Kann ich mich kurz vor einem Spiel noch einrichten?", "Maçtan kısa süre önce kurulum yapabilir miyim?", "¿Puedo dejarlo listo poco antes de un partido?", "Puis-je tout installer juste avant un match ?"),
					tx("Your access data are in your account once the payment is confirmed. Some payment methods need time for that, so do not leave it to the last minute.",
						"Ihre Zugangsdaten stehen im Kundenkonto, sobald die Zahlung bestätigt ist. Manche Zahlungsarten brauchen dafür Zeit – warten Sie also nicht bis zur letzten Minute.",
						"Ödeme onaylandığında erişim bilgileriniz hesabınızda olur. Bazı ödeme yöntemlerinde bu zaman alır; son dakikaya bırakmayın.",
						"Sus datos de acceso están en su cuenta una vez confirmado el pago. Algunos métodos de pago necesitan tiempo para ello, así que no lo deje para el último minuto.",
						"Vos identifiants sont dans votre compte une fois le paiement confirmé. Certains moyens de paiement demandent du temps : n'attendez pas la dernière minute.")),
				sItem(tx("Does it keep running after the season?", "Läuft es nach der Saison einfach weiter?", "Sezon bitince kendiliğinden devam eder mi?", "¿Sigue en marcha después de la temporada?", "Continue-t-il après la saison ?"),
					tx("Only if you want it to. The subscription stops at the end of its term, and you renew it in your account for the next round.",
						"Nur, wenn Sie es möchten. Das Abonnement endet mit der Laufzeit, und für die nächste Runde verlängern Sie es im Kundenkonto.",
						"Yalnızca siz isterseniz. Abonelik süresi dolunca durur; bir sonraki tur için hesabınızdan yenilersiniz.",
						"Solo si usted quiere. La suscripción se detiene al final de su plazo, y la renueva en su cuenta para la siguiente ronda.",
						"Seulement si vous le voulez. L'abonnement s'arrête au terme de sa durée, et vous le renouvelez dans votre compte pour le tour suivant."))),
			sPayment(
				tx("At the ticket window", "Am Kartenschalter", "Bilet gişesinde", "En la ventanilla de entradas", "Au guichet des billets"),
				tx("You see this shop's payment methods at checkout. One payment covers one term, and no further charge follows after the final whistle.",
					"Die Zahlungsarten dieses Shops sehen Sie an der Kasse. Eine Zahlung gilt für eine Laufzeit, und nach dem Abpfiff folgt keine weitere Abbuchung.",
					"Bu mağazanın ödeme yöntemlerini ödeme adımında görürsünüz. Bir ödeme bir süreyi karşılar; son düdükten sonra başka tahsilat olmaz.",
					"Verá los métodos de pago de esta tienda en la caja. Un pago cubre un plazo, y tras el pitido final no llega ningún otro cargo.",
					"Vous voyez les moyens de paiement de cette boutique à la caisse. Un paiement couvre une durée, et aucun autre prélèvement ne suit le coup de sifflet final.")),
			sCTA(
				tx("The weekend is coming", "Das Wochenende kommt", "Hafta sonu geliyor", "Se acerca el fin de semana", "Le week-end approche"),
				tx("Have a run-out first and see how it plays on your screen.",
					"Machen Sie zuerst einen Probelauf und sehen Sie, wie es auf Ihrem Bildschirm läuft.",
					"Önce bir deneme yapın ve ekranınızda nasıl göründüğüne bakın.",
					"Haga primero un ensayo y vea cómo se ve en su pantalla.",
					"Faites d'abord un essai et voyez ce que cela donne sur votre écran."),
				tx("Give it a try", "Ausprobieren", "Bir deneyin", "Probarlo", "Faire un essai"),
				"trial")),
		sPage("pricing", "pricing",
			tx("Plans for match day", "Tarife für den Spieltag", "Maç günü paketleri", "Planes para el día de partido", "Les formules des jours de match"),
			tx("Compare the plans before the weekend: term, connections for everyone watching, and price. Each plan ends at its final whistle and never renews by itself.",
				"Vergleichen Sie die Tarife vor dem Wochenende: Laufzeit, Verbindungen für alle Zuschauer und Preis. Jeder Tarif endet mit seinem Abpfiff und verlängert sich nie von selbst.",
				"Hafta sonundan önce paketleri karşılaştırın: süre, izleyen herkes için bağlantı sayısı ve fiyat. Her paket son düdüğüyle biter, kendiliğinden yenilenmez.",
				"Compare los planes antes del fin de semana: plazo, conexiones para todos los que ven y precio. Cada plan acaba con su pitido final y nunca se renueva solo.",
				"Comparez les formules avant le week-end : durée, connexions pour tous les spectateurs et prix. Chaque formule s'achève à son coup de sifflet final, sans reconduction."),
			sPricing(
				tx("The fixture list of plans", "Der Spielplan der Tarife", "Paketlerin fikstürü", "El calendario de planes", "Le calendrier des formules"),
				tx("Short run or the whole season, one seat or a row of them: the table sets the plans against each other.",
					"Kurzer Einsatz oder die ganze Saison, ein Platz oder eine ganze Reihe: Die Tabelle stellt die Tarife einander gegenüber.",
					"Kısa bir dönem ya da bütün sezon, tek koltuk ya da bir sıra: tablo paketleri karşı karşıya getirir.",
					"Una racha corta o toda la temporada, un asiento o una fila entera: la tabla enfrenta los planes entre sí.",
					"Un court passage ou toute la saison, un siège ou une rangée entière : le tableau met les formules face à face."),
				0, true),
			sPayment(
				tx("Paying before kick-off", "Zahlen vor dem Anpfiff", "Başlama düdüğünden önce ödeme", "Pagar antes del pitido inicial", "Payer avant le coup d'envoi"),
				tx("Pick a payment method at checkout and follow the steps. Allow some time for the confirmation; after it, your access is waiting in your account.",
					"Wählen Sie an der Kasse eine Zahlungsart und folgen Sie den Schritten. Planen Sie etwas Zeit für die Bestätigung ein; danach wartet Ihr Zugang im Kundenkonto.",
					"Ödeme adımında bir yöntem seçin ve adımları izleyin. Onay için biraz zaman ayırın; ardından erişiminiz hesabınızda sizi bekler.",
					"Elija un método de pago en la caja y siga los pasos. Reserve algo de tiempo para la confirmación; después, su acceso le espera en su cuenta.",
					"Choisissez un moyen de paiement à la caisse et suivez les étapes. Prévoyez un peu de temps pour la confirmation ; ensuite, votre accès vous attend dans votre compte.")),
			sFAQ(
				tx("Paying and renewing, in brief", "Zahlen und Verlängern in Kürze", "Kısaca ödeme ve yenileme", "Pagar y renovar, en breve", "Payer et renouveler, en bref"),
				sItem(tx("How do I pay for my plan before the weekend?", "Wie bezahle ich meinen Tarif vor dem Wochenende?", "Paketimi hafta sonundan önce nasıl öderim?", "¿Cómo pago mi plan antes del fin de semana?", "Comment régler ma formule avant le week-end ?"),
					tx("Go to checkout, choose one of the payment methods offered by this shop and complete the steps in good time.",
						"Gehen Sie zur Kasse, wählen Sie eine der Zahlungsarten dieses Shops und schließen Sie die Schritte rechtzeitig ab.",
						"Ödeme adımına gidin, bu mağazanın sunduğu yöntemlerden birini seçin ve adımları vaktinde tamamlayın.",
						"Vaya a la caja, elija uno de los métodos de pago de esta tienda y complete los pasos con tiempo.",
						"Rendez-vous à la caisse, choisissez l'un des moyens de paiement de cette boutique et terminez les étapes à temps.")),
				sItem(tx("How do I renew for the next round?", "Wie verlängere ich für die nächste Runde?", "Bir sonraki tur için nasıl yenilerim?", "¿Cómo renuevo para la siguiente ronda?", "Comment renouveler pour le tour suivant ?"),
					tx("In your account, with a new order. Nothing is extended behind your back; when the term is up, play stops until you renew.",
						"In Ihrem Kundenkonto, mit einer neuen Bestellung. Nichts wird hinter Ihrem Rücken verlängert; ist die Laufzeit um, ruht der Ball, bis Sie verlängern.",
						"Hesabınızdan, yeni bir siparişle. Hiçbir şey sizden habersiz uzatılmaz; süre dolunca siz yenileyene kadar oyun durur.",
						"En su cuenta, con un nuevo pedido. Nada se prorroga a sus espaldas; cuando vence el plazo, el juego se detiene hasta que renueve.",
						"Dans votre compte, par une nouvelle commande. Rien n'est prolongé dans votre dos ; la durée écoulée, le jeu s'arrête jusqu'à votre renouvellement.")),
				sItem(tx("Can I bring on more screens later?", "Kann ich später weitere Bildschirme einwechseln?", "Sonradan oyuna yeni ekranlar alabilir miyim?", "¿Puedo sacar más pantallas al campo más adelante?", "Puis-je faire entrer d'autres écrans plus tard ?"),
					tx("At your next renewal you can choose a plan with more connections. If you need the substitution mid-term, send us a message.",
						"Bei der nächsten Verlängerung können Sie einen Tarif mit mehr Verbindungen wählen. Brauchen Sie den Wechsel mitten in der Laufzeit, schicken Sie uns eine Nachricht.",
						"Bir sonraki yenilemede daha fazla bağlantılı bir paket seçebilirsiniz. Değişikliğe süre ortasında ihtiyaç duyarsanız bize mesaj gönderin.",
						"En su próxima renovación puede elegir un plan con más conexiones. Si necesita el cambio a mitad de plazo, envíenos un mensaje.",
						"Au prochain renouvellement, vous pouvez choisir une formule avec davantage de connexions. S'il vous faut ce changement en cours de durée, envoyez-nous un message.")))),
		sPage("faq", "faq",
			tx("Match-day FAQ", "FAQ zum Spieltag", "Maç günü SSS", "Preguntas del día de partido", "FAQ des jours de match"),
			tx("The briefing before game night: what you need, which screens work, how many can watch at once, how soon access arrives, renewing and getting help.",
				"Die Besprechung vor dem Spielabend: was Sie brauchen, welche Bildschirme gehen, wie viele gleichzeitig zusehen, wann der Zugang da ist, Verlängerung und Hilfe.",
				"Maç gecesi öncesi toplantı: neye ihtiyacınız var, hangi ekranlar çalışır, aynı anda kaç kişi izler, erişim ne zaman gelir, yenileme ve yardım.",
				"La charla previa a la noche de partido: qué necesita, qué pantallas sirven, cuántos ven a la vez, cuándo llega el acceso, renovación y ayuda.",
				"Le briefing d'avant-match : ce qu'il vous faut, les écrans compatibles, combien regardent en même temps, quand l'accès arrive, renouvellement et aide."),
			sFAQ(
				tx("The pre-game briefing", "Die Besprechung vor dem Spiel", "Maç öncesi toplantı", "La charla antes del partido", "La causerie d'avant-match"),
				sItem(tx("What kit do I need?", "Welche Ausrüstung brauche ich?", "Hangi ekipmana ihtiyacım var?", "¿Qué equipación necesito?", "Quel équipement me faut-il ?"),
					tx("A steady internet connection, a screen from the devices list and a plan. That is the whole kit bag.",
						"Eine stabile Internetverbindung, einen Bildschirm aus der Geräteliste und einen Tarif. Mehr gehört nicht in die Tasche.",
						"Sağlam bir internet bağlantısı, cihaz listesinden bir ekran ve bir paket. Çantaya girecekler bu kadar.",
						"Una conexión a internet estable, una pantalla de la lista de dispositivos y un plan. Esa es toda la bolsa.",
						"Une connexion internet stable, un écran de la liste des appareils et une formule. Voilà tout le sac.")),
				sItem(tx("Which screens make the team?", "Welche Bildschirme stehen im Kader?", "Hangi ekranlar kadroda?", "¿Qué pantallas entran en el equipo?", "Quels écrans font partie de l'équipe ?"),
					tx("Smart TVs, Android phones and tablets, iPhone and iPad, streaming sticks, MAG boxes, and any computer through its browser.",
						"Smart-TVs, Android-Smartphones und -Tablets, iPhone und iPad, Streaming-Sticks, MAG-Boxen und jeder Computer über seinen Browser.",
						"Akıllı TV'ler, Android telefon ve tabletler, iPhone ve iPad, TV çubukları, MAG kutuları ve tarayıcısı üzerinden her bilgisayar.",
						"Smart TV, teléfonos y tabletas Android, iPhone y iPad, sticks de streaming, cajas MAG y cualquier ordenador a través de su navegador.",
						"Les Smart TV, les téléphones et tablettes Android, l'iPhone et l'iPad, les clés de streaming, les boîtiers MAG et tout ordinateur par son navigateur.")),
				sItem(tx("How many of us can watch at once?", "Wie viele von uns können gleichzeitig zusehen?", "Aynı anda kaçımız izleyebilir?", "¿Cuántos podemos ver a la vez?", "À combien pouvons-nous regarder en même temps ?"),
					tx("One screen per connection. Count the screens that will be on during the game and choose a plan with that many connections.",
						"Ein Bildschirm pro Verbindung. Zählen Sie die Bildschirme, die während des Spiels laufen, und wählen Sie einen Tarif mit so vielen Verbindungen.",
						"Her bağlantıya bir ekran. Maç sırasında açık olacak ekranları sayın ve o kadar bağlantılı bir paket seçin.",
						"Una pantalla por conexión. Cuente las pantallas que estarán encendidas durante el partido y elija un plan con ese número de conexiones.",
						"Un écran par connexion. Comptez les écrans allumés pendant le match et choisissez une formule avec autant de connexions.")),
				sItem(tx("I pay at half-time. Am I in for the second half?", "Ich zahle in der Halbzeit. Bin ich zur zweiten Hälfte dabei?", "Devre arasında ödersem ikinci yarıya yetişir miyim?", "Pago en el descanso. ¿Llego a la segunda parte?", "Je paie à la mi-temps. Serai-je là pour la seconde période ?"),
					tx("Access appears in your account when the payment is confirmed. With some methods that is quick, with others it is not, so ordering before match day is the safer play.",
						"Der Zugang erscheint im Kundenkonto, wenn die Zahlung bestätigt ist. Bei manchen Zahlungsarten geht das schnell, bei anderen nicht – vor dem Spieltag zu bestellen ist der sicherere Spielzug.",
						"Ödeme onaylandığında erişim hesabınızda görünür. Bazı yöntemlerde bu çabuk olur, bazılarında olmaz; maç gününden önce sipariş vermek daha sağlam bir hamledir.",
						"El acceso aparece en su cuenta cuando se confirma el pago. Con algunos métodos es rápido y con otros no, así que pedir antes del día de partido es la jugada más segura.",
						"L'accès apparaît dans votre compte quand le paiement est confirmé. Avec certains moyens c'est rapide, avec d'autres non : commander avant le jour du match reste le choix le plus sûr.")),
				sItem(tx("How do I sign on for another season?", "Wie hänge ich eine weitere Saison an?", "Bir sezon daha için nasıl imza atarım?", "¿Cómo firmo por otra temporada?", "Comment signer pour une saison de plus ?"),
					tx("Renew in your account before or after the term runs out. There is no automatic extension, so no renewal means no further charge.",
						"Verlängern Sie im Kundenkonto, bevor oder nachdem die Laufzeit endet. Eine automatische Verlängerung gibt es nicht – ohne Verlängerung also auch keine weitere Abbuchung.",
						"Süre dolmadan önce ya da dolduktan sonra hesabınızdan yenileyin. Otomatik uzatma yoktur; yenileme yoksa başka tahsilat da yoktur.",
						"Renueve en su cuenta antes o después de que venza el plazo. No hay prórroga automática, de modo que sin renovación no hay más cargos.",
						"Renouvelez dans votre compte avant ou après l'échéance. Il n'y a pas de prolongation automatique : sans renouvellement, aucun autre prélèvement.")),
				sItem(tx("Who do I call when the picture freezes?", "An wen wende ich mich, wenn das Bild stehen bleibt?", "Görüntü donarsa kime başvururum?", "¿A quién acudo si la imagen se congela?", "Vers qui me tourner si l'image se fige ?"),
					tx("Our support team, through the contact form or by e-mail. Tell us the device and the moment it happened, and we will look at the replay.",
						"An unser Support-Team, über das Kontaktformular oder per E-Mail. Nennen Sie uns das Gerät und den Zeitpunkt – wir sehen uns die Wiederholung an.",
						"Destek ekibimize; iletişim formundan veya e-postayla. Cihazı ve olayın anını bize bildirin, tekrarına biz bakarız.",
						"A nuestro equipo de soporte, mediante el formulario de contacto o por correo. Díganos el dispositivo y el momento en que ocurrió, y revisaremos la repetición.",
						"Vers notre équipe d'assistance, par le formulaire de contact ou par e-mail. Indiquez l'appareil et le moment de l'incident, et nous regarderons le ralenti."))),
			sCTA(
				tx("Briefing over", "Besprechung beendet", "Toplantı bitti", "Fin de la charla", "Fin de la causerie"),
				tx("Time to pick the plan for your next game night.",
					"Zeit, den Tarif für Ihren nächsten Spielabend auszusuchen.",
					"Bir sonraki maç geceniz için paketi seçme zamanı.",
					"Es hora de elegir el plan para su próxima noche de partido.",
					"Il est temps de choisir la formule de votre prochain soir de match."),
				tx("Pick your plan", "Meinen Tarif wählen", "Paketinizi belirleyin", "Elija su plan", "Choisir ma formule"),
				"pricing")),
		sPage("devices", "devices",
			tx("Screens for game night", "Bildschirme für den Spielabend", "Maç gecesi ekranları", "Pantallas para la noche de partido", "Les écrans des soirs de match"),
			tx("From the big screen in the living room to the phone in your pocket: the devices you can follow game night on, and how to get each one ready in time.",
				"Vom großen Bildschirm im Wohnzimmer bis zum Smartphone in der Tasche: auf welchen Geräten Sie den Spielabend verfolgen und wie jedes rechtzeitig startklar wird.",
				"Oturma odasındaki büyük ekrandan cebinizdeki telefona: maç gecesini izleyebileceğiniz cihazlar ve her birini vaktinde hazırlamanın yolu.",
				"De la pantalla grande del salón al teléfono del bolsillo: los dispositivos en los que seguir la noche de partido y cómo tener cada uno listo a tiempo.",
				"Du grand écran du salon au téléphone dans la poche : les appareils pour suivre les soirs de match, et comment préparer chacun à temps."),
			sDevices(
				tx("Pick your position", "Wählen Sie Ihre Position", "Pozisyonunuzu seçin", "Elija su posición", "Choisissez votre poste"),
				tx("The centre spot of game night. Install the app on the Smart TV well before kick-off and sign in with your access data.",
					"Der Mittelpunkt des Spielabends. Installieren Sie die App rechtzeitig vor dem Anpfiff auf dem Smart-TV und melden Sie sich mit Ihren Zugangsdaten an.",
					"Maç gecesinin orta noktası. Uygulamayı başlama düdüğünden epey önce Akıllı TV'ye yükleyin ve erişim bilgilerinizle oturum açın.",
					"El centro del campo en la noche de partido. Instale la aplicación en el Smart TV con margen antes del pitido inicial e inicie sesión con sus datos de acceso.",
					"Le rond central des soirs de match. Installez l'application sur la Smart TV bien avant le coup d'envoi et connectez-vous avec vos identifiants."),
				tx("Stuck on the way home? The app on an Android phone or tablet keeps you in the game wherever there is internet.",
					"Noch auf dem Heimweg? Die App auf Android-Smartphone oder -Tablet hält Sie im Spiel, wo immer es Internet gibt.",
					"Eve dönüş yolunda mı kaldınız? Android telefon veya tabletteki uygulama, internet olan her yerde sizi oyunda tutar.",
					"¿Atrapado de camino a casa? La aplicación en un teléfono o tableta Android le mantiene en el partido allí donde haya internet.",
					"Coincé sur le chemin du retour ? L'application sur un téléphone ou une tablette Android vous garde dans le match partout où il y a internet."),
				tx("The iPhone or iPad makes a handy second screen. Install the app and use the access data you already have.",
					"iPhone oder iPad sind ein praktischer zweiter Bildschirm. Installieren Sie die App und nutzen Sie die Zugangsdaten, die Sie bereits haben.",
					"iPhone veya iPad kullanışlı bir ikinci ekran olur. Uygulamayı yükleyin ve elinizdeki erişim bilgilerini kullanın.",
					"El iPhone o el iPad es una práctica segunda pantalla. Instale la aplicación y use los datos de acceso que ya tiene.",
					"L'iPhone ou l'iPad fait un second écran bien pratique. Installez l'application et utilisez les identifiants que vous avez déjà."),
				tx("Watching at a friend's place? A streaming stick with the app goes into their television and comes home with you afterwards.",
					"Sie schauen bei Freunden? Ein Streaming-Stick mit der App kommt an deren Fernseher und danach wieder mit nach Hause.",
					"Maçı bir arkadaşınızda mı izliyorsunuz? Uygulamalı bir TV çubuğu onların televizyonuna takılır, sonra sizinle eve döner.",
					"¿Lo ve en casa de un amigo? Un stick de streaming con la aplicación se conecta a su televisor y después vuelve a casa con usted.",
					"Vous regardez chez un ami ? Une clé de streaming avec l'application se branche sur son téléviseur et repart ensuite avec vous."),
				tx("A computer is on the bench in seconds: open the web player in the browser and sign in, with nothing to install.",
					"Ein Computer ist in Sekunden einsatzbereit: Web-Player im Browser öffnen und anmelden, ganz ohne Installation.",
					"Bilgisayar saniyeler içinde oyuna hazır: tarayıcıda web oynatıcıyı açın ve oturum açın; kurulum gerekmez.",
					"Un ordenador está listo en segundos: abra el reproductor web en el navegador e inicie sesión, sin instalar nada.",
					"Un ordinateur est prêt en quelques secondes : ouvrez le lecteur web dans le navigateur et connectez-vous, sans rien installer."),
				tx("A MAG box joins through its portal. Enter the portal address from your account in the box's settings ahead of the game.",
					"Eine MAG-Box kommt über ihr Portal ins Spiel. Tragen Sie die Portal-Adresse aus Ihrem Kundenkonto vor dem Spiel in den Einstellungen der Box ein.",
					"MAG kutusu oyuna portalı üzerinden katılır. Hesabınızdaki portal adresini maçtan önce kutunun ayarlarına girin.",
					"Una caja MAG entra en juego a través de su portal. Introduzca la dirección del portal de su cuenta en los ajustes de la caja antes del partido.",
					"Un boîtier MAG entre en jeu par son portail. Saisissez l'adresse du portail de votre compte dans les réglages du boîtier avant le match.")),
			sHow(
				tx("Match preparation", "Spielvorbereitung", "Maç hazırlığı", "Preparación del partido", "La préparation du match"),
				sItem(tx("Collect your access data", "Zugangsdaten abholen", "Erişim bilgilerinizi teslim alın", "Recoja sus datos de acceso", "Retirez vos identifiants"),
					tx("They are in your account once the payment is confirmed.",
						"Sie liegen im Kundenkonto, sobald die Zahlung bestätigt ist.",
						"Ödeme onaylandığında hesabınızda dururlar.",
						"Están en su cuenta una vez confirmado el pago.",
						"Ils sont dans votre compte une fois le paiement confirmé.")),
				sItem(tx("Get the screen ready", "Bildschirm vorbereiten", "Ekranı hazırlayın", "Prepare la pantalla", "Préparez l'écran"),
					tx("Install the app on the device, or open the web player on a computer.",
						"Installieren Sie die App auf dem Gerät oder öffnen Sie am Computer den Web-Player.",
						"Uygulamayı cihaza yükleyin ya da bilgisayarda web oynatıcıyı açın.",
						"Instale la aplicación en el dispositivo o abra el reproductor web en un ordenador.",
						"Installez l'application sur l'appareil, ou ouvrez le lecteur web sur un ordinateur.")),
				sItem(tx("Sign in early", "Früh anmelden", "Erkenden oturum açın", "Inicie sesión con tiempo", "Connectez-vous en avance"),
					tx("Enter the access data and check that a channel plays. Better now than at kick-off.",
						"Tragen Sie die Zugangsdaten ein und prüfen Sie, ob ein Sender läuft. Besser jetzt als beim Anpfiff.",
						"Erişim bilgilerini girin ve bir kanalın oynadığını kontrol edin. Başlama düdüğünde değil, şimdi.",
						"Introduzca los datos de acceso y compruebe que se ve un canal. Mejor ahora que en el pitido inicial.",
						"Saisissez les identifiants et vérifiez qu'une chaîne se lance. Mieux vaut maintenant qu'au coup d'envoi.")),
				sItem(tx("Wait for the whistle", "Auf den Pfiff warten", "Düdüğü bekleyin", "Espere el silbato", "Attendez le coup de sifflet"),
					tx("Everything is set. Find your seat.",
						"Alles ist bereit. Suchen Sie sich Ihren Platz.",
						"Her şey hazır. Yerinizi bulun.",
						"Todo está preparado. Busque su asiento.",
						"Tout est en place. Trouvez votre siège."))),
			sCTA(
				tx("Not sure your screen will play?", "Unsicher, ob Ihr Bildschirm mitspielt?", "Ekranınızın uyup uymayacağından emin değil misiniz?", "¿No sabe si su pantalla entrará en juego?", "Un doute sur votre écran ?"),
				tx("Ask before match day. Tell us the device and we will check it for you.",
					"Fragen Sie vor dem Spieltag. Nennen Sie uns das Gerät, und wir prüfen es für Sie.",
					"Maç gününden önce sorun. Cihazı bize söyleyin, sizin için kontrol edelim.",
					"Pregunte antes del día de partido. Díganos el dispositivo y lo comprobaremos por usted.",
					"Demandez avant le jour du match. Indiquez-nous l'appareil et nous vérifierons pour vous."),
				tx("Ask the team", "Das Team fragen", "Ekibe sorun", "Preguntar al equipo", "Demander à l'équipe"),
				"contact")),
		sPage("contact", "contact",
			tx("Contact the team", "Kontakt zum Team", "Ekiple iletişim", "Contacte con el equipo", "Contacter l'équipe"),
			tx("Trouble before kick-off or a question about your plan? Reach our support team through the contact form or by e-mail, ideally before match day.",
				"Schwierigkeiten vor dem Anpfiff oder eine Frage zu Ihrem Tarif? Erreichen Sie unser Support-Team über das Kontaktformular oder per E-Mail – am besten vor dem Spieltag.",
				"Başlama düdüğünden önce bir sorun ya da paketinizle ilgili bir soru mu var? Destek ekibimize iletişim formundan veya e-postayla, mümkünse maç gününden önce ulaşın.",
				"¿Problemas antes del pitido inicial o una duda sobre su plan? Contacte con nuestro equipo de soporte por el formulario o por correo, a ser posible antes del día de partido.",
				"Un souci avant le coup d'envoi ou une question sur votre formule ? Joignez notre équipe d'assistance par le formulaire de contact ou par e-mail, idéalement avant le jour du match."),
			sContact(
				tx("Call the touchline", "Ruf an die Seitenlinie", "Kenar çizgisine seslenin", "Llame a la banda", "Un mot au bord du terrain"),
				tx("Send us your question with the form. Name your device and your account e-mail, and say when the next game you care about starts.",
					"Schicken Sie uns Ihre Frage über das Formular. Nennen Sie Ihr Gerät und die E-Mail Ihres Kundenkontos – und wann das nächste Spiel beginnt, das Ihnen wichtig ist.",
					"Sorunuzu formla bize gönderin. Cihazınızı ve hesap e-postanızı belirtin; önem verdiğiniz bir sonraki maçın ne zaman başladığını da yazın.",
					"Envíenos su pregunta con el formulario. Indique su dispositivo y el correo de su cuenta, y cuándo empieza el próximo partido que le importa.",
					"Envoyez-nous votre question par le formulaire. Indiquez votre appareil et l'e-mail de votre compte, et l'heure du prochain match qui compte pour vous.")),
			sFAQ(
				tx("Check this before you write", "Vor dem Schreiben kurz prüfen", "Yazmadan önce buna bakın", "Compruebe esto antes de escribir", "À vérifier avant d'écrire"),
				sItem(tx("I ordered, but I cannot see my access data.", "Ich habe bestellt, sehe aber meine Zugangsdaten nicht.", "Sipariş verdim ama erişim bilgilerimi göremiyorum.", "He hecho el pedido, pero no veo mis datos de acceso.", "J'ai commandé, mais je ne vois pas mes identifiants."),
					tx("They show up in your account when the payment is confirmed. If the game is close and nothing has appeared, write to us with your account e-mail.",
						"Sie erscheinen im Kundenkonto, wenn die Zahlung bestätigt ist. Rückt das Spiel näher und nichts ist zu sehen, schreiben Sie uns mit der E-Mail Ihres Kundenkontos.",
						"Ödeme onaylandığında hesabınızda görünürler. Maç yaklaştıysa ve hâlâ bir şey yoksa hesap e-postanızla bize yazın.",
						"Aparecen en su cuenta cuando se confirma el pago. Si el partido se acerca y no ha aparecido nada, escríbanos con el correo de su cuenta.",
						"Ils apparaissent dans votre compte quand le paiement est confirmé. Si le match approche et que rien n'est apparu, écrivez-nous avec l'e-mail de votre compte.")),
				sItem(tx("What should I tell you about a problem?", "Was soll ich Ihnen zu einem Problem mitteilen?", "Bir sorun hakkında size neler söylemeliyim?", "¿Qué debo contarles sobre un problema?", "Que dois-je vous dire à propos d'un problème ?"),
					tx("The device, the channel or title, the time it happened and what the screen showed. With that we can get to work at once.",
						"Das Gerät, den Sender oder Titel, die Uhrzeit und was der Bildschirm zeigte. Damit können wir uns sofort an die Arbeit machen.",
						"Cihazı, kanalı veya yapımı, olayın saatini ve ekranda ne göründüğünü. Bunlarla hemen işe koyulabiliriz.",
						"El dispositivo, el canal o el título, la hora en que ocurrió y lo que mostraba la pantalla. Con eso podemos ponernos a trabajar enseguida.",
						"L'appareil, la chaîne ou le titre, l'heure de l'incident et ce qu'affichait l'écran. Avec cela, nous pouvons nous y mettre tout de suite.")))),
	}
}

// claritySamples: the written rules of a shop. Short statements a buyer can
// check, numbered rules, "this shop" instead of promises; each rule rests on
// something the panel does (one payment per term, no renewal by itself, the
// connections of a plan, the support hours).
func claritySamples() []samplePage {
	return []samplePage{
		sPage("", "home", nil,
			tx("The rules of this shop, written down before you pay: one payment per term, no renewal by itself, connections stated on every plan, published support hours.",
				"Die Regeln dieses Shops, vor der Zahlung aufgeschrieben: eine Zahlung pro Laufzeit, keine Verlängerung von selbst, Verbindungen an jedem Tarif, feste Support-Zeiten.",
				"Bu mağazanın ödemeden önce yazılı kuralları: dönem başına tek ödeme, kendiliğinden yenileme yok, her pakette bağlantı sayısı, açık destek saatleri.",
				"Las reglas de esta tienda, por escrito antes de pagar: un pago por plazo, sin renovación sola, conexiones en cada plan y horario de soporte publicado.",
				"Les règles de cette boutique, écrites avant de payer : un paiement par durée, aucun renouvellement seul, connexions sur chaque formule, horaires publiés."),
			sHero(
				tx("Clear rules, written down before you pay", "Klare Regeln, aufgeschrieben, bevor Sie zahlen", "Ödemeden önce yazılı, net kurallar", "Reglas claras, por escrito antes de pagar", "Des règles claires, écrites avant de payer"),
				tx("Every plan states its term, its price for the whole term and how many devices may watch at once. Read the rules below, then choose.",
					"Jeder Tarif nennt seine Laufzeit, den Preis für die ganze Laufzeit und wie viele Geräte gleichzeitig schauen dürfen. Lesen Sie die Regeln unten und wählen Sie dann.",
					"Her paket süresini, tüm sürenin fiyatını ve aynı anda kaç cihazda izlenebileceğini yazar. Aşağıdaki kuralları okuyun, sonra seçin.",
					"Cada plan indica su plazo, el precio de todo el plazo y cuántos dispositivos pueden ver a la vez. Lea las reglas de abajo y luego elija.",
					"Chaque formule indique sa durée, le prix de toute la durée et le nombre d'appareils pouvant regarder en même temps. Lisez les règles ci-dessous, puis choisissez."),
				tx("See the plans and their terms", "Tarife und Laufzeiten ansehen", "Paketleri ve sürelerini görün", "Ver planes y plazos", "Voir formules et durées"),
				"pricing",
				tx("One payment per term", "Eine Zahlung pro Laufzeit", "Dönem başına tek ödeme", "Un pago por plazo", "Un paiement par durée"),
				tx("Does not renew by itself", "Verlängert sich nicht von selbst", "Kendiliğinden yenilenmez", "No se renueva solo", "Ne se renouvelle pas tout seul"),
				tx("Connections stated per plan", "Verbindungen je Tarif angegeben", "Bağlantı sayısı her pakette yazılı", "Conexiones indicadas en cada plan", "Connexions indiquées pour chaque formule"),
				tx("Support hours published", "Support-Zeiten veröffentlicht", "Destek saatleri açıkça yazılı", "Horario de soporte publicado", "Horaires d'assistance publiés")),
			sFeatures(
				tx("The rules of this shop", "Die Regeln dieses Shops", "Bu mağazanın kuralları", "Las reglas de esta tienda", "Les règles de cette boutique"),
				sPoint("wallet",
					tx("You pay once for the whole term", "Sie zahlen einmal für die ganze Laufzeit", "Tüm süre için bir kez ödersiniz", "Paga una vez por todo el plazo", "Vous payez une fois pour toute la durée"),
					tx("The price of a plan covers its whole term. Nothing is added to it month by month.",
						"Der Preis eines Tarifs deckt die ganze Laufzeit. Monat für Monat kommt nichts hinzu.",
						"Bir paketin fiyatı tüm süresini kapsar. Aydan aya üstüne hiçbir şey eklenmez.",
						"El precio de un plan cubre todo su plazo. No se añade nada mes a mes.",
						"Le prix d'une formule couvre toute sa durée. Rien ne s'y ajoute de mois en mois.")),
				sPoint("calendar",
					tx("Nothing renews without you", "Nichts verlängert sich ohne Sie", "Siz istemeden hiçbir şey yenilenmez", "Nada se renueva sin usted", "Rien ne se renouvelle sans vous"),
					tx("When a term ends, the line stops. You extend it yourself from your account if you want to.",
						"Wenn eine Laufzeit endet, endet auch der Zugang. Verlängern können Sie ihn selbst im Kundenkonto, wenn Sie möchten.",
						"Süre bittiğinde hat da durur. İsterseniz hesabınızdan kendiniz uzatırsınız.",
						"Cuando termina un plazo, la línea se detiene. Si lo desea, la prolonga usted mismo desde su cuenta.",
						"Quand une durée se termine, la ligne s'arrête. Vous la prolongez vous-même depuis votre compte si vous le souhaitez.")),
				sPoint("lock",
					tx("Your access appears in your account", "Ihr Zugang erscheint in Ihrem Konto", "Erişiminiz hesabınızda görünür", "Su acceso aparece en su cuenta", "Votre accès apparaît dans votre compte"),
					tx("Once the payment is confirmed, the access data are shown in your account. You enter them in the app of your choice.",
						"Sobald die Zahlung bestätigt ist, stehen die Zugangsdaten in Ihrem Kundenkonto. Sie tragen sie in die App Ihrer Wahl ein.",
						"Ödeme onaylandığında erişim bilgileri hesabınızda gösterilir. Bunları seçtiğiniz uygulamaya girersiniz.",
						"Una vez confirmado el pago, los datos de acceso se muestran en su cuenta. Usted los introduce en la aplicación que prefiera.",
						"Une fois le paiement confirmé, les identifiants s'affichent dans votre compte. Vous les saisissez dans l'application de votre choix.")),
				sPoint("devices",
					tx("The number of connections is written on the plan", "Die Zahl der Verbindungen steht am Tarif", "Bağlantı sayısı paketin üzerinde yazar", "El número de conexiones figura en el plan", "Le nombre de connexions figure sur la formule"),
					tx("Each plan says how many devices may watch at the same time. A plan with one connection plays on one screen at a time.",
						"Jeder Tarif nennt, wie viele Geräte gleichzeitig schauen dürfen. Ein Tarif mit einer Verbindung spielt auf einem Bildschirm zur selben Zeit.",
						"Her paket aynı anda kaç cihazda izlenebileceğini yazar. Tek bağlantılı bir paket aynı anda tek ekranda oynar.",
						"Cada plan indica cuántos dispositivos pueden ver al mismo tiempo. Un plan con una conexión se reproduce en una sola pantalla a la vez.",
						"Chaque formule indique combien d'appareils peuvent regarder en même temps. Une formule à une connexion se lit sur un seul écran à la fois.")),
				sPoint("bolt",
					tx("The price shown is the price of the term", "Der gezeigte Preis gilt für die Laufzeit", "Gösterilen fiyat sürenin fiyatıdır", "El precio mostrado es el del plazo", "Le prix affiché est celui de la durée"),
					tx("Plans are shown with the price of the full term; longer terms also show what that comes to per month.",
						"Tarife werden mit dem Preis der ganzen Laufzeit gezeigt; bei längeren Laufzeiten steht auch, was das pro Monat ergibt.",
						"Paketler tüm sürenin fiyatıyla gösterilir; uzun sürelerde bunun aylık karşılığı da yazar.",
						"Los planes se muestran con el precio del plazo completo; en los plazos largos figura también lo que supone al mes.",
						"Les formules sont affichées avec le prix de toute la durée ; pour les durées longues, l'équivalent mensuel est aussi indiqué.")),
				sPoint("headset",
					tx("Questions are answered at the hours below", "Fragen werden zu den unten genannten Zeiten beantwortet", "Sorular aşağıda yazan saatlerde yanıtlanır", "Las preguntas se responden en el horario indicado abajo", "Les questions reçoivent une réponse aux horaires indiqués plus bas"),
					tx("The support hours and the ways to reach us are listed in the contact section of this page.",
						"Die Support-Zeiten und die Wege, uns zu erreichen, stehen im Kontaktbereich dieser Seite.",
						"Destek saatleri ve bize ulaşma yolları bu sayfanın iletişim bölümünde yazılıdır.",
						"El horario de soporte y las formas de contactarnos figuran en la sección de contacto de esta página.",
						"Les horaires d'assistance et les moyens de nous joindre figurent dans la section contact de cette page."))),
			sPricing(
				tx("Plans and terms", "Tarife und Laufzeiten", "Paketler ve süreler", "Planes y plazos", "Formules et durées"),
				tx("Read each plan as a short statement: its term, the price for that term and the number of devices at once.",
					"Lesen Sie jeden Tarif als kurze Aussage: seine Laufzeit, der Preis für diese Laufzeit und die Zahl der Geräte gleichzeitig.",
					"Her paketi kısa bir beyan gibi okuyun: süresi, o sürenin fiyatı ve aynı anda kaç cihaz.",
					"Lea cada plan como una breve declaración: su plazo, el precio de ese plazo y el número de dispositivos a la vez.",
					"Lisez chaque formule comme un court énoncé : sa durée, le prix de cette durée et le nombre d'appareils en même temps."),
				3, false),
			sHow(
				tx("What happens after you order", "Was nach der Bestellung passiert", "Siparişten sonra ne olur", "Qué ocurre después del pedido", "Ce qui se passe après la commande"),
				sItem(tx("You choose a plan and its term", "Sie wählen einen Tarif und seine Laufzeit", "Bir paket ve süresini seçersiniz", "Elige un plan y su plazo", "Vous choisissez une formule et sa durée"),
					tx("The plan states its term, its price and its connections before you go on.",
						"Der Tarif nennt Laufzeit, Preis und Verbindungen, bevor Sie weitergehen.",
						"Paket, devam etmeden önce süresini, fiyatını ve bağlantı sayısını yazar.",
						"El plan indica su plazo, su precio y sus conexiones antes de continuar.",
						"La formule indique sa durée, son prix et ses connexions avant que vous ne poursuiviez.")),
				sItem(tx("You pay once", "Sie zahlen einmal", "Bir kez ödersiniz", "Paga una sola vez", "Vous payez une seule fois"),
					tx("You pay with one of the methods listed at checkout. That one payment covers the whole term.",
						"Sie zahlen mit einer der an der Kasse genannten Zahlungsarten. Diese eine Zahlung deckt die ganze Laufzeit.",
						"Ödeme adımında listelenen yöntemlerden biriyle ödersiniz. Bu tek ödeme tüm süreyi kapsar.",
						"Paga con uno de los métodos indicados en la caja. Ese único pago cubre todo el plazo.",
						"Vous payez avec l'un des moyens indiqués à la caisse. Ce paiement unique couvre toute la durée.")),
				sItem(tx("Your access data appear", "Ihre Zugangsdaten erscheinen", "Erişim bilgileriniz görünür", "Aparecen sus datos de acceso", "Vos identifiants apparaissent"),
					tx("When the payment is confirmed, the access data are waiting in your account, next to the plan.",
						"Wenn die Zahlung bestätigt ist, warten die Zugangsdaten in Ihrem Kundenkonto neben dem Tarif.",
						"Ödeme onaylandığında erişim bilgileri hesabınızda, paketin yanında sizi bekler.",
						"Cuando se confirma el pago, los datos de acceso le esperan en su cuenta, junto al plan.",
						"Lorsque le paiement est confirmé, les identifiants vous attendent dans votre compte, à côté de la formule.")),
				sItem(tx("You decide at the end of the term", "Sie entscheiden am Ende der Laufzeit", "Süre sonunda siz karar verirsiniz", "Usted decide al final del plazo", "Vous décidez à la fin de la durée"),
					tx("When the term is over, you extend it from your account or let it end. Both are fine.",
						"Ist die Laufzeit vorbei, verlängern Sie im Kundenkonto oder lassen sie auslaufen. Beides ist in Ordnung.",
						"Süre bittiğinde hesabınızdan uzatırsınız ya da sona ermesine izin verirsiniz. İkisi de olur.",
						"Cuando termina el plazo, lo prolonga desde su cuenta o deja que termine. Ambas cosas están bien.",
						"À la fin de la durée, vous la prolongez depuis votre compte ou la laissez se terminer. Les deux conviennent."))),
			sDevices(
				tx("Where it plays", "Worauf es läuft", "Nerede çalışır", "Dónde se reproduce", "Où cela fonctionne"),
				tx("Install the app on the television and enter the access data once.", "Die App auf dem Fernseher installieren und die Zugangsdaten einmal eingeben.", "Uygulamayı televizyona kurun ve erişim bilgilerini bir kez girin.", "Instale la aplicación en el televisor e introduzca los datos de acceso una vez.", "Installez l'application sur le téléviseur et saisissez les identifiants une fois."),
				tx("The app on a phone or tablet, signed in with the same access data.", "Die App auf Smartphone oder Tablet, angemeldet mit denselben Zugangsdaten.", "Telefon ya da tablette uygulama, aynı erişim bilgileriyle oturum açılmış.", "La aplicación en el teléfono o la tableta, con los mismos datos de acceso.", "L'application sur téléphone ou tablette, connectée avec les mêmes identifiants."),
				tx("An app from the store; the access data are the same as everywhere.", "Eine App aus dem Store; die Zugangsdaten sind überall dieselben.", "Mağazadan bir uygulama; erişim bilgileri her yerde aynıdır.", "Una aplicación de la tienda; los datos de acceso son los mismos en todas partes.", "Une application de la boutique d'applications ; les identifiants sont partout les mêmes."),
				tx("Plugged into a television without the app; the app goes on the stick.", "An einen Fernseher ohne App gesteckt; die App kommt auf den Stick.", "Uygulaması olmayan bir televizyona takılır; uygulama çubuğa kurulur.", "Conectado a un televisor sin la aplicación; la aplicación va en el stick.", "Branchée sur un téléviseur sans l'application ; l'application va sur la clé."),
				tx("The web player runs in the browser; there is nothing to install.", "Der Web-Player läuft im Browser; es gibt nichts zu installieren.", "Web oynatıcı tarayıcıda çalışır; kurulacak bir şey yoktur.", "El reproductor web funciona en el navegador; no hay nada que instalar.", "Le lecteur web fonctionne dans le navigateur ; il n'y a rien à installer."),
				tx("Enter the portal address from your account in the settings of the box.", "Die Portal-Adresse aus Ihrem Kundenkonto in den Einstellungen der Box eintragen.", "Hesabınızdaki portal adresini kutunun ayarlarına girin.", "Introduzca la dirección del portal de su cuenta en los ajustes de la caja.", "Saisissez l'adresse du portail de votre compte dans les réglages du boîtier.")),
			sStats(),
			sLogos(tx("An extract of the channel list", "Ein Auszug aus der Senderliste", "Kanal listesinden bir bölüm", "Un extracto de la lista de canales", "Un extrait de la liste des chaînes")),
			sFAQ(
				tx("Questions before you buy", "Fragen vor dem Kauf", "Satın almadan önce sorular", "Preguntas antes de comprar", "Questions avant l'achat"),
				sItem(tx("Does a plan renew by itself?", "Verlängert sich ein Tarif von selbst?", "Bir paket kendiliğinden yenilenir mi?", "¿Un plan se renueva por sí solo?", "Une formule se renouvelle-t-elle d'elle-même ?"),
					tx("No. A term ends on its date. To go on, you order the next term in your account.",
						"Nein. Eine Laufzeit endet an ihrem Datum. Um weiterzumachen, bestellen Sie die nächste Laufzeit im Kundenkonto.",
						"Hayır. Bir süre kendi tarihinde biter. Devam etmek için sonraki süreyi hesabınızdan sipariş edersiniz.",
						"No. Un plazo termina en su fecha. Para seguir, solicita el siguiente plazo en su cuenta.",
						"Non. Une durée prend fin à sa date. Pour continuer, vous commandez la durée suivante dans votre compte.")),
				sItem(tx("What does the price cover?", "Was deckt der Preis ab?", "Fiyat neyi kapsar?", "¿Qué cubre el precio?", "Que couvre le prix ?"),
					tx("The whole term of the plan, for the number of connections written on it.",
						"Die ganze Laufzeit des Tarifs, für die Zahl der Verbindungen, die daran steht.",
						"Paketin tüm süresini, üzerinde yazan bağlantı sayısı için.",
						"Todo el plazo del plan, para el número de conexiones que figura en él.",
						"Toute la durée de la formule, pour le nombre de connexions qui y figure.")),
				sItem(tx("Can I watch on more devices than the plan allows?", "Kann ich auf mehr Geräten schauen, als der Tarif erlaubt?", "Paketin izin verdiğinden fazla cihazda izleyebilir miyim?", "¿Puedo ver en más dispositivos de los que permite el plan?", "Puis-je regarder sur plus d'appareils que la formule ne le permet ?"),
					tx("Not at the same time. Close the app on one device before starting it on another, or choose a plan with more connections.",
						"Nicht gleichzeitig. Schließen Sie die App auf einem Gerät, bevor Sie sie auf einem anderen starten, oder wählen Sie einen Tarif mit mehr Verbindungen.",
						"Aynı anda hayır. Başka bir cihazda başlatmadan önce uygulamayı birinde kapatın ya da daha çok bağlantılı bir paket seçin.",
						"No al mismo tiempo. Cierre la aplicación en un dispositivo antes de iniciarla en otro, o elija un plan con más conexiones.",
						"Pas en même temps. Fermez l'application sur un appareil avant de la lancer sur un autre, ou choisissez une formule avec plus de connexions.")),
				sItem(tx("Where are my access data shown?", "Wo werden meine Zugangsdaten angezeigt?", "Erişim bilgilerim nerede gösterilir?", "¿Dónde se muestran mis datos de acceso?", "Où mes identifiants s'affichent-ils ?"),
					tx("In your account, next to the plan, once the payment is confirmed.",
						"In Ihrem Kundenkonto neben dem Tarif, sobald die Zahlung bestätigt ist.",
						"Ödeme onaylanınca hesabınızda, paketin yanında.",
						"En su cuenta, junto al plan, una vez confirmado el pago.",
						"Dans votre compte, à côté de la formule, une fois le paiement confirmé."))),
			sContact(
				tx("Support and hours", "Support und Zeiten", "Destek ve saatler", "Soporte y horario", "Assistance et horaires"),
				tx("Write with the form or to the addresses below. Replies are given during the hours listed here.",
					"Schreiben Sie über das Formular oder an die Adressen unten. Antworten gibt es zu den hier genannten Zeiten.",
					"Formu kullanın ya da aşağıdaki adreslere yazın. Yanıtlar burada yazan saatlerde verilir.",
					"Escriba con el formulario o a las direcciones de abajo. Las respuestas se dan en el horario indicado aquí.",
					"Écrivez avec le formulaire ou aux adresses ci-dessous. Les réponses sont données aux horaires indiqués ici.")),
			sCTA(
				tx("Read the plans, then decide", "Tarife lesen, dann entscheiden", "Paketleri okuyun, sonra karar verin", "Lea los planes y decida", "Lisez les formules, puis décidez"),
				tx("Every plan states its term, its price and its connections. Take the time you need.",
					"Jeder Tarif nennt Laufzeit, Preis und Verbindungen. Nehmen Sie sich die Zeit, die Sie brauchen.",
					"Her paket süresini, fiyatını ve bağlantı sayısını yazar. İhtiyacınız olan zamanı ayırın.",
					"Cada plan indica su plazo, su precio y sus conexiones. Tómese el tiempo que necesite.",
					"Chaque formule indique sa durée, son prix et ses connexions. Prenez le temps qu'il vous faut."),
				tx("Open the plan list", "Tarifliste öffnen", "Paket listesini açın", "Abrir la lista de planes", "Ouvrir la liste des formules"),
				"pricing")),
		sPage("pricing", "pricing",
			tx("Plans, terms and the rules", "Tarife, Laufzeiten und die Regeln", "Paketler, süreler ve kurallar", "Planes, plazos y las reglas", "Formules, durées et les règles"),
			tx("Every plan with its term, the price of the whole term and its connections, and the rules that apply to payment and to the end of a term.",
				"Jeder Tarif mit Laufzeit, dem Preis der ganzen Laufzeit und seinen Verbindungen, dazu die Regeln für Zahlung und Laufzeitende.",
				"Her paket süresi, tüm sürenin fiyatı ve bağlantı sayısıyla; ödeme ve sürenin sonu için geçerli kurallar.",
				"Cada plan con su plazo, el precio de todo el plazo y sus conexiones, y las reglas del pago y del final de un plazo.",
				"Chaque formule avec sa durée, le prix de toute la durée et ses connexions, et les règles du paiement et de la fin d'une durée."),
			sPricing(
				tx("Every plan, with its term", "Jeder Tarif, mit seiner Laufzeit", "Her paket, süresiyle birlikte", "Cada plan, con su plazo", "Chaque formule, avec sa durée"),
				tx("The price next to each plan is the price of its whole term. Where a term is longer than a month, the monthly figure is written below it.",
					"Der Preis neben jedem Tarif ist der Preis der ganzen Laufzeit. Ist eine Laufzeit länger als ein Monat, steht der Monatswert darunter.",
					"Her paketin yanındaki fiyat tüm sürenin fiyatıdır. Süre bir aydan uzunsa aylık karşılığı altında yazar.",
					"El precio junto a cada plan es el de todo su plazo. Si el plazo es de más de un mes, la cifra mensual figura debajo.",
					"Le prix à côté de chaque formule est celui de toute sa durée. Si la durée dépasse un mois, le montant mensuel est indiqué dessous."),
				0, true).byTerm(),
			sPayment(
				tx("How you pay", "Wie Sie zahlen", "Nasıl ödersiniz", "Cómo paga", "Comment vous payez"),
				tx("You choose one of the methods listed at checkout. One payment covers one term, and no later payment is taken without a new order from you.",
					"Sie wählen eine der an der Kasse genannten Zahlungsarten. Eine Zahlung deckt eine Laufzeit, und ohne neue Bestellung von Ihnen wird später nichts abgebucht.",
					"Ödeme adımında listelenen yöntemlerden birini seçersiniz. Bir ödeme bir süreyi kapsar ve sizden yeni bir sipariş gelmeden sonradan ödeme alınmaz.",
					"Usted elige uno de los métodos indicados en la caja. Un pago cubre un plazo y no se cobra nada más tarde sin un nuevo pedido suyo.",
					"Vous choisissez l'un des moyens indiqués à la caisse. Un paiement couvre une durée, et aucun paiement ultérieur n'est pris sans nouvelle commande de votre part.")),
			sFAQ(
				tx("Rules about paying and terms", "Regeln zu Zahlung und Laufzeit", "Ödeme ve sürelere dair kurallar", "Reglas sobre el pago y los plazos", "Règles sur le paiement et les durées"),
				sItem(tx("When does a term start?", "Wann beginnt eine Laufzeit?", "Bir süre ne zaman başlar?", "¿Cuándo empieza un plazo?", "Quand une durée commence-t-elle ?"),
					tx("When the payment is confirmed and the access data appear in your account. The end date is shown there too.",
						"Wenn die Zahlung bestätigt ist und die Zugangsdaten in Ihrem Kundenkonto erscheinen. Dort steht auch das Enddatum.",
						"Ödeme onaylanıp erişim bilgileri hesabınızda göründüğünde. Bitiş tarihi de orada yazar.",
						"Cuando se confirma el pago y los datos de acceso aparecen en su cuenta. Allí figura también la fecha de fin.",
						"Lorsque le paiement est confirmé et que les identifiants apparaissent dans votre compte. La date de fin y figure aussi.")),
				sItem(tx("What happens on the last day?", "Was passiert am letzten Tag?", "Son gün ne olur?", "¿Qué pasa el último día?", "Que se passe-t-il le dernier jour ?"),
					tx("The line stops at the end date. Nothing is charged; if you want to go on, you order the next term yourself.",
						"Der Zugang endet am Enddatum. Abgebucht wird nichts; wenn Sie weitermachen möchten, bestellen Sie die nächste Laufzeit selbst.",
						"Hat bitiş tarihinde durur. Hiçbir ücret alınmaz; devam etmek isterseniz sonraki süreyi kendiniz sipariş edersiniz.",
						"La línea se detiene en la fecha de fin. No se cobra nada; si quiere seguir, solicita usted mismo el siguiente plazo.",
						"La ligne s'arrête à la date de fin. Rien n'est prélevé ; pour continuer, vous commandez vous-même la durée suivante.")),
				sItem(tx("Can I take a different plan next time?", "Kann ich beim nächsten Mal einen anderen Tarif nehmen?", "Bir dahaki sefere başka bir paket alabilir miyim?", "¿Puedo elegir otro plan la próxima vez?", "Puis-je prendre une autre formule la prochaine fois ?"),
					tx("Yes. Each order is chosen anew, so the next term can be another plan or another length.",
						"Ja. Jede Bestellung wird neu gewählt, die nächste Laufzeit kann also ein anderer Tarif oder eine andere Länge sein.",
						"Evet. Her sipariş yeniden seçilir; sonraki süre başka bir paket ya da başka bir uzunluk olabilir.",
						"Sí. Cada pedido se elige de nuevo, así que el siguiente plazo puede ser otro plan u otra duración.",
						"Oui. Chaque commande se choisit à nouveau : la durée suivante peut être une autre formule ou une autre longueur.")))),
		sPage("faq", "faq",
			tx("Questions and the answers", "Fragen und die Antworten", "Sorular ve yanıtlar", "Preguntas y las respuestas", "Questions et les réponses"),
			tx("Short answers on what a plan covers, connections, access data, renewal, devices and support, each in two or three sentences.",
				"Kurze Antworten dazu, was ein Tarif abdeckt, zu Verbindungen, Zugangsdaten, Verlängerung, Geräten und Support, jeweils in zwei, drei Sätzen.",
				"Bir paketin neleri kapsadığı, bağlantılar, erişim bilgileri, yenileme, cihazlar ve destek üzerine ikişer üçer cümlelik kısa yanıtlar.",
				"Respuestas breves sobre lo que cubre un plan, las conexiones, los datos de acceso, la renovación, los dispositivos y el soporte.",
				"Des réponses courtes sur ce que couvre une formule, les connexions, les identifiants, le renouvellement, les appareils et l'assistance."),
			sFAQ(
				tx("Asked before ordering", "Vor der Bestellung gefragt", "Siparişten önce sorulanlar", "Lo que se pregunta antes de pedir", "Ce qu'on demande avant de commander"),
				sItem(tx("What do I buy with a plan?", "Was kaufe ich mit einem Tarif?", "Bir paketle ne satın alırım?", "¿Qué compro con un plan?", "Qu'est-ce que j'achète avec une formule ?"),
					tx("Access to live channels and a library of films and series, for the term of the plan. No device is part of it.",
						"Zugang zu Live-Sendern und einer Bibliothek aus Filmen und Serien, für die Laufzeit des Tarifs. Ein Gerät gehört nicht dazu.",
						"Paketin süresi boyunca canlı kanallara ve bir film ve dizi arşivine erişim. Cihaz buna dahil değildir.",
						"Acceso a canales en directo y a una videoteca de películas y series durante el plazo del plan. No incluye ningún dispositivo.",
						"L'accès à des chaînes en direct et à une vidéothèque de films et de séries, pour la durée de la formule. Aucun appareil n'en fait partie.")),
				sItem(tx("What counts as a connection?", "Was zählt als Verbindung?", "Bağlantı olarak ne sayılır?", "¿Qué cuenta como una conexión?", "Qu'est-ce qui compte comme une connexion ?"),
					tx("One device playing at a given moment. The access data may be entered on several devices; only the number on the plan can play at once.",
						"Ein Gerät, das in einem Moment abspielt. Die Zugangsdaten dürfen auf mehreren Geräten stehen; gleichzeitig spielen nur so viele, wie der Tarif nennt.",
						"Belirli bir anda oynatan tek bir cihaz. Erişim bilgileri birden çok cihaza girilebilir; aynı anda yalnızca pakette yazan sayıda cihaz oynatır.",
						"Un dispositivo que reproduce en un momento dado. Los datos de acceso pueden estar en varios dispositivos; a la vez solo reproducen los que indica el plan.",
						"Un appareil qui lit à un instant donné. Les identifiants peuvent être saisis sur plusieurs appareils ; seuls ceux prévus par la formule lisent en même temps.")),
				sItem(tx("How soon can I watch after paying?", "Wie bald kann ich nach der Zahlung schauen?", "Ödedikten ne kadar sonra izleyebilirim?", "¿Cuándo puedo empezar a ver tras el pago?", "Quand puis-je regarder une fois le paiement fait ?"),
					tx("As soon as the payment is confirmed; the access data then appear in your account. How long the confirmation takes depends on the payment method.",
						"Sobald die Zahlung bestätigt ist; dann erscheinen die Zugangsdaten im Kundenkonto. Wie lange die Bestätigung dauert, hängt von der Zahlungsart ab.",
						"Ödeme onaylanır onaylanmaz; erişim bilgileri o zaman hesabınızda belirir. Onayın süresi ödeme yöntemine göre değişir.",
						"En cuanto se confirma el pago; entonces los datos de acceso aparecen en su cuenta. Lo que tarda la confirmación depende del método de pago.",
						"Dès que le paiement est confirmé ; les identifiants apparaissent alors dans votre compte. La durée de la confirmation dépend du moyen de paiement.")),
				sItem(tx("Will I be charged again later?", "Wird später erneut abgebucht?", "Daha sonra yeniden ücret alınır mı?", "¿Se me cobrará de nuevo más adelante?", "Serai-je prélevé de nouveau plus tard ?"),
					tx("Only if you place a new order. A term does not renew by itself, so doing nothing simply lets it end.",
						"Nur, wenn Sie neu bestellen. Eine Laufzeit verlängert sich nicht von selbst; tun Sie nichts, endet sie einfach.",
						"Yalnızca yeni bir sipariş verirseniz. Süre kendiliğinden yenilenmez; hiçbir şey yapmazsanız sadece sona erer.",
						"Solo si hace un nuevo pedido. Un plazo no se renueva solo; si no hace nada, simplemente termina.",
						"Seulement si vous passez une nouvelle commande. Une durée ne se renouvelle pas seule : sans action de votre part, elle se termine.")),
				sItem(tx("Which devices can I use?", "Welche Geräte kann ich nutzen?", "Hangi cihazları kullanabilirim?", "¿Qué dispositivos puedo usar?", "Quels appareils puis-je utiliser ?"),
					tx("Smart TVs, Android phones and tablets, iPhone and iPad, streaming sticks, MAG boxes and a computer with a browser. The devices page shows how each is set up.",
						"Smart-TVs, Android-Smartphones und -Tablets, iPhone und iPad, Streaming-Sticks, MAG-Boxen und ein Computer mit Browser. Die Geräteseite zeigt die Einrichtung.",
						"Akıllı TV'ler, Android telefon ve tabletler, iPhone ve iPad, TV çubukları, MAG kutuları ve tarayıcılı bir bilgisayar. Cihazlar sayfası kurulumu gösterir.",
						"Smart TV, teléfonos y tabletas Android, iPhone y iPad, sticks de streaming, cajas MAG y un ordenador con navegador. La página de dispositivos muestra cómo se configuran.",
						"Smart TV, téléphones et tablettes Android, iPhone et iPad, clés de streaming, boîtiers MAG et un ordinateur avec navigateur. La page des appareils montre leur réglage.")),
				sItem(tx("When is support reachable?", "Wann ist der Support erreichbar?", "Desteğe ne zaman ulaşılır?", "¿Cuándo está disponible el soporte?", "Quand l'assistance est-elle joignable ?"),
					tx("At the hours written on the contact page and in the footer. Messages sent outside them are answered in the next hours.",
						"Zu den Zeiten, die auf der Kontaktseite und in der Fußzeile stehen. Nachrichten außerhalb davon werden in den nächsten Zeiten beantwortet.",
						"İletişim sayfasında ve sayfanın altında yazan saatlerde. Bu saatler dışında gelen mesajlar bir sonraki saatlerde yanıtlanır.",
						"En el horario indicado en la página de contacto y al pie de la página. Los mensajes enviados fuera de él se responden en el siguiente horario.",
						"Aux horaires indiqués sur la page de contact et en bas de page. Les messages envoyés en dehors sont traités aux horaires suivants."))),
			sCTA(
				tx("Answered? The plans are next", "Beantwortet? Als Nächstes die Tarife", "Yanıt aldınız mı? Sırada paketler var", "¿Resuelto? Ahora, los planes", "Une réponse ? Place aux formules"),
				tx("Each plan is written the same way: term, price of the term, connections.",
					"Jeder Tarif ist gleich aufgeschrieben: Laufzeit, Preis der Laufzeit, Verbindungen.",
					"Her paket aynı biçimde yazılır: süre, sürenin fiyatı, bağlantılar.",
					"Cada plan se presenta igual: plazo, precio del plazo, conexiones.",
					"Chaque formule est rédigée de la même façon : durée, prix de la durée, connexions."),
				tx("See every plan", "Alle Tarife ansehen", "Tüm paketleri görün", "Ver todos los planes", "Voir toutes les formules"),
				"pricing")),
		sPage("devices", "devices",
			tx("Devices and their set-up", "Geräte und ihre Einrichtung, Schritt für Schritt", "Cihazlar ve kurulumları, adım adım", "Dispositivos y su configuración, paso a paso", "Appareils et leur réglage, étape par étape"),
			tx("The six kinds of device this shop supports and the four steps that set each of them up with the access data from your account.",
				"Die sechs Gerätearten, die dieser Shop unterstützt, und die vier Schritte, mit denen Sie jedes mit den Zugangsdaten aus Ihrem Konto einrichten.",
				"Bu mağazanın desteklediği altı cihaz türü ve her birini hesabınızdaki erişim bilgileriyle kuran dört adım.",
				"Los seis tipos de dispositivo que admite esta tienda y los cuatro pasos para configurar cada uno con los datos de acceso de su cuenta.",
				"Les six types d'appareils pris en charge par cette boutique et les quatre étapes pour régler chacun avec les identifiants de votre compte."),
			sDevices(
				tx("Devices this shop supports", "Geräte, die dieser Shop unterstützt", "Bu mağazanın desteklediği cihazlar", "Dispositivos que admite esta tienda", "Appareils pris en charge par cette boutique"),
				tx("The app runs on the television itself. On first start it asks for the access data; enter them as they appear in your account.",
					"Die App läuft direkt auf dem Fernseher. Beim ersten Start fragt sie nach den Zugangsdaten; geben Sie sie so ein, wie sie im Kundenkonto stehen.",
					"Uygulama doğrudan televizyonda çalışır. İlk açılışta erişim bilgilerini ister; hesabınızda göründüğü gibi girin.",
					"La aplicación funciona en el propio televisor. Al iniciarse por primera vez pide los datos de acceso; introdúzcalos tal como aparecen en su cuenta.",
					"L'application fonctionne sur le téléviseur lui-même. Au premier lancement, elle demande les identifiants ; saisissez-les tels qu'ils figurent dans votre compte."),
				tx("Install the app from the usual store and sign in once. It keeps the access data until you remove them.",
					"Installieren Sie die App aus dem üblichen Store und melden Sie sich einmal an. Sie behält die Zugangsdaten, bis Sie sie entfernen.",
					"Uygulamayı alışıldık mağazadan kurun ve bir kez oturum açın. Siz silene kadar erişim bilgilerini saklar.",
					"Instale la aplicación desde la tienda habitual e inicie sesión una vez. Conserva los datos de acceso hasta que usted los borre.",
					"Installez l'application depuis la boutique habituelle et connectez-vous une fois. Elle garde les identifiants jusqu'à ce que vous les retiriez."),
				tx("iPhone and iPad use an app as well. Copy the access data from your account rather than typing them, to avoid spaces.",
					"Auch iPhone und iPad nutzen eine App. Kopieren Sie die Zugangsdaten aus dem Konto, statt sie zu tippen, damit sich keine Leerzeichen einschleichen.",
					"iPhone ve iPad de bir uygulama kullanır. Boşluk kalmaması için erişim bilgilerini yazmak yerine hesabınızdan kopyalayın.",
					"iPhone y iPad también usan una aplicación. Copie los datos de acceso de su cuenta en lugar de escribirlos, para evitar espacios.",
					"L'iPhone et l'iPad utilisent aussi une application. Copiez les identifiants depuis votre compte plutôt que de les taper, pour éviter les espaces."),
				tx("A stick brings the app to a television that has none. Plug it in, install the app on the stick and sign in.",
					"Ein Stick bringt die App auf einen Fernseher, der keine hat. Einstecken, die App auf dem Stick installieren, anmelden.",
					"Çubuk, uygulaması olmayan bir televizyona uygulamayı getirir. Takın, uygulamayı çubuğa kurun ve oturum açın.",
					"Un stick lleva la aplicación a un televisor que no la tiene. Conéctelo, instale la aplicación en el stick e inicie sesión.",
					"Une clé apporte l'application à un téléviseur qui n'en a pas. Branchez-la, installez l'application sur la clé et connectez-vous."),
				tx("Open the web player in the browser and sign in with the same access data. Nothing is installed on the computer.",
					"Öffnen Sie den Web-Player im Browser und melden Sie sich mit denselben Zugangsdaten an. Auf dem Computer wird nichts installiert.",
					"Web oynatıcıyı tarayıcıda açın ve aynı erişim bilgileriyle oturum açın. Bilgisayara hiçbir şey kurulmaz.",
					"Abra el reproductor web en el navegador e inicie sesión con los mismos datos de acceso. No se instala nada en el ordenador.",
					"Ouvrez le lecteur web dans le navigateur et connectez-vous avec les mêmes identifiants. Rien n'est installé sur l'ordinateur."),
				tx("A MAG box does not use the app: the portal address from your account goes into the box's settings, under the portal entry.",
					"Eine MAG-Box nutzt die App nicht: Die Portal-Adresse aus dem Kundenkonto kommt in die Einstellungen der Box, beim Eintrag für das Portal.",
					"MAG kutusu uygulamayı kullanmaz: hesabınızdaki portal adresi kutunun ayarlarında portal kısmına girilir.",
					"Una caja MAG no usa la aplicación: la dirección del portal de su cuenta se introduce en los ajustes de la caja, en el apartado del portal.",
					"Un boîtier MAG n'utilise pas l'application : l'adresse du portail de votre compte se saisit dans les réglages du boîtier, à la rubrique du portail.")),
			sHow(
				tx("Set-up in four steps", "Einrichtung in vier Schritten", "Dört adımda kurulum", "Configuración en cuatro pasos", "Le réglage en quatre étapes"),
				sItem(tx("Look in your account", "Im Kundenkonto nachsehen", "Hesabınıza bakın", "Mire en su cuenta", "Regardez dans votre compte"),
					tx("The access data are listed next to the plan they belong to.",
						"Die Zugangsdaten stehen neben dem Tarif, zu dem sie gehören.",
						"Erişim bilgileri ait oldukları paketin yanında listelenir.",
						"Los datos de acceso figuran junto al plan al que pertenecen.",
						"Les identifiants figurent à côté de la formule à laquelle ils appartiennent.")),
				sItem(tx("Get the app or the web player", "App oder Web-Player holen", "Uygulamayı ya da web oynatıcıyı edinin", "Consiga la aplicación o el reproductor web", "Prenez l'application ou le lecteur web"),
					tx("Which one depends on the device; the list above says it for each kind.",
						"Welches davon, hängt vom Gerät ab; die Liste oben nennt es für jede Art.",
						"Hangisi olduğu cihaza bağlıdır; yukarıdaki liste her tür için belirtir.",
						"Cuál de los dos depende del dispositivo; la lista de arriba lo indica para cada tipo.",
						"Le choix dépend de l'appareil ; la liste ci-dessus l'indique pour chaque type.")),
				sItem(tx("Copy the access data in", "Zugangsdaten hineinkopieren", "Erişim bilgilerini kopyalayın", "Copie los datos de acceso", "Copiez les identifiants"),
					tx("Copy rather than type: a space at the start or the end is the most common reason for a failed sign-in.",
						"Lieber kopieren als tippen: Ein Leerzeichen am Anfang oder Ende ist der häufigste Grund für eine fehlgeschlagene Anmeldung.",
						"Yazmak yerine kopyalayın: başta ya da sonda kalan bir boşluk, başarısız girişin en sık nedenidir.",
						"Copie en lugar de escribir: un espacio al principio o al final es la causa más común de un inicio de sesión fallido.",
						"Copiez plutôt que de taper : un espace au début ou à la fin est la cause la plus fréquente d'une connexion qui échoue.")),
				sItem(tx("Start a channel", "Einen Sender starten", "Bir kanal başlatın", "Inicie un canal", "Lancez une chaîne"),
					tx("Live channels and the library are listed apart in the app; start with either.",
						"Live-Sender und Bibliothek sind in der App getrennt aufgeführt; beginnen Sie mit einem davon.",
						"Canlı kanallar ve arşiv uygulamada ayrı listelenir; hangisiyle isterseniz başlayın.",
						"Los canales en directo y la videoteca aparecen por separado en la aplicación; empiece por cualquiera.",
						"Les chaînes en direct et la vidéothèque sont présentées à part dans l'application ; commencez par l'une ou l'autre."))),
			sCTA(
				tx("Your device is not on the list?", "Ihr Gerät steht nicht auf der Liste?", "Cihazınız bu listede değil mi?", "¿Su dispositivo no está en la lista?", "Votre appareil n'est pas dans la liste ?"),
				tx("Ask support before you order. Name the device and its model; you get an answer during the support hours.",
					"Fragen Sie den Support vor der Bestellung. Nennen Sie Gerät und Modell; die Antwort kommt zu den Support-Zeiten.",
					"Sipariş vermeden önce desteğe sorun. Cihazı ve modelini belirtin; yanıt destek saatlerinde gelir.",
					"Pregunte a soporte antes de pedir. Indique el dispositivo y su modelo; la respuesta llega en el horario de soporte.",
					"Demandez à l'assistance avant de commander. Indiquez l'appareil et son modèle ; la réponse arrive aux horaires d'assistance."),
				tx("Ask support", "Support fragen", "Desteğe sorun", "Preguntar a soporte", "Demander à l'assistance"),
				"contact")),
		sPage("contact", "contact",
			tx("Support, hours and first steps", "Support, Zeiten und erste Schritte", "Destek, saatler ve ilk adımlar", "Soporte, horario y primeros pasos", "Assistance, horaires et premiers gestes"),
			tx("How to reach support and when, and what to try first if something does not work: wrong sign-in, a stopping picture, a black channel, too many connections.",
				"Wie und wann Sie den Support erreichen, und was Sie zuerst versuchen, wenn etwas nicht geht: falsche Anmeldung, stockendes Bild, zu viele Verbindungen.",
				"Desteğe nasıl ve ne zaman ulaşılır; bir şey çalışmazsa önce ne denenir: hatalı giriş, duran görüntü, siyah kanal, fazla bağlantı.",
				"Cómo y cuándo contactar con soporte, y qué probar primero si algo falla: acceso incorrecto, imagen que se para, canal en negro, demasiadas conexiones.",
				"Comment et quand joindre l'assistance, et quoi essayer d'abord : connexion refusée, image qui s'arrête, chaîne noire, trop de connexions."),
			sContact(
				tx("Reach support in writing", "Dem Support schreiben", "Destek ekibine yazın", "Escriba a soporte", "Écrivez à l'assistance"),
				tx("Use the form or one of the addresses. Give the e-mail of your account, the device and app, the exact message you see and when it started.",
					"Nutzen Sie das Formular oder eine der Adressen. Nennen Sie die E-Mail Ihres Kontos, Gerät und App, die genaue Meldung und seit wann es auftritt.",
					"Formu ya da adreslerden birini kullanın. Hesabınızın e-postasını, cihazı ve uygulamayı, gördüğünüz iletinin tam metnini ve ne zaman başladığını yazın.",
					"Use el formulario o una de las direcciones. Indique el correo de su cuenta, el dispositivo y la aplicación, el mensaje exacto que ve y desde cuándo ocurre.",
					"Utilisez le formulaire ou l'une des adresses. Indiquez l'e-mail de votre compte, l'appareil et l'application, le message exact affiché et depuis quand.")),
			sFAQ(
				tx("If something does not work", "Wenn etwas nicht funktioniert", "Bir şey çalışmazsa", "Si algo no funciona", "Si quelque chose ne marche pas"),
				sItem(tx("The app says the sign-in is wrong", "Die App meldet eine falsche Anmeldung", "Uygulama girişin hatalı olduğunu söylüyor", "La aplicación dice que el acceso es incorrecto", "L'application indique une connexion erronée"),
					tx("Copy the access data from your account again; a space at the start or end is the usual cause.",
						"Kopieren Sie die Zugangsdaten erneut aus dem Kundenkonto; ein Leerzeichen am Anfang oder Ende ist die übliche Ursache.",
						"Erişim bilgilerini hesabınızdan yeniden kopyalayın; başta ya da sonda kalan bir boşluk en sık nedendir.",
						"Vuelva a copiar los datos de acceso de su cuenta; un espacio al principio o al final es la causa habitual.",
						"Recopiez les identifiants depuis votre compte ; un espace au début ou à la fin en est la cause habituelle.")),
				sItem(tx("The picture stops and reloads", "Das Bild stockt und lädt neu", "Görüntü durup yeniden yükleniyor", "La imagen se para y vuelve a cargar", "L'image s'arrête et se recharge"),
					tx("Restart the router and the device. On Wi-Fi, try a cable or move closer to the router.",
						"Starten Sie Router und Gerät neu. Im WLAN versuchen Sie ein Kabel oder gehen näher an den Router.",
						"Modemi ve cihazı yeniden başlatın. Kablosuz ağdaysanız kablo deneyin ya da modeme yaklaşın.",
						"Reinicie el router y el dispositivo. Con wifi, pruebe con un cable o acérquese al router.",
						"Redémarrez la box et l'appareil. En wifi, essayez un câble ou rapprochez-vous de la box.")),
				sItem(tx("One channel stays black", "Ein Sender bleibt schwarz", "Bir kanal siyah kalıyor", "Un canal se queda en negro", "Une chaîne reste noire"),
					tx("Switch to another channel and back. If only that channel is affected, tell support which one and since when.",
						"Schalten Sie auf einen anderen Sender und zurück. Betrifft es nur diesen Sender, sagen Sie dem Support, welchen und seit wann.",
						"Başka bir kanala geçip geri dönün. Yalnızca o kanal etkileniyorsa hangisi olduğunu ve ne zamandan beri olduğunu desteğe bildirin.",
						"Cambie a otro canal y vuelva. Si solo afecta a ese canal, diga a soporte cuál es y desde cuándo.",
						"Passez sur une autre chaîne puis revenez. Si seule cette chaîne est touchée, indiquez à l'assistance laquelle et depuis quand.")),
				sItem(tx("The app reports too many connections", "Die App meldet zu viele Verbindungen", "Uygulama fazla bağlantı olduğunu bildiriyor", "La aplicación indica demasiadas conexiones", "L'application signale trop de connexions"),
					tx("Close the app on a device you are not using; the connections of your plan count at the same moment.",
						"Schließen Sie die App auf einem Gerät, das Sie nicht nutzen; die Verbindungen Ihres Tarifs zählen im selben Moment.",
						"Kullanmadığınız bir cihazda uygulamayı kapatın; paketinizin bağlantıları aynı anda sayılır.",
						"Cierre la aplicación en un dispositivo que no use; las conexiones de su plan cuentan en el mismo momento.",
						"Fermez l'application sur un appareil que vous n'utilisez pas ; les connexions de votre formule comptent au même moment.")),
				sItem(tx("It stopped working today", "Seit heute geht es nicht mehr", "Bugün çalışmayı bıraktı", "Hoy ha dejado de funcionar", "Cela ne marche plus depuis aujourd'hui"),
					tx("Look at the end date in your account; a term does not renew by itself.",
						"Sehen Sie sich das Enddatum im Kundenkonto an; eine Laufzeit verlängert sich nicht von selbst.",
						"Hesabınızdaki bitiş tarihine bakın; bir süre kendiliğinden yenilenmez.",
						"Mire la fecha de fin en su cuenta; un plazo no se renueva solo.",
						"Regardez la date de fin dans votre compte ; une durée ne se renouvelle pas toute seule.")))),
	}
}
