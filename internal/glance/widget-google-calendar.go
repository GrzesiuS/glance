package glance

import (
	"bufio"
	"context"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

var googleCalendarWidgetTemplate = mustParseTemplate("google-calendar.html", "widget-base.html")

type googleCalendarSource struct {
	URL   string `yaml:"url"`
	Name  string `yaml:"name"`
	Color string `yaml:"color"`
}

type googleCalendarWidget struct {
	widgetBase `yaml:",inline"`

	ICalURL           string                 `yaml:"ical-url"`
	Calendars         []googleCalendarSource `yaml:"calendars"`
	Timezone          string                 `yaml:"timezone"`
	TodayDateLabel    string                 `yaml:"-"`
	TomorrowDateLabel string                 `yaml:"-"`
	TodayEvents       []googleCalendarEvent  `yaml:"-"`
	TomorrowEvents    []googleCalendarEvent  `yaml:"-"`
	NotConfigured     bool                   `yaml:"-"`
}

type googleCalendarEvent struct {
	Title        string
	Location     string
	CalendarName string
	Color        string
	AllDay       bool
	TimeLabel    string
	Start        time.Time
	End          time.Time
}

func (widget *googleCalendarWidget) initialize() error {
	widget.withTitle("Kalendarz Google").withCacheDuration(10 * time.Minute)
	if widget.Timezone == "" {
		widget.Timezone = "Europe/Warsaw"
	}
	return nil
}

func (widget *googleCalendarWidget) update(ctx context.Context) {
	loc, err := time.LoadLocation(widget.Timezone)
	if err != nil {
		loc = time.Local
	}

	now := time.Now().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrowStart := todayStart.AddDate(0, 0, 1)
	dayAfterTomorrow := todayStart.AddDate(0, 0, 2)

	widget.TodayDateLabel = formatPolishShortDate(todayStart)
	widget.TomorrowDateLabel = formatPolishShortDate(tomorrowStart)

	sources := widget.collectSources()
	if len(sources) == 0 {
		widget.NotConfigured = true
		widget.TodayEvents = nil
		widget.TomorrowEvents = nil
		widget.withError(nil)
		return
	}
	widget.NotConfigured = false

	client := &http.Client{Timeout: 10 * time.Second}
	var allEvents []googleCalendarEvent
	var fetchErr error

	for _, src := range sources {
		body, err := fetchICalFeed(ctx, client, src.URL)
		if err != nil {
			fetchErr = err
			continue
		}
		events := parseICalEvents(body, loc, todayStart, dayAfterTomorrow, src.Name, src.Color)
		allEvents = append(allEvents, events...)
	}

	if len(allEvents) == 0 && fetchErr != nil {
		if !widget.canContinueUpdateAfterHandlingErr(fetchErr) {
			return
		}
	} else if !widget.canContinueUpdateAfterHandlingErr(nil) {
		return
	}

	var todayEvents, tomorrowEvents []googleCalendarEvent
	for _, ev := range allEvents {
		if eventOverlapsRange(ev, todayStart, tomorrowStart) {
			todayEvents = append(todayEvents, formatEventForDay(ev, todayStart, tomorrowStart))
		}
		if eventOverlapsRange(ev, tomorrowStart, dayAfterTomorrow) {
			tomorrowEvents = append(tomorrowEvents, formatEventForDay(ev, tomorrowStart, dayAfterTomorrow))
		}
	}

	sortCalendarEvents(todayEvents)
	sortCalendarEvents(tomorrowEvents)

	widget.TodayEvents = todayEvents
	widget.TomorrowEvents = tomorrowEvents
}

func (widget *googleCalendarWidget) Render() template.HTML {
	return widget.renderTemplate(widget, googleCalendarWidgetTemplate)
}

func (widget *googleCalendarWidget) collectSources() []googleCalendarSource {
	var sources []googleCalendarSource
	if url := strings.TrimSpace(widget.ICalURL); url != "" && !strings.HasPrefix(url, "${") {
		sources = append(sources, googleCalendarSource{URL: url})
	}
	for _, c := range widget.Calendars {
		url := strings.TrimSpace(c.URL)
		if url != "" && !strings.HasPrefix(url, "${") {
			sources = append(sources, googleCalendarSource{
				URL:   url,
				Name:  c.Name,
				Color: c.Color,
			})
		}
	}
	return sources
}

func fetchICalFeed(ctx context.Context, client *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("nieprawidłowy adres kalendarza: %w", err)
	}
	req.Header.Set("User-Agent", "Glance-GoogleCalendar/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("błąd pobierania kalendarza: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("błąd pobierania kalendarza: status HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return "", fmt.Errorf("błąd odczytu kalendarza: %w", err)
	}
	return string(data), nil
}

func formatPolishShortDate(t time.Time) string {
	days := []string{"ndz.", "pon.", "wt.", "śr.", "czw.", "pt.", "sob."}
	months := []string{"", "sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}
	return fmt.Sprintf("%s, %d %s", days[t.Weekday()], t.Day(), months[t.Month()])
}

func eventOverlapsRange(ev googleCalendarEvent, rangeStart, rangeEnd time.Time) bool {
	if ev.End.Equal(ev.Start) {
		return !ev.Start.Before(rangeStart) && ev.Start.Before(rangeEnd)
	}
	return ev.Start.Before(rangeEnd) && ev.End.After(rangeStart)
}

func formatEventForDay(ev googleCalendarEvent, dayStart, dayEnd time.Time) googleCalendarEvent {
	copyEv := ev
	if ev.AllDay || (!ev.Start.After(dayStart) && !ev.End.Before(dayEnd)) {
		copyEv.AllDay = true
		copyEv.TimeLabel = "Cały dzień"
		return copyEv
	}

	if ev.Start.Before(dayStart) {
		copyEv.TimeLabel = "do " + ev.End.Format("15:04")
	} else if ev.End.After(dayEnd) {
		copyEv.TimeLabel = "od " + ev.Start.Format("15:04")
	} else if ev.End.Equal(ev.Start) {
		copyEv.TimeLabel = ev.Start.Format("15:04")
	} else {
		copyEv.TimeLabel = ev.Start.Format("15:04") + "–" + ev.End.Format("15:04")
	}
	return copyEv
}

func sortCalendarEvents(events []googleCalendarEvent) {
	sort.Slice(events, func(i, j int) bool {
		if events[i].AllDay != events[j].AllDay {
			return events[i].AllDay
		}
		if !events[i].Start.Equal(events[j].Start) {
			return events[i].Start.Before(events[j].Start)
		}
		return events[i].Title < events[j].Title
	})
}

type rawVEvent struct {
	uid          string
	summary      string
	location     string
	status       string
	start        time.Time
	end          time.Time
	hasEnd       bool
	duration     time.Duration
	allDay       bool
	rrule        string
	exdates      []time.Time
	recurrenceID *time.Time
}

func parseICalEvents(ics string, loc *time.Location, windowStart, windowEnd time.Time, calName, color string) []googleCalendarEvent {
	lines := unfoldICalLines(ics)

	var rawEvents []rawVEvent
	var cur *rawVEvent

	for _, line := range lines {
		switch {
		case line == "BEGIN:VEVENT":
			cur = &rawVEvent{}
		case line == "END:VEVENT":
			if cur != nil && !cur.start.IsZero() {
				if !cur.hasEnd {
					if cur.duration > 0 {
						cur.end = cur.start.Add(cur.duration)
					} else if cur.allDay {
						cur.end = cur.start.AddDate(0, 0, 1)
					} else {
						cur.end = cur.start
					}
				}
				rawEvents = append(rawEvents, *cur)
			}
			cur = nil
		case cur != nil:
			parseVEventLine(cur, line, loc)
		}
	}

	// Track overridden recurrence instances by UID + recurrence start time
	overrides := make(map[string]map[int64]bool)
	for _, ev := range rawEvents {
		if ev.uid != "" && ev.recurrenceID != nil {
			if overrides[ev.uid] == nil {
				overrides[ev.uid] = make(map[int64]bool)
			}
			overrides[ev.uid][ev.recurrenceID.UTC().Unix()] = true
		}
	}

	var result []googleCalendarEvent
	for _, ev := range rawEvents {
		if strings.EqualFold(ev.status, "CANCELLED") {
			continue
		}
		title := ev.summary
		if title == "" {
			title = "(Bez tytułu)"
		}

		if ev.rrule != "" {
			occurrences := expandRRule(ev, loc, windowStart, windowEnd)
			for _, occ := range occurrences {
				if isExcluded(occ, ev.exdates) {
					continue
				}
				if uidOverrides, ok := overrides[ev.uid]; ok && uidOverrides[occ.UTC().Unix()] {
					continue
				}
				occEnd := occ.Add(ev.end.Sub(ev.start))
				if ev.allDay {
					days := int(ev.end.Sub(ev.start).Hours() / 24)
					if days < 1 {
						days = 1
					}
					occEnd = occ.AddDate(0, 0, days)
				}
				calEv := googleCalendarEvent{
					Title:        title,
					Location:     ev.location,
					CalendarName: calName,
					Color:        color,
					AllDay:       ev.allDay,
					Start:        occ.In(loc),
					End:          occEnd.In(loc),
				}
				if eventOverlapsRange(calEv, windowStart, windowEnd) {
					result = append(result, calEv)
				}
			}
		} else {
			calEv := googleCalendarEvent{
				Title:        title,
				Location:     ev.location,
				CalendarName: calName,
				Color:        color,
				AllDay:       ev.allDay,
				Start:        ev.start.In(loc),
				End:          ev.end.In(loc),
			}
			if eventOverlapsRange(calEv, windowStart, windowEnd) {
				result = append(result, calEv)
			}
		}
	}

	return result
}

func unfoldICalLines(ics string) []string {
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(ics))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && len(lines) > 0 {
			lines[len(lines)-1] += line[1:]
		} else {
			lines = append(lines, line)
		}
	}
	return lines
}

