package booking

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kettik/internal/web"
)

// inviteText is what an invited player reads before opening the app. Code: app
// language.
var inviteText = map[string]map[string]string{
	"ru": {
		"title": "Футбол %s в %s · %s", "price": "С игрока %s", "players": "Игроков: %d",
		"free": "Свободно мест: %d", "full": "Свободных мест нет, есть лист ожидания", "closed": "Набор закрыт",
		"expired": "Игра не собралась", "cancelled": "Игра отменена", "unknown": "Такой игры нет",
		"open": "Открыть в приложении", "hint": "Кнопка сработает, если kettik установлен на телефоне. Если страница открылась внутри Telegram и кнопка молчит, откройте её в браузере.",
		"ask": "Попросите у организатора новую ссылку.", "down": "Не получилось открыть игру. Обновите страницу через минуту.",
	},
	"kk": {
		"title": "Футбол %s, %s · %s", "price": "Бір ойыншыдан %s", "players": "Ойыншы саны: %d",
		"free": "Бос орын: %d", "full": "Бос орын жоқ, күту тізімі бар", "closed": "Жинау жабылды",
		"expired": "Ойын жиналмады", "cancelled": "Ойын болмайды", "unknown": "Мұндай ойын жоқ",
		"open": "Қосымшада ашу", "hint": "Телефонда kettik орнатылған болса, батырма ойынды ашады. Бет Telegram ішінде ашылып, батырма істемесе, оны браузерде ашыңыз.",
		"ask": "Ұйымдастырушыдан жаңа сілтеме сұраңыз.", "down": "Ойынды ашу мүмкін болмады. Бір минуттан кейін бетті жаңартыңыз.",
	},
	"en": {
		"title": "Football %s at %s · %s", "price": "%s per player", "players": "Players: %d",
		"free": "Places left: %d", "full": "No places left, there is a waiting list", "closed": "No longer taking players",
		"expired": "Not enough players, the game is off", "cancelled": "The game is cancelled", "unknown": "There is no such game",
		"open": "Open in the app", "hint": "The button works if kettik is installed on this phone. If this page opened inside Telegram and nothing happens, open it in the browser.",
		"ask": "Ask the organizer for a new link.", "down": "Couldn't open the game. Refresh the page in a minute.",
	},
}

// The description is what chats show under the link and keep for good, so it
// has nothing that changes: places left are on the page only.
var invitePage = template.Must(template.New("invite").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>kettik · {{.Title}}</title>
<meta property="og:site_name" content="kettik">
<meta property="og:title" content="{{.Title}}">
{{if .Facts}}<meta property="og:description" content="{{range $i, $f := .Facts}}{{if $i}} · {{end}}{{$f}}{{end}}">{{end}}
<style>
body{margin:0;min-height:100vh;display:grid;place-content:center;padding:24px;box-sizing:border-box;
background:#EDF1E9;color:#22302A;font:17px/1.45 system-ui,sans-serif;text-align:center}
h1{font-size:24px;line-height:1.25;margin:0 auto 12px;max-width:16em}
p{margin:0 auto 4px;max-width:24em}.state{margin-top:16px;font-weight:600}.muted{color:#55635B;font-size:15px}
a{display:block;margin:24px auto 16px;padding:16px 32px;border-radius:28px;background:#22302A;color:#fff;
font-weight:600;text-decoration:none}
</style></head>
<body><main><h1>{{.Title}}</h1>{{range .Facts}}<p>{{.}}</p>{{end}}
{{if .State}}<p class="state">{{.State}}</p>{{end}}
{{if .App}}<a href="{{.App}}">{{.Open}}</a>{{end}}
{{if .Hint}}<p class="muted">{{.Hint}}</p>{{end}}</main></body></html>`))

type inviteView struct {
	Lang, Title, State, Open, Hint string
	Facts                          []string
	App                            template.URL // the game inside the app
}

// invite is where an invitation link leads when the phone doesn't hand it to
// the app itself. mobile/lib/core/data/invite_link.dart makes these links.
func (s *Service) invite(w http.ResponseWriter, r *http.Request) {
	lang := pageLang(r)
	text := inviteText[lang]
	rooms, err := loadRooms(r.Context(), s.db, "where r.id = $1", r.PathValue("id"))
	switch {
	case err != nil && !isNotFound(err):
		log.Printf("invite page: %v", err)
		showInvite(w, http.StatusInternalServerError, inviteView{Lang: lang, Title: "kettik", Hint: text["down"]})
		return
	case len(rooms) == 0:
		showInvite(w, http.StatusNotFound, inviteView{Lang: lang, Title: text["unknown"], Hint: text["ask"]})
		return
	}
	rm, now := rooms[0], time.Now()
	rm.settle(now)
	start := rm.Start.In(Local)
	v := inviteView{
		Lang:  lang,
		Title: fmt.Sprintf(text["title"], start.Format("02.01"), start.Format("15:04"), rm.VenueName),
		Facts: []string{
			rm.VenueAddress,
			start.Format("15:04") + "–" + rm.End.In(Local).Format("15:04"),
			fmt.Sprintf(text["players"], len(rm.Places)),
			fmt.Sprintf(text["price"], tenge(rm.Places[len(rm.Places)-1].Share/100)),
		},
	}
	switch free := rm.openPlaces(); {
	case rm.Status == expired || rm.Status == cancelled:
		v.State = text[rm.Status]
	case free > 0:
		v.State = fmt.Sprintf(text["free"], free)
	case now.Before(rm.replaceDeadline()):
		v.State = text["full"]
	default:
		v.State = text["closed"]
	}
	if rm.Status == held || rm.Status == confirmed {
		v.App, v.Open, v.Hint = template.URL("kettik://open/g/"+rm.ID), text["open"], text["hint"]
	}
	showInvite(w, http.StatusOK, v)
}

func showInvite(w http.ResponseWriter, status int, v inviteView) {
	var page bytes.Buffer
	if err := invitePage.Execute(&page, v); err != nil {
		web.Internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = page.WriteTo(w)
}

// openPlaces is how many places anyone can take now.
func (r *room) openPlaces() int {
	n := 0
	for _, p := range r.Places {
		if p.Player == nil || (p.Leaving && p.ReplPlayer == nil && p.OpenAt == nil) {
			n++
		}
	}
	return n
}

// tenge writes an amount as the app does: 1 500 ₸.
func tenge(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + " " + s[i:]
	}
	return s + " ₸"
}

var certPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)

// AssetLinks answers Android's question whether kettik's app may open this
// site's links: only builds signed with one of the certificates may. certs is
// their SHA-256 fingerprints, separated by commas.
func AssetLinks(certs string) (http.HandlerFunc, error) {
	var list []string
	for _, c := range strings.Split(certs, ",") {
		c = strings.ToUpper(strings.TrimSpace(c))
		if !certPattern.MatchString(c) {
			return nil, errors.New("not a SHA-256 certificate fingerprint: " + strconv.Quote(c))
		}
		list = append(list, c)
	}
	statement := []any{map[string]any{
		"relation": []string{"delegate_permission/common.handle_all_urls"},
		"target": map[string]any{
			"namespace": "android_app", "package_name": "kz.kettik.kettik", "sha256_cert_fingerprints": list,
		},
	}}
	return func(w http.ResponseWriter, _ *http.Request) { web.WriteJSON(w, http.StatusOK, statement) }, nil
}
