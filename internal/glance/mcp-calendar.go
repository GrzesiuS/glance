package glance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

func mcpCalendarToolsDefinition() []map[string]any {
	return []map[string]any{
		{
			"name":        "calendar_events",
			"description": "Pobiera wydarzenia z Kalendarza Google skonfigurowanego w widgecie Glance (domyślnie dziś i jutro, opcjonalnie tydzień lub własny zakres dat).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"range": map[string]any{
						"type":        "string",
						"enum":        []string{"today", "tomorrow", "today_and_tomorrow", "week", "custom"},
						"description": "Zakres czasu: today, tomorrow, today_and_tomorrow (domyślnie), week (7 dni) lub custom.",
					},
					"from": map[string]any{
						"type":        "string",
						"description": "Opcjonalna data początkowa w formacie YYYY-MM-DD (np. 2026-12-02).",
					},
					"to": map[string]any{
						"type":        "string",
						"description": "Opcjonalna data końcowa włącznie w formacie YYYY-MM-DD (np. 2026-12-09).",
					},
					"days": map[string]any{
						"type":        "integer",
						"description": "Opcjonalna liczba dni do pobrania (1–31), gdy nie podano 'to'.",
					},
				},
			},
		},
		{
			"name":        "calendar_search",
			"description": "Wyszukuje wydarzenia w Kalendarzu Google po słowie kluczowym w tytule lub lokalizacji.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Szukana fraza (np. 'stomatolog', 'spotkanie', 'urlop').",
					},
					"days_back": map[string]any{
						"type":        "integer",
						"description": "Ile dni wstecz przeszukać (domyślnie 7).",
					},
					"days_ahead": map[string]any{
						"type":        "integer",
						"description": "Ile dni w przód przeszukać (domyślnie 90).",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

func (a *application) getCalendarConfig() ([]googleCalendarSource, string) {
	var sources []googleCalendarSource
	seen := make(map[string]bool)
	tz := "Europe/Warsaw"

	a.pagesMu.RLock()
	for _, w := range a.widgetByID {
		if gcal, ok := w.(*googleCalendarWidget); ok {
			if gcal.Timezone != "" {
				tz = gcal.Timezone
			}
			for _, src := range gcal.collectSources() {
				if !seen[src.URL] {
					seen[src.URL] = true
					sources = append(sources, src)
				}
			}
		}
	}
	a.pagesMu.RUnlock()

	if len(sources) == 0 {
		if envURL := strings.TrimSpace(os.Getenv("GOOGLE_CALENDAR_ICS_URL")); envURL != "" {
			sources = append(sources, googleCalendarSource{URL: envURL})
		}
	}

	return sources, tz
}

func (a *application) fetchCalendarEventsForWindow(ctx context.Context, windowStart, windowEnd time.Time) ([]googleCalendarEvent, *time.Location, error) {
	sources, tz := a.getCalendarConfig()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.Local
	}

	if len(sources) == 0 {
		return nil, loc, fmt.Errorf("brak skonfigurowanego adresu iCal (GOOGLE_CALENDAR_ICS_URL)")
	}

	client := &http.Client{Timeout: 10 * time.Second}
	var allEvents []googleCalendarEvent
	var lastErr error

	for _, src := range sources {
		body, err := fetchICalFeed(ctx, client, src.URL)
		if err != nil {
			lastErr = err
			continue
		}
		events := parseICalEvents(body, loc, windowStart, windowEnd, src.Name, src.Color)
		allEvents = append(allEvents, events...)
	}

	if len(allEvents) == 0 && lastErr != nil {
		return nil, loc, lastErr
	}

	return allEvents, loc, nil
}

