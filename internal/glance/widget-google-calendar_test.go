package glance

import (
	"testing"
	"time"
)

func TestParseICalEventsTodayAndTomorrow(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}

	todayStart := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	tomorrowStart := todayStart.AddDate(0, 0, 1)
	dayAfterTomorrow := todayStart.AddDate(0, 0, 2)

	sampleICS := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ev-today-1\r\n" +
		"DTSTART;TZID=Europe/Warsaw:20261201T093000\r\n" +
		"DTEND;TZID=Europe/Warsaw:20261201T103000\r\n" +
		"SUMMARY:Spotkanie\\, zespół\r\n" +
		"LOCATION:Biuro\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ev-tomorrow-allday\r\n" +
		"DTSTART;VALUE=DATE:20261202\r\n" +
		"DTEND;VALUE=DATE:20261203\r\n" +
		"SUMMARY:Urlop\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ev-recurring-daily\r\n" +
		"DTSTART;TZID=Europe/Warsaw:20261130T080000\r\n" +
		"DTEND;TZID=Europe/Warsaw:20261130T081500\r\n" +
		"RRULE:FREQ=DAILY;COUNT=5\r\n" +
		"SUMMARY:Daily Standup\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ev-cancelled\r\n" +
		"DTSTART;TZID=Europe/Warsaw:20261201T150000\r\n" +
		"DTEND;TZID=Europe/Warsaw:20261201T160000\r\n" +
		"STATUS:CANCELLED\r\n" +
		"SUMMARY:Odwołane\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	events := parseICalEvents(sampleICS, loc, todayStart, dayAfterTomorrow, "Główny", "#4285f4")

	var todayEvents, tomorrowEvents []googleCalendarEvent
	for _, ev := range events {
		if eventOverlapsRange(ev, todayStart, tomorrowStart) {
			todayEvents = append(todayEvents, formatEventForDay(ev, todayStart, tomorrowStart))
		}
		if eventOverlapsRange(ev, tomorrowStart, dayAfterTomorrow) {
			tomorrowEvents = append(tomorrowEvents, formatEventForDay(ev, tomorrowStart, dayAfterTomorrow))
		}
	}
	sortCalendarEvents(todayEvents)
	sortCalendarEvents(tomorrowEvents)

	if len(todayEvents) != 2 {
		t.Fatalf("expected 2 today events, got %d: %+v", len(todayEvents), todayEvents)
	}
	if todayEvents[0].Title != "Daily Standup" || todayEvents[0].TimeLabel != "08:00–08:15" {
		t.Errorf("unexpected first today event: %+v", todayEvents[0])
	}
	if todayEvents[1].Title != "Spotkanie, zespół" || todayEvents[1].TimeLabel != "09:30–10:30" {
		t.Errorf("unexpected second today event: %+v", todayEvents[1])
	}

	if len(tomorrowEvents) != 2 {
		t.Fatalf("expected 2 tomorrow events, got %d: %+v", len(tomorrowEvents), tomorrowEvents)
	}
	if tomorrowEvents[0].Title != "Urlop" || !tomorrowEvents[0].AllDay || tomorrowEvents[0].TimeLabel != "Cały dzień" {
		t.Errorf("expected all-day event first tomorrow, got: %+v", tomorrowEvents[0])
	}
	if tomorrowEvents[1].Title != "Daily Standup" {
		t.Errorf("expected Daily Standup second tomorrow, got: %+v", tomorrowEvents[1])
	}
}
