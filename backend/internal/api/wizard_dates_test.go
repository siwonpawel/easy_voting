package api

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// The wizard's two date fields carry shortcuts instead of asking the organizer
// to type "today, right now" or "a week from now" by hand: "Teraz" and
// "Wyczyść" under the start date, "+1 / +2 / +7 dni" under the deadline. They
// are progressive enhancement — the fields stay plain inputs without JS, and
// none of the buttons may submit the form.

func TestWizardStep1DateShortcuts(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	code, body, _ := get(t, ts, "/create")
	if code != http.StatusOK {
		t.Fatalf("GET /create status = %d", code)
	}

	// The fields the shortcuts write into, and the start pair's default state.
	for _, want := range []string{
		`id="start-date"`, `id="start-time"`, `id="deadline-date"`, `id="deadline-time"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("step 1 is missing %s", want)
		}
	}

	// Both start shortcuts, as plain buttons inside the form: a submit button
	// would move the wizard on by accident.
	for id, label := range map[string]string{"start-now": "Teraz", "start-reset": "Wyczyść"} {
		button := regexp.MustCompile(`<button type="button" class="quick" id="` + id + `">` + label + `</button>`)
		if !button.MatchString(body) {
			t.Errorf("step 1 has no %q shortcut", label)
		}
	}

	// The deadline can be cleared like the start date: a voting without a
	// deadline runs until it is deleted, which is a real answer to the form.
	reset := regexp.MustCompile(`<button type="button" class="quick" id="deadline-reset">Wyczyść</button>`)
	if !reset.MatchString(body) {
		t.Error("step 1 has no way to clear the deadline")
	}

	// The deadline's three offsets, each naming its day count for the script.
	for days, label := range map[string]string{"1": "+1 dzień", "2": "+2 dni", "7": "+7 dni"} {
		button := regexp.MustCompile(`<button[^>]*data-add-days="` + days + `"[^>]*>` + regexp.QuoteMeta(label) + `</button>`)
		if !button.MatchString(body) {
			t.Errorf("step 1 has no %q shortcut", label)
		}
	}

	// The script behind them: it floors "now" to a quarter hour the select
	// offers, clears on demand, and counts the deadline offsets from the start
	// date (today when there is none), keeping the hour already picked.
	for _, want := range []string{
		"function wireDateShortcuts()",
		"getElementById('start-now')",
		"getElementById('start-reset')",
		"getElementById('deadline-date')",
		"querySelectorAll('[data-add-days]')",
		"minutes -= minutes % 15",
		"function parsedDate(input)",
		"base.setDate(base.getDate() + days)",
		"getElementById('deadline-reset')",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the wizard script is missing %q", want)
		}
	}
}

// The shortcuts are a convenience, not a second way to submit: the form still
// posts the date and the quarter-hour select, and the server reads them as
// before.
func TestWizardStartAndDeadlineStillPostThePickedValues(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	vals := url.Values{
		"title":         {"Skróty"},
		"videos":        {"https://www.youtube.com/watch?v=aaaaaaaaaaa"},
		"start_date":    {"2099-01-02"},
		"start_time":    {"21:15"},
		"deadline_date": {"2099-01-09"},
		"deadline_time": {"21:15"},
		"pin":           {"1234"},
		"pin2":          {"1234"},
	}
	code, body, _ := wizardPost(t, ts, "/create", nil, vals)
	if code != http.StatusOK {
		t.Fatalf("POST /create status = %d, body starts %q", code, firstLine(body))
	}
	// Step 1 is re-rendered with both pairs kept, in the wizard's own shape.
	for _, want := range []string{`value="2099-01-02"`, `value="2099-01-09"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the picked date came back missing (%s)", want)
		}
	}

	code, page, _ := wizardPost(t, ts, "/create/preview", nil, vals)
	if code != http.StatusOK {
		t.Fatalf("POST /create/preview status = %d, body starts %q", code, firstLine(page))
	}
	// The combined value the review step carries on: the wizard's own layout.
	for _, want := range []string{"Rozpoczęcie: 2099-01-02T21:15", "Deadline: 2099-01-09T21:15"} {
		if !strings.Contains(page, want) {
			t.Errorf("the review step lost %q", want)
		}
	}
	_ = st
}
