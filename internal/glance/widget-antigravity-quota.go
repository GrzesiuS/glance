package glance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var antigravityQuotaWidgetTemplate = mustParseTemplate("antigravity-quota.html", "widget-base.html")

type antigravityQuotaWidget struct {
	widgetBase `yaml:",inline"`

	DaemonPath    string             `yaml:"daemon-path"`
	Host          string             `yaml:"host"`
	Groups        []antigravityGroup `yaml:"-"`
	DaemonVersion string             `yaml:"-"`
}

type antigravityGroup struct {
	ID          string
	DisplayName string
	Badge       string
	Description string
	Buckets     []antigravityBucket
	FiveHour    *antigravityBucket
	Weekly      *antigravityBucket
}

type antigravityBucket struct {
	BucketID    string
	DisplayName string
	Description string
	Window      string
	Percent     int
	Remaining   float64
	Consumed    int
	ResetIn     string
	ResetTime   time.Time
	ResetEpoch  int64
	ResetDatePL string
	Hours       int
	Minutes     int
	Seconds     int
	Days        int
	StatusClass string
}

type hubInfo struct {
	PID       int    `json:"pid"`
	HTTPPort  int    `json:"httpPort"`
	HTTPSPort int    `json:"httpsPort"`
	LSVersion string `json:"lsVersion"`
	CSRFToken string `json:"csrfToken"`
}

type quotaSummaryResponse struct {
	Response struct {
		Groups []struct {
			DisplayName string `json:"displayName"`
			Description string `json:"description"`
			Buckets     []struct {
				BucketID          string  `json:"bucketId"`
				DisplayName       string  `json:"displayName"`
				Description       string  `json:"description"`
				Window            string  `json:"window"`
				RemainingFraction float64 `json:"remainingFraction"`
				ResetTime         string  `json:"resetTime"`
			} `json:"buckets"`
		} `json:"groups"`
		Description string `json:"description"`
	} `json:"response"`
}

func (widget *antigravityQuotaWidget) initialize() error {
	widget.withTitle("Antigravity Quota").withCacheDuration(30 * time.Second)
	return nil
}

func (widget *antigravityQuotaWidget) SparkyAssetURL() string {
	return fmt.Sprintf("/static/%s/images/sparky-base.png", staticFSHash)
}

func (widget *antigravityQuotaWidget) update(ctx context.Context) {
	info, err := findHubInfo(widget.DaemonPath)
	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	if info.LSVersion != "" {
		widget.DaemonVersion = info.LSVersion
	}

	summary, err := fetchQuotaSummary(ctx, widget.Host, info.HTTPPort, info.CSRFToken)
	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	var groups []antigravityGroup
	for _, g := range summary.Response.Groups {
		group := antigravityGroup{
			DisplayName: g.DisplayName,
			Description: g.Description,
		}

		lowerName := strings.ToLower(g.DisplayName)
		if strings.Contains(lowerName, "gemini") {
			group.ID = "gemini"
			group.Badge = "Flash · Pro"
		} else if strings.Contains(lowerName, "claude") || strings.Contains(lowerName, "gpt") {
			group.ID = "claude"
			group.Badge = "Sonnet · Opus · GPT"
		} else {
			group.ID = strings.ReplaceAll(lowerName, " ", "-")
			group.Badge = "Model"
		}

		for _, b := range g.Buckets {
			pct := int(math.Round(b.RemainingFraction * 100))
			if pct > 100 {
				pct = 100
			} else if pct < 0 {
				pct = 0
			}

			var tReset time.Time
			var resetEpoch int64
			var resetDatePL string
			var hours, mins, secs, days int
			if b.ResetTime != "" {
				tReset, _ = time.Parse(time.RFC3339, b.ResetTime)
				if !tReset.IsZero() {
					resetEpoch = tReset.UnixMilli()
					resetDatePL = formatResetDatePL(tReset)
					diff := time.Until(tReset)
					if diff > 0 {
						days = int(diff.Hours()) / 24
						hours = int(diff.Hours()) % 24
						mins = int(diff.Minutes()) % 60
						secs = int(diff.Seconds()) % 60
					}
				}
			}

			resetIn := formatResetTime(b.ResetTime)

			statusClass := "status-ok"
			if pct < 20 {
				statusClass = "status-crit"
			} else if pct < 50 {
				statusClass = "status-warn"
			}

			dName := b.DisplayName
			is5h := strings.EqualFold(b.Window, "5h") || strings.Contains(strings.ToLower(dName), "five hour") || strings.Contains(b.BucketID, "5h")
			isWeekly := strings.EqualFold(b.Window, "weekly") || strings.Contains(strings.ToLower(dName), "weekly") || strings.Contains(b.BucketID, "weekly")

			if is5h {
				dName = "Limit 5-godzinny"
			} else if isWeekly {
				dName = "Limit tygodniowy"
			}

			bucket := antigravityBucket{
				BucketID:    b.BucketID,
				DisplayName: dName,
				Description: b.Description,
				Window:      b.Window,
				Percent:     pct,
				Remaining:   b.RemainingFraction,
				Consumed:    100 - pct,
				ResetIn:     resetIn,
				ResetTime:   tReset,
				ResetEpoch:  resetEpoch,
				ResetDatePL: resetDatePL,
				Hours:       hours,
				Minutes:     mins,
				Seconds:     secs,
				Days:        days,
				StatusClass: statusClass,
			}
			group.Buckets = append(group.Buckets, bucket)

			if is5h {
				bucketCopy := bucket
				group.FiveHour = &bucketCopy
			} else if isWeekly {
				bucketCopy := bucket
				group.Weekly = &bucketCopy
			}
		}

		if group.FiveHour == nil && len(group.Buckets) > 0 {
			bucketCopy := group.Buckets[0]
			group.FiveHour = &bucketCopy
		}
		if group.Weekly == nil && len(group.Buckets) > 1 {
			bucketCopy := group.Buckets[1]
			group.Weekly = &bucketCopy
		}

		groups = append(groups, group)
	}

	widget.Groups = groups
}

