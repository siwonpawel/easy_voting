package api

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Deadline entry is assembled server-side from a date input plus a time select
// instead of one <input type="datetime-local">: that control renders 12-hour
// AM/PM times under an en-US browser locale, and the Polish UI must never show
// them. The pair below is plain HTML with no JavaScript and no locale
// dependence — <input type="date"> always submits "YYYY-MM-DD" as a wire
// value, and the select submits a literal 24-hour "HH:MM" string.
const (
	// deadlineDateLayout is the wire value of the date input.
	deadlineDateLayout = "2006-01-02"
	// deadlineClockLayout is the wire value of the time select.
	deadlineClockLayout = "15:04"
	// deadlineValueLayout is the combined value the wizard round-trips
	// between its steps and parseDeadline accepts.
	deadlineValueLayout = "2006-01-02T15:04"
	// deadlineTimeStep is the minute resolution of the time select.
	deadlineTimeStep = 15
)

// deadlineTimeSlotCount is the number of 24-hour slots of one day.
const deadlineTimeSlotCount = 24 * (60 / deadlineTimeStep)

// deadlineTimeSlots lists the quarter-hour grid of the time select, "00:00"
// through "23:45".
var deadlineTimeSlots = func() []string {
	slots := make([]string, 0, deadlineTimeSlotCount)
	for hour := 0; hour < 24; hour++ {
		for minute := 0; minute < 60; minute += deadlineTimeStep {
			slots = append(slots, fmt.Sprintf("%02d:%02d", hour, minute))
		}
	}
	return slots
}()

// deadlineTimeOption is one entry of the 24-hour time select.
type deadlineTimeOption struct {
	Value    string // "HH:MM", 24-hour
	Selected bool
}

// deadlineTimeOptions renders the time select's options with selected marked.
// A value that is not on the quarter-hour grid is inserted in order rather
// than dropped, so a deadline set through an older link (or an RFC3339
// value round-tripped from an old form) keeps its exact minute.
func deadlineTimeOptions(selected string) []deadlineTimeOption {
	values := deadlineTimeSlots
	if selected != "" && !containsString(deadlineTimeSlots, selected) {
		if _, err := time.Parse(deadlineClockLayout, selected); err == nil {
			values = make([]string, 0, len(deadlineTimeSlots)+1)
			inserted := false
			for _, slot := range deadlineTimeSlots {
				if !inserted && selected < slot {
					values = append(values, selected)
					inserted = true
				}
				values = append(values, slot)
			}
			if !inserted {
				values = append(values, selected)
			}
		}
	}
	options := make([]deadlineTimeOption, 0, len(values))
	for _, v := range values {
		options = append(options, deadlineTimeOption{Value: v, Selected: v == selected})
	}
	return options
}

// containsString reports whether list holds s.
func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// combineDeadline builds the combined deadline value ("2006-01-02T15:04", the
// shape parseDeadline accepts) out of the 24-hour date and time fields. Empty
// date and empty time mean "no deadline"; a date without a time or a time
// without a date cannot be assembled and returns an error, as does a value
// either field cannot hold. loc only validates the date — the combined value
// itself is naive wall clock, which parseDeadline reads back in the same zone.
func combineDeadline(date, clock string, loc *time.Location) (string, error) {
	date = strings.TrimSpace(date)
	clock = strings.TrimSpace(clock)
	if date == "" && clock == "" {
		return "", nil
	}
	if date == "" {
		return "", errors.New("brak daty terminu")
	}
	if clock == "" {
		return "", errors.New("brak godziny terminu")
	}
	parsedDate, err := time.ParseInLocation(deadlineDateLayout, date, loc)
	if err != nil {
		return "", errors.New("nieprawidłowa data terminu")
	}
	parsedClock, err := time.Parse(deadlineClockLayout, clock)
	if err != nil {
		return "", errors.New("nieprawidłowa godzina terminu")
	}
	return parsedDate.Format(deadlineDateLayout) + "T" + parsedClock.Format(deadlineClockLayout), nil
}

// splitDeadline decomposes a combined deadline value back into the date and
// time fields, for pages that round-trip only the combined value (the review
// step's hidden field). It accepts both "2006-01-02T15:04" — read as wall clock
// in loc — and RFC3339, which is absolute and is shown in loc. It returns two
// empty strings for an empty or unparsable value.
func splitDeadline(raw string, loc *time.Location) (date, clock string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if t, err := time.ParseInLocation(deadlineValueLayout, raw, loc); err == nil {
		return t.Format(deadlineDateLayout), t.Format(deadlineClockLayout)
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		local := t.In(loc)
		return local.Format(deadlineDateLayout), local.Format(deadlineClockLayout)
	}
	return "", ""
}

// deadlineFields is the date + time pair shared by the wizard's step 1 and the
// stats panel's deadline form.
type deadlineFields struct {
	Date  string // "YYYY-MM-DD", empty = no deadline
	Time  string // "HH:MM" 24-hour, empty = no deadline
	Times []deadlineTimeOption
}

// deadlineFieldsFor prepares the pair for rendering from the two submitted
// values; the option list carries the selection.
func deadlineFieldsFor(date, clock string) deadlineFields {
	return deadlineFields{
		Date:  date,
		Time:  clock,
		Times: deadlineTimeOptions(clock),
	}
}