type mcpCalendarEventDTO struct {
	Date     string `json:"date,omitempty"`
	Title    string `json:"title"`
	Time     string `json:"time"`
	AllDay   bool   `json:"all_day"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Location string `json:"location,omitempty"`
	Calendar string `json:"calendar,omitempty"`
}

func (a *application) executeMCPCalendarEvents(ctx context.Context, rawArgs json.RawMessage) map[string]any {
	var args struct {
		Range string `json:"range"`
		From  string `json:"from"`
		To    string `json:"to"`
		Days  int    `json:"days"`
	}
	_ = json.Unmarshal(rawArgs, &args)

	_, tz := a.getCalendarConfig()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.Local
	}

	now := time.Now().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	var windowStart, windowEnd time.Time

	if args.From != "" {
		parsedFrom, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(args.From), loc)
		if err != nil {
			return mcpTextResult("Nieprawidłowy format daty 'from' (oczekiwano YYYY-MM-DD)", true)
		}
		windowStart = parsedFrom
		if args.To != "" {
			parsedTo, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(args.To), loc)
			if err != nil {
				return mcpTextResult("Nieprawidłowy format daty 'to' (oczekiwano YYYY-MM-DD)", true)
			}
			windowEnd = parsedTo.AddDate(0, 0, 1)
		} else {
			days := args.Days
			if days <= 0 {
				days = 1
			}
			if days > 31 {
				days = 31
			}
			windowEnd = windowStart.AddDate(0, 0, days)
		}
	} else {
		r := strings.ToLower(strings.TrimSpace(args.Range))
		if r == "" {
			if args.Days > 0 {
				r = "custom"
			} else {
				r = "today_and_tomorrow"
			}
		}
		switch r {
		case "today":
			windowStart = todayStart
			windowEnd = todayStart.AddDate(0, 0, 1)
		case "tomorrow":
			windowStart = todayStart.AddDate(0, 0, 1)
			windowEnd = todayStart.AddDate(0, 0, 2)
		case "week":
			windowStart = todayStart
			windowEnd = todayStart.AddDate(0, 0, 7)
		case "custom":
			days := args.Days
			if days <= 0 {
				days = 2
			}
			if days > 31 {
				days = 31
			}
			windowStart = todayStart
			windowEnd = todayStart.AddDate(0, 0, days)
		default: // today_and_tomorrow
			windowStart = todayStart
			windowEnd = todayStart.AddDate(0, 0, 2)
		}
	}

	if !windowEnd.After(windowStart) {
		return mcpTextResult("Data końcowa musi być późniejsza niż początkowa", true)
	}
	if windowEnd.Sub(windowStart) > 31*24*time.Hour {
		windowEnd = windowStart.AddDate(0, 0, 31)
	}

	allEvents, loc, err := a.fetchCalendarEventsForWindow(ctx, windowStart, windowEnd)
	if err != nil {
		return mcpTextResult("Błąd pobierania kalendarza: "+err.Error(), true)
	}

	type dayGroup struct {
		Date   string                `json:"date"`
		Label  string                `json:"label"`
		Events []mcpCalendarEventDTO `json:"events"`
	}

	var days []dayGroup
	total := 0
	for day := windowStart; day.Before(windowEnd); day = day.AddDate(0, 0, 1) {
		nextDay := day.AddDate(0, 0, 1)
		var dayEvs []googleCalendarEvent
		for _, ev := range allEvents {
			if eventOverlapsRange(ev, day, nextDay) {
				dayEvs = append(dayEvs, formatEventForDay(ev, day, nextDay))
			}
		}
		sortCalendarEvents(dayEvs)

		dtos := make([]mcpCalendarEventDTO, 0, len(dayEvs))
		for _, ev := range dayEvs {
			dtos = append(dtos, mcpCalendarEventDTO{
				Title:    ev.Title,
				Time:     ev.TimeLabel,
				AllDay:   ev.AllDay,
				Start:    ev.Start.Format(time.RFC3339),
				End:      ev.End.Format(time.RFC3339),
				Location: ev.Location,
				Calendar: ev.CalendarName,
			})
		}
		total += len(dtos)

		label := formatPolishShortDate(day)
		if day.Equal(todayStart) {
			label = "Dziś (" + label + ")"
		} else if day.Equal(todayStart.AddDate(0, 0, 1)) {
			label = "Jutro (" + label + ")"
		}

		days = append(days, dayGroup{
			Date:   day.Format("2006-01-02"),
			Label:  label,
			Events: dtos,
		})
	}

	data, _ := json.MarshalIndent(map[string]any{
		"timezone":     loc.String(),
		"from":         windowStart.Format("2006-01-02"),
		"to":           windowEnd.AddDate(0, 0, -1).Format("2006-01-02"),
		"total_events": total,
		"days":         days,
	}, "", "  ")
	return mcpTextResult(string(data), false)
}

func (a *application) executeMCPCalendarSearch(ctx context.Context, rawArgs json.RawMessage) map[string]any {
	var args struct {
		Query     string `json:"query"`
		DaysBack  int    `json:"days_back"`
		DaysAhead int    `json:"days_ahead"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcpTextResult("Nieprawidłowe argumenty JSON: "+err.Error(), true)
	}

	query := strings.ToLower(strings.TrimSpace(args.Query))
	if query == "" {
		return mcpTextResult("Parametr 'query' jest wymagany", true)
	}

	daysBack := args.DaysBack
	if daysBack <= 0 {
		daysBack = 7
	}
	if daysBack > 365 {
		daysBack = 365
	}
	daysAhead := args.DaysAhead
	if daysAhead <= 0 {
		daysAhead = 90
	}
	if daysAhead > 365 {
		daysAhead = 365
	}

	_, tz := a.getCalendarConfig()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.Local
	}

	now := time.Now().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	windowStart := todayStart.AddDate(0, 0, -daysBack)
	windowEnd := todayStart.AddDate(0, 0, daysAhead)

	allEvents, _, err := a.fetchCalendarEventsForWindow(ctx, windowStart, windowEnd)
	if err != nil {
		return mcpTextResult("Błąd pobierania kalendarza: "+err.Error(), true)
	}

	var matched []googleCalendarEvent
	for _, ev := range allEvents {
		if strings.Contains(strings.ToLower(ev.Title), query) ||
			strings.Contains(strings.ToLower(ev.Location), query) {
			matched = append(matched, ev)
		}
	}
	sortCalendarEvents(matched)

	dtos := make([]mcpCalendarEventDTO, 0, len(matched))
	for _, ev := range matched {
		dayStart := time.Date(ev.Start.Year(), ev.Start.Month(), ev.Start.Day(), 0, 0, 0, 0, loc)
		formatted := formatEventForDay(ev, dayStart, dayStart.AddDate(0, 0, 1))
		dtos = append(dtos, mcpCalendarEventDTO{
			Date:     ev.Start.Format("2006-01-02"),
			Title:    formatted.Title,
			Time:     formatted.TimeLabel,
			AllDay:   formatted.AllDay,
			Start:    formatted.Start.Format(time.RFC3339),
			End:      formatted.End.Format(time.RFC3339),
			Location: formatted.Location,
			Calendar: formatted.CalendarName,
		})
	}

	data, _ := json.MarshalIndent(map[string]any{
		"query":  args.Query,
		"count":  len(dtos),
		"events": dtos,
	}, "", "  ")
	return mcpTextResult(string(data), false)
}
