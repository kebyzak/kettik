package booking_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kettik/internal/booking"
)

func (w *world) invitePage(id, lang string) string {
	w.Helper()
	return w.get(w.api.URL + "/g/" + id + "?lang=" + lang)
}

func (w *world) shows(page string, parts ...string) {
	w.Helper()
	for _, part := range parts {
		if !strings.Contains(page, part) {
			w.Fatalf("no %q in the page:\n%s", part, page)
		}
	}
}

func TestInviteLinkShowsTheGame(t *testing.T) {
	w := newWorld(t)
	p := w.players(7)
	g := w.create(p[0], 6)
	app := `href="kettik://open/g/` + g.ID + `"`

	when := w.start().In(booking.Local)
	w.shows(w.invitePage(g.ID, "ru"), app, "Свободно мест: 5",
		`og:title" content="Футбол `+when.Format("02.01 в 15:04")+` · Арена"`, `og:description" content="Адрес · `)
	w.shows(w.invitePage(g.ID, "kk"), `lang="kk"`, "Бос орын: 5")
	w.shows(w.invitePage(g.ID, "en"), `lang="en"`, "Places left: 5")
	w.shows(w.invitePage(g.ID, "xx"), `lang="ru"`)

	for n := range 6 {
		w.pay(p[n], g.ID, n+1)
	}
	w.shows(w.invitePage(g.ID, "ru"), app, "есть лист ожидания")

	// A place left with nobody waiting is anyone's at once.
	w.must(p[3], "POST", "/games/"+g.ID+"/places/4/leave", nil, nil)
	w.shows(w.invitePage(g.ID, "ru"), "Свободно мест: 1")
	w.must(p[6], "POST", "/games/"+g.ID+"/places/4/hold", nil, nil)
	w.shows(w.invitePage(g.ID, "ru"), "есть лист ожидания")
}

func TestInviteLinkToAGameThatIsOff(t *testing.T) {
	w := newWorld(t)
	organizer := w.player("Организатор")
	g := w.create(organizer, 6)
	w.must(organizer, "DELETE", "/games/"+g.ID+"/places/1/hold", nil, nil)
	page := w.invitePage(g.ID, "ru")
	w.shows(page, "Игра отменена")
	if strings.Contains(page, "kettik://") {
		t.Fatalf("a cancelled game offers the app:\n%s", page)
	}

	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "nonsense"} {
		res, err := http.Get(w.api.URL + "/g/" + id)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: http %d", id, res.StatusCode)
		}
		w.shows(w.invitePage(id, "ru"), "Такой игры нет")
	}
}

func TestInvitePageEscapesTheVenue(t *testing.T) {
	w := newWorld(t)
	g := w.create(w.player("Организатор"), 6)
	w.exec(`update venues set name = '"><script>alert(1)</script>' where id = (select venue_id from fields where id = $1)`, w.field)
	if page := w.invitePage(g.ID, "ru"); strings.Contains(page, "<script") {
		t.Fatalf("the venue's name runs as code:\n%s", page)
	}
}

func TestAssetLinks(t *testing.T) {
	cert := strings.TrimSuffix(strings.Repeat("ab:", 32), ":")
	links, err := booking.AssetLinks(cert + ", " + cert)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	links(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Header().Get("Content-Type") != "application/json" ||
		strings.Count(rec.Body.String(), strings.ToUpper(cert)) != 2 || !strings.Contains(rec.Body.String(), `"kz.kettik.kettik"`) {
		t.Fatalf("%v %s", rec.Header(), rec.Body)
	}
	for _, bad := range []string{"SHA1", cert[:len(cert)-3], cert + ","} {
		if _, err := booking.AssetLinks(bad); err == nil {
			t.Fatalf("%q passed for a fingerprint", bad)
		}
	}
}