func (widget *antigravityQuotaWidget) Render() template.HTML {
	return widget.renderTemplate(widget, antigravityQuotaWidgetTemplate)
}

func findHubInfo(daemonDir string) (*hubInfo, error) {
	candidates := []string{daemonDir, "/app/daemon", "/root/.gemini/antigravity/daemon"}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "hub_") && strings.HasSuffix(e.Name(), ".json") {
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					continue
				}
				var info hubInfo
				if err := json.Unmarshal(data, &info); err == nil && info.HTTPPort > 0 {
					return &info, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("nie znaleziono aktywnego pliku hub_*.json Antigravity")
}

func fetchQuotaSummary(ctx context.Context, customHost string, port int, csrfToken string) (*quotaSummaryResponse, error) {
	hosts := []string{customHost}
	if customHost == "" || customHost == "http://127.0.0.1" {
		hosts = []string{"http://127.0.0.1", "http://host.docker.internal"}
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
	}

	var lastErr error
	for _, h := range hosts {
		if h == "" {
			continue
		}
		if !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://") {
			h = "http://" + h
		}
		url := fmt.Sprintf("%s:%d/exa.language_server_pb.LanguageServerService/RetrieveUserQuotaSummary", h, port)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader([]byte("{}")))
		if err != nil {
			lastErr = err
			continue
		}

		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Codeium-Csrf-Token", csrfToken)

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			lastErr = fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
			continue
		}

		var summary quotaSummaryResponse
		if err := json.NewDecoder(resp.Body).Decode(&summary); err != nil {
			lastErr = err
			continue
		}

		return &summary, nil
	}

	return nil, fmt.Errorf("błąd pobierania danych quoty: %w", lastErr)
}

func formatResetDatePL(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err == nil {
		t = t.In(loc)
	}

	days := []string{"ndz.", "pon.", "wt.", "śr.", "czw.", "pt.", "sob."}
	months := []string{"", "sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}

	dayOfWeek := days[t.Weekday()]
	monthName := months[t.Month()]

	return fmt.Sprintf("%s, %d %s o %02d:%02d", dayOfWeek, t.Day(), monthName, t.Hour(), t.Minute())
}

func formatResetTime(resetStr string) string {
	if resetStr == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, resetStr)
	if err != nil {
		return ""
	}
	diff := time.Until(t)
	if diff <= 0 {
		return "odnowiono"
	}

	days := int(diff.Hours()) / 24
	hours := int(diff.Hours()) % 24
	mins := int(diff.Minutes()) % 60

	if days > 0 {
		if hours > 0 {
			return fmt.Sprintf("za %dd %dh", days, hours)
		}
		return fmt.Sprintf("za %dd", days)
	}
	if hours > 0 {
		if mins > 0 {
			return fmt.Sprintf("za %dh %dm", hours, mins)
		}
		return fmt.Sprintf("za %dh", hours)
	}
	return fmt.Sprintf("za %dm", max(1, mins))
}
