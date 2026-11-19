package catalog

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var Beijing = time.FixedZone("北京时间", 8*60*60)

type Item struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Date     string `json:"scheduled_display,omitempty"`
	RawDate  string `json:"schedule_source_text,omitempty"`
	Page     string `json:"page_url,omitempty"`
	Poster   string `json:"poster_url,omitempty"`
	Fallback string `json:"poster_fallback_url,omitempty"`
}

func TrustedURL(raw, domain string) string {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	if h != domain && !strings.HasSuffix(h, "."+domain) {
		return ""
	}
	return u.String()
}

var schedule = regexp.MustCompile(`^((\d{4})年)?(\d{1,2})月(\d{1,2})日(?:\s*((?:[01]?\d|2[0-3]):[0-5]\d))?(?:\s*(?:上线|开播))?$`)

func DateLabel(raw string) string {
	date, m := parseDate(raw)
	if date.IsZero() {
		return ""
	}
	return strings.TrimSpace(m[1] + m[3] + "月" + m[4] + "日 " + m[5])
}

func parseDate(raw string) (time.Time, []string) {
	m := schedule.FindStringSubmatch(raw)
	if m == nil {
		return time.Time{}, nil
	}
	year := 2000 // Allow Feb 29 when the source does not specify a year.
	if m[2] != "" {
		year, _ = strconv.Atoi(m[2])
	}
	month, _ := strconv.Atoi(m[3])
	day, _ := strconv.Atoi(m[4])
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, Beijing)
	if year == 0 || int(d.Month()) != month || d.Day() != day {
		return time.Time{}, nil
	}
	return d, m
}