func parseVEventLine(ev *rawVEvent, line string, defaultLoc *time.Location) {
	colonIdx := strings.IndexByte(line, ':')
	if colonIdx < 0 {
		return
	}
	propPart := line[:colonIdx]
	val := line[colonIdx+1:]

	parts := strings.Split(propPart, ";")
	name := strings.ToUpper(parts[0])
	params := make(map[string]string)
	for _, p := range parts[1:] {
		if eq := strings.IndexByte(p, '='); eq > 0 {
			params[strings.ToUpper(p[:eq])] = strings.Trim(p[eq+1:], `"`)
		}
	}

	switch name {
	case "UID":
		ev.uid = val
	case "SUMMARY":
		ev.summary = unescapeICalText(val)
	case "LOCATION":
		ev.location = unescapeICalText(val)
	case "STATUS":
		ev.status = strings.TrimSpace(val)
	case "DTSTART":
		t, allDay, ok := parseICalTime(val, params, defaultLoc)
		if ok {
			ev.start = t
			ev.allDay = allDay
		}
	case "DTEND":
		t, _, ok := parseICalTime(val, params, defaultLoc)
		if ok {
			ev.end = t
			ev.hasEnd = true
		}
	case "DURATION":
		if d, ok := parseICalDuration(val); ok {
			ev.duration = d
		}
	case "RRULE":
		ev.rrule = val
	case "EXDATE":
		for _, item := range strings.Split(val, ",") {
			if t, _, ok := parseICalTime(strings.TrimSpace(item), params, defaultLoc); ok {
				ev.exdates = append(ev.exdates, t)
			}
		}
	case "RECURRENCE-ID":
		if t, _, ok := parseICalTime(val, params, defaultLoc); ok {
			ev.recurrenceID = &t
		}
	}
}

