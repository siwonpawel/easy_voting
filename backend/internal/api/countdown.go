package api

import (
	"errors"
	"html/template"
	"net/http"
	"time"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// The two countdown surfaces of a voting: the page its short link renders
// before the start, and the tiny metadata endpoint the SPA's send dialog reads
// while voting is open. Nothing else about a voting travels through them — no
// title, no songs, no vote count — because both are reachable by anybody who
// holds the (unguessable) link or key.

// countdownStyle is the countdown page's own few rules on top of panelStyle.
const countdownStyle = `
  .countdown { font-variant-numeric: tabular-nums; }
  .countdown-time { color: #ffd76e; font-size: 1.3rem; font-weight: 700; }
`

// countdownStartLayout is the server-side rendering of the start moment in the
// page's fallback sentence: the zone abbreviation is part of it, because it is
// the app's own zone (Config.Location, e.g. Polish time) while the visitor may
// read another one (the page's JavaScript reformats the same instant locally).
const countdownStartLayout = "2006-01-02 15:04 MST"

// countdownTemplate is the page a short link answers while its voting has not
// started yet: the planned start moment, a live countdown, and nothing else
// about the voting. No JavaScript still shows the server-rendered sentence.
var countdownTemplate = template.Must(template.New("countdown").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Głosowanie jeszcze się nie rozpoczęło — Easy Voting</title>
{{privateMetaTags "Głosowanie jeszcze się nie rozpoczęło"}}
<style>` + panelStyle + countdownStyle + `</style>
</head>
<body>
` + siteHeader + `
<h1>Głosowanie jeszcze się nie rozpoczęło</h1>
<section>
<p>To głosowanie otworzy się <time id="countdown-start" datetime="{{.StartsAtRFC}}">{{.StartsAtText}}</time>.</p>
<p class="countdown" id="countdown" role="status" aria-live="polite" hidden>Pozostało: <span class="countdown-time" id="countdown-value"></span></p>
<p class="hint" id="countdown-hint">Godzina podana w strefie czasowej aplikacji — włączony JavaScript pokaże ją w Twojej strefie i odliczy czas do rozpoczęcia.</p>
</section>
<script>
(function () {
  var startEl = document.getElementById('countdown-start');
  var boxEl = document.getElementById('countdown');
  var valueEl = document.getElementById('countdown-value');
  var hintEl = document.getElementById('countdown-hint');
  if (!startEl || !boxEl || !valueEl) return;
  var target = Date.parse(startEl.getAttribute('datetime') || '');
  if (isNaN(target)) return;

  // The instant is formatted in the browser's own timezone, which may differ
  // from the app's: the server-rendered fallback above shows the latter.
  try {
    startEl.textContent = new Intl.DateTimeFormat('pl-PL', {
      dateStyle: 'long', timeStyle: 'short',
    }).format(new Date(target));
  } catch (e) {
    startEl.textContent = new Date(target).toLocaleString();
  }
  if (hintEl) hintEl.textContent = 'Odśwież stronę po rozpoczęciu — link zacznie wtedy prowadzić do głosowania.';

  function pad(value) { return value < 10 ? '0' + value : String(value); }

  // "3 d 04 godz. 12 min 07 s", dropping the leading units that are zero.
  function remaining(ms) {
    var total = Math.ceil(ms / 1000);
    var days = Math.floor(total / 86400);
    var hours = Math.floor((total % 86400) / 3600);
    var minutes = Math.floor((total % 3600) / 60);
    var seconds = total % 60;
    var parts = [];
    if (days > 0) parts.push(days + ' d');
    if (days > 0 || hours > 0) parts.push(pad(hours) + ' godz.');
    if (days > 0 || hours > 0 || minutes > 0) parts.push(pad(minutes) + ' min');
    parts.push(pad(seconds) + ' s');
    return parts.join(' ');
  }

  var timer = 0;
  function tick() {
    var left = target - Date.now();
    if (left <= 0) {
      boxEl.textContent = 'Głosowanie powinno już być otwarte — odśwież stronę.';
      if (timer) clearInterval(timer);
      return;
    }
    valueEl.textContent = remaining(left);
    boxEl.hidden = false;
  }

  tick();
  timer = setInterval(tick, 1000);
})();
</script>
</body>
</html>
`))

// writeVotingCountdown renders the not-started page of one voting. It reveals
// the start moment only: the caller has already established that the voting
// exists and has not started yet. The <time> carries the instant in UTC
// (RFC3339, as the column stores it); the page's JavaScript is what turns it
// into the visitor's own clock.
func (s *Server) writeVotingCountdown(w http.ResponseWriter, v store.Voting) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	countdownTemplate.Execute(w, struct {
		StartsAtRFC  string
		StartsAtText string
	}{
		StartsAtRFC:  v.StartsAt.UTC().Format(time.RFC3339),
		StartsAtText: v.StartsAt.In(s.loc).Format(countdownStartLayout),
	})
}

// votingMetaResponse is the whole payload of GET /api/votings/{votingKey}:
// whether the voting accepts votes yet, and its deadline (null = never closes).
// The SPA's send dialog turns the deadline into a live "kończy się za …" line.
type votingMetaResponse struct {
	Started  bool    `json:"started"`
	Deadline *string `json:"deadline"`
}

// handleVotingMeta serves the voting timing the send dialog needs. It carries
// no vote data, no title and no songs — the countdown page already publishes
// the start moment, and the deadline is what decides whether a vote still
// counts. A key that names no managed voting (an old ?v= link) answers 404, the
// dialog then simply shows no countdown.
func (s *Server) handleVotingMeta(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	if _, err := voting.ValidateVotingKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	v, err := s.store.VotingByKey(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, hiddenVotingMsg)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load voting")
		return
	}
	out := votingMetaResponse{Started: v.Started(time.Now())}
	if v.Deadline != nil {
		formatted := v.Deadline.Format(time.RFC3339)
		out.Deadline = &formatted
	}
	writeJSON(w, http.StatusOK, out)
}
