package catalog

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var Beijing = time.FixedZone("北京时间", 8*60*60)

type Item struct {
	ID                 string    `json:"id"`
	Title              string    `json:"title"`
	Date               string    `json:"scheduled_display,omitempty"`
	RawDate            string    `json:"schedule_source_text,omitempty"`
	Page               string    `json:"page_url,omitempty"`
	Poster             string    `json:"poster_url,omitempty"`
	Backdrop           string    `json:"backdrop_url,omitempty"`
	Fallback           string    `json:"poster_fallback_url,omitempty"`
	Movie              bool      `json:"movie,omitempty"`
	MovieHistory       bool      `json:"movie_schedule_history,omitempty"`
	MovieRescheduled   bool      `json:"movie_rescheduled,omitempty"`
	ReplacementDate    string    `json:"replacement_date,omitempty"`
	Cast               []string  `json:"cast,omitempty"`
	Directors          []string  `json:"directors,omitempty"`
	FilmAccess         string    `json:"film_access,omitempty"`
	VerifiedPage       string    `json:"verified_page,omitempty"`
	DigitalDate        string    `json:"digital_date,omitempty"`
	VerificationFailed bool      `json:"verification_failed,omitempty"`
	EvidenceStale      bool      `json:"evidence_stale,omitempty"`
	ExcludedDrama      bool      `json:"excluded_drama,omitempty"`
	ShowInfo           string    `json:"show_info,omitempty"`
	ScreeningDay       string    `json:"screening_day,omitempty"`
	TMDBID             int64     `json:"tmdb_id,omitempty"`
	TMDBPosterPath     string    `json:"tmdb_poster_path,omitempty"`
	Episodes           []Episode `json:"episodes,omitempty"`
	SeasonEpisodes     []Episode `json:"season_episodes,omitempty"`
	Season             int       `json:"season,omitempty"`
	Platforms          []string  `json:"platforms,omitempty"`
	Region             string    `json:"region,omitempty"`
	Popularity         float64   `json:"popularity,omitempty"`
	Overview           string    `json:"overview,omitempty"`
	VoteAverage        float64   `json:"vote_average,omitempty"`
	Year               int       `json:"year,omitempty"`
	Genres             []string  `json:"genres,omitempty"`
	TotalEpisodes      int       `json:"total_episodes,omitempty"`

	CastDetails []CastMember `json:"cast_details,omitempty"`
}

type CastMember struct {
	PersonID int64  `json:"person_id,omitempty"`
	Name     string `json:"name"`
	Role     string `json:"role,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
}

type Episode struct {
	Number      int
	Access      string
	Day         string
	Name        string  `json:",omitempty"`
	Overview    string  `json:",omitempty"`
	Runtime     int     `json:",omitempty"`
	AccessOnDay *string `json:",omitempty"`
	Archived    bool    `json:",omitempty"`
	Observed    bool    `json:",omitempty"`
	VideoKey    string  `json:",omitempty"`
	CheckedAt   int64   `json:",omitempty"`
	LastSeen    int64   `json:",omitempty"`
}

func (item Item) CastNames() []string {
	var names []string
	// TMDB schedule feeds store each actor's localized and original names as a pair.
	paired := item.TMDBID > 0 && strings.HasPrefix(item.ID, "tv/") && len(item.Cast)%2 == 0
	for i := 0; i < len(item.Cast); i++ {
		name := strings.TrimSpace(item.Cast[i])
		if paired {
			i++
			if name == "" {
				name = strings.TrimSpace(item.Cast[i])
			}
		}
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func NonLongDrama(category string) bool {
	switch strings.TrimSpace(category) {
	case "短剧", "微剧", "微短剧", "短剧集", "网络微短剧", "横屏短剧", "竖屏短剧", "漫剧", "动画", "动漫", "少儿", "AI剧", "AI短剧", "AI漫剧":
		return true
	default:
		return false
	}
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

// TimelineDate uses the nearest calendar year only to sort month/day labels.
// The original precision is retained in the visible heading and on the card.
func TimelineDate(label string, reference time.Time) (day time.Time, heading string, minute int) {
	date, parts := parseDate(label)
	if date.IsZero() {
		return time.Time{}, "", 0
	}
	day = date
	if parts[2] == "" {
		ref := reference.In(Beijing)
		best := time.Duration(1<<63 - 1)
		for year := ref.Year() - 2; year <= ref.Year()+2; year++ {
			candidate := time.Date(year, date.Month(), date.Day(), 0, 0, 0, 0, Beijing)
			if candidate.Month() != date.Month() {
				continue
			}
			distance := ref.Sub(candidate).Abs()
			if distance < best {
				day, best = candidate, distance
			}
		}
	}
	minute = 24 * 60
	if clock, err := time.Parse("15:04", parts[5]); err == nil {
		minute = clock.Hour()*60 + clock.Minute()
	}
	return day, parts[1] + day.Format("1月2日"), minute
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