func unescapeICalText(s string) string {
	r := strings.NewReplacer(
		`\n`, " ",
		`\N`, " ",
		`\,`, ",",
		`\;`, ";",
		`\\`, `\`,
	)
	return strings.TrimSpace(r.Replace(s))
}

func parseICalTime(val string, params map[string]string, defaultLoc *time.Location) (time.Time, bool, bool) {
	val = strings.TrimSpace(val)
	if len(val) == 8 && !strings.Contains(val, "T") {
		t, err := time.ParseInLocation("20060102", val, defaultLoc)
		if err != nil {
			return time.Time{}, false, false
		}
		return t, true, true
	}

	if strings.HasSuffix(val, "Z") {
		t, err := time.Parse("20060102T150405Z", val)
		if err != nil {
			return time.Time{}, false, false
		}
		return t.In(defaultLoc), false, true
	}

	loc := defaultLoc
	if tzid, ok := params["TZID"]; ok && tzid != "" {
		if loaded, err := time.LoadLocation(tzid); err == nil {
			loc = loaded
		}
	}

	t, err := time.ParseInLocation("20060102T150405", val, loc)
	if err != nil {
		return time.Time{}, false, false
	}
	return t.In(defaultLoc), false, true
}

func parseICalDuration(val string) (time.Duration, bool) {
	val = strings.TrimSpace(val)
	if !strings.HasPrefix(val, "P") {
		return 0, false
	}
	val = val[1:]
	var total time.Duration
	inTime := false
	numStart := -1
	for i := 0; i < len(val); i++ {
		ch := val[i]
		if ch == 'T' {
			inTime = true
			continue
		}
		if ch >= '0' && ch <= '9' {
			if numStart < 0 {
				numStart = i
			}
			continue
		}
		if numStart >= 0 {
			n, _ := strconv.Atoi(val[numStart:i])
			numStart = -1
			switch ch {
			case 'W':
				total += time.Duration(n) * 7 * 24 * time.Hour
			case 'D':
				total += time.Duration(n) * 24 * time.Hour
			case 'H':
				total += time.Duration(n) * time.Hour
			case 'M':
				if inTime {
					total += time.Duration(n) * time.Minute
				}
			case 'S':
				total += time.Duration(n) * time.Second
			}
		}
	}
	return total, total > 0
}

func isExcluded(occ time.Time, exdates []time.Time) bool {
	for _, ex := range exdates {
		if occ.Equal(ex) {
			return true
		}
		if occ.Year() == ex.Year() && occ.Month() == ex.Month() && occ.Day() == ex.Day() &&
			ex.Hour() == 0 && ex.Minute() == 0 && ex.Second() == 0 {
			return true
		}
	}
	return false
}

func expandRRule(ev rawVEvent, loc *time.Location, windowStart, windowEnd time.Time) []time.Time {
	rules := make(map[string]string)
	for _, part := range strings.Split(ev.rrule, ";") {
		if eq := strings.IndexByte(part, '='); eq > 0 {
			rules[strings.ToUpper(part[:eq])] = strings.ToUpper(part[eq+1:])
		}
	}

	freq := rules["FREQ"]
	if freq == "" {
		return nil
	}

	interval := 1
	if v, err := strconv.Atoi(rules["INTERVAL"]); err == nil && v > 0 {
		interval = v
	}

	maxCount := 0
	if v, err := strconv.Atoi(rules["COUNT"]); err == nil && v > 0 {
		maxCount = v
	}

	var until time.Time
	if u := rules["UNTIL"]; u != "" {
		if t, allDay, ok := parseICalTime(u, nil, loc); ok {
			if allDay {
				until = t.AddDate(0, 0, 1).Add(-time.Second)
			} else {
				until = t
			}
		}
	}

	evDuration := ev.end.Sub(ev.start)
	if evDuration < 0 {
		evDuration = 0
	}
	searchStart := windowStart.Add(-evDuration)

	byDays := parseByDay(rules["BYDAY"])

	var results []time.Time
	count := 0
	cur := ev.start.In(loc)

	const maxIterations = 20000
	for iter := 0; iter < maxIterations; iter++ {
		if !until.IsZero() && cur.After(until) {
			break
		}
		if cur.After(windowEnd) {
			break
		}
		if maxCount > 0 && count >= maxCount {
			break
		}

		switch freq {
		case "DAILY":
			count++
			if !cur.Before(searchStart) && cur.Before(windowEnd) {
				results = append(results, cur)
			}
			cur = cur.AddDate(0, 0, interval)

		case "WEEKLY":
			if len(byDays) > 0 {
				weekStart := cur.AddDate(0, 0, -int(cur.Weekday()))
				for d := 0; d < 7; d++ {
					cand := weekStart.AddDate(0, 0, d)
					if cand.Before(ev.start) {
						continue
					}
					if !until.IsZero() && cand.After(until) {
						return results
					}
					if maxCount > 0 && count >= maxCount {
						return results
					}
					if matchesWeekday(cand.Weekday(), byDays) {
						count++
						if !cand.Before(searchStart) && cand.Before(windowEnd) {
							results = append(results, cand)
						}
					}
				}
				cur = weekStart.AddDate(0, 0, 7*interval)
			} else {
				count++
				if !cur.Before(searchStart) && cur.Before(windowEnd) {
					results = append(results, cur)
				}
				cur = cur.AddDate(0, 0, 7*interval)
			}

		case "MONTHLY":
			count++
			if !cur.Before(searchStart) && cur.Before(windowEnd) {
				results = append(results, cur)
			}
			cur = cur.AddDate(0, interval, 0)

		case "YEARLY":
			count++
			if !cur.Before(searchStart) && cur.Before(windowEnd) {
				results = append(results, cur)
			}
			cur = cur.AddDate(interval, 0, 0)

		default:
			return results
		}
	}

	return results
}

func parseByDay(s string) []time.Weekday {
	if s == "" {
		return nil
	}
	dayMap := map[string]time.Weekday{
		"SU": time.Sunday,
		"MO": time.Monday,
		"TU": time.Tuesday,
		"WE": time.Wednesday,
		"TH": time.Thursday,
		"FR": time.Friday,
		"SA": time.Saturday,
	}
	var out []time.Weekday
	for _, tok := range strings.Split(s, ",") {
		tok = strings.TrimSpace(tok)
		if len(tok) >= 2 {
			code := tok[len(tok)-2:]
			if wd, ok := dayMap[code]; ok {
				out = append(out, wd)
			}
		}
	}
	return out
}

func matchesWeekday(wd time.Weekday, list []time.Weekday) bool {
	for _, item := range list {
		if item == wd {
			return true
		}
	}
	return false
}
