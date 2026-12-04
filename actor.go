package main

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

var actorTemplate = template.Must(template.New("actor.html").Funcs(homeFuncs).ParseFS(assets, "web/actor.html"))
var instagramHandle = regexp.MustCompile(`^[a-zA-Z0-9_.]{1,30}$`)

type actorView struct {
	Name, Portrait, BackURL, Error string
	BioPreview, BioMore            string
	Instagram                      string
	EmbyReady                      bool
	PosterColumns                  [][]actorWallPoster
	Works                          []actorWork
}

type actorWork struct {
	Title, Kind, Role, Poster, URL string
	Date, Year, Month, Rating      string
	PanURL                         string
	InLibrary                      bool
	wallPoster                     actorWallPoster
	popularity                     float64
}

type actorWallPoster struct {
	Original, Fallback string
}

func actorReturnURL(raw string) string {
	path, err := url.Parse(raw)
	if err != nil || path.Path != "/" || path.Host != "" || path.Scheme != "" || path.User != nil {
		return "/"
	}
	return path.RequestURI()
}

func actorPageHandler(client *tmdb.Client, webDir string, em *embyManager, config *configStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
		if err != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		view := actorView{BackURL: actorReturnURL(r.URL.Query().Get("from"))}
		status := http.StatusOK
		if client == nil || !client.HasToken() {
			status, view.Error = http.StatusServiceUnavailable, "需在设置中连接 TMDB 才能查看演员资料。"
		} else if profile, err := client.Person(r.Context(), id); err != nil {
			status, view.Error = http.StatusBadGateway, "暂时无法读取演员资料，请稍后再试。"
		} else {
			view = buildActorView(profile, view.BackURL, em.State(r.Context()).Index, config.EffectiveFanartKeys().Configured())
		}
		tpl := actorTemplate
		if webDir != "" {
			tpl, err = template.New("actor.html").Funcs(makeHomeFuncs(webDir, config)).ParseFiles(filepath.Join(webDir, "actor.html"))
			if err != nil {
				http.Error(w, "actor page unavailable", http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-store")
		w.WriteHeader(status)
		_ = tpl.Execute(w, view)
	}
}

func buildActorView(profile tmdb.PersonProfile, backURL string, library *embyIndex, fanartEnabled bool) actorView {
	view := actorView{
		Name:      profile.Name,
		Portrait:  posterProxyURL(profile.PortraitURL(), false),
		BackURL:   backURL,
		EmbyReady: library != nil,
	}
	if instagramHandle.MatchString(profile.Instagram) {
		view.Instagram = profile.Instagram
	}
	bio := []rune(profile.Biography)
	if len(bio) > 70 {
		end := 70
		for i := end - 1; i >= 40; i-- {
			if strings.ContainsRune("。！？.!?\n", bio[i]) {
				end = i + 1
				break
			}
		}
		view.BioPreview = strings.TrimSpace(string(bio[:end]))
		view.BioMore = strings.TrimSpace(string(bio[end:]))
	} else {
		view.BioPreview = profile.Biography
	}

	byWork := make(map[string]int)
	for _, credit := range profile.Works {
		if credit.ID < 1 || credit.Adult || (credit.MediaType != "movie" && credit.MediaType != "tv") {
			continue
		}
		isMovie := credit.MediaType == "movie"
		title, kind, date := credit.Title, "电影", credit.ReleaseDate
		if !isMovie {
			title, kind, date = credit.Name, "剧集", credit.FirstAirDate
		}
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		role := strings.TrimSpace(credit.Character)
		key := credit.MediaType + ":" + strconv.FormatInt(credit.ID, 10)
		if ix, exists := byWork[key]; exists {
			work := &view.Works[ix]
			if role != "" && !slices.Contains(strings.Split(work.Role, " / "), role) {
				work.Role = strings.TrimPrefix(work.Role+" / "+role, " / ")
			}
			continue
		}
		path := "/?work=" + url.QueryEscape(key)
		if isMovie {
			path += "&tab=movies"
		}
		poster := (tmdb.Artwork{ID: credit.ID, Path: credit.PosterPath}).URL()
		work := actorWork{
			Title:  title,
			Kind:   kind,
			Role:   role,
			Poster: posterProxyURL(poster, true),
			URL:    path,
			PanURL: buildSearchPanHref(isMovie, credit.ID, title),
			Year:   "待定",
			wallPoster: actorWallPoster{
				Original: posterProxyURL(strings.Replace(poster, "/t/p/w780/", "/t/p/original/", 1), false),
				Fallback: posterProxyURL(poster, false),
			},
			popularity: credit.Popularity,
		}
		if isMovie && fanartEnabled {
			work.Poster = fanartMovieURL(credit.ID, work.Poster)
			if poster != "" {
				work.wallPoster.Original = fanartMovieURL(credit.ID, work.wallPoster.Original)
				work.wallPoster.Fallback = fanartMovieURL(credit.ID, work.wallPoster.Fallback)
			}
		}
		if library != nil {
			_, work.InLibrary = library.byTMDB[embyItemKey{tmdbID: credit.ID, isMovie: isMovie}]
		}
		if day, err := time.Parse(time.DateOnly, date); err == nil {
			work.Date = date
			work.Year = strconv.Itoa(day.Year())
			work.Month = strconv.Itoa(int(day.Month())) + "月"
		}
		if credit.VoteCount > 0 && credit.VoteAverage > 0 {
			work.Rating = strconv.FormatFloat(credit.VoteAverage, 'f', 1, 64)
		}
		byWork[key] = len(view.Works)
		view.Works = append(view.Works, work)
	}
	slices.SortStableFunc(view.Works, func(a, b actorWork) int {
		return strings.Compare(b.Date, a.Date)
	})
	featured := slices.Clone(view.Works)
	playedCharacter := func(work actorWork) bool {
		return work.Role != "" && !strings.Contains(strings.ToLower(work.Role), "self") && !strings.Contains(work.Role, "嘉宾")
	}
	slices.SortStableFunc(featured, func(a, b actorWork) int {
		if aRole, bRole := playedCharacter(a), playedCharacter(b); aRole != bRole {
			if aRole {
				return -1
			}
			return 1
		}
		if a.popularity > b.popularity {
			return -1
		}
		if a.popularity < b.popularity {
			return 1
		}
		return 0
	})
	const columns, postersPerColumn, maxPosters = 14, 6, 20
	var posters []actorWallPoster
	for _, work := range featured {
		if work.wallPoster.Original == "" || slices.Contains(posters, work.wallPoster) {
			continue
		}
		posters = append(posters, work.wallPoster)
		if len(posters) == maxPosters {
			break
		}
	}
	if len(posters) > 0 {
		for column := range columns {
			var lane []actorWallPoster
			for row := range postersPerColumn {
				lane = append(lane, posters[(row*columns+column)%len(posters)])
			}
			view.PosterColumns = append(view.PosterColumns, lane)
		}
	}
	return view
}

type actorEpisodeCheck struct {
	Season         int    `json:"season,omitempty"`
	Seasons        []int  `json:"seasons,omitempty"`
	Summary        string `json:"summary"`
	Missing        string `json:"missing,omitempty"`
	MissingNumbers []int  `json:"missing_numbers,omitempty"`
	EmbyItemID     string `json:"emby_item_id,omitempty"`
}

func actorEpisodeCheckHandler(client *tmdb.Client, em *embyManager, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reply := func(status int, summary string) {
			writeJSONResponse(w, status, actorEpisodeCheck{Summary: summary})
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			reply(http.StatusBadRequest, "剧集编号无效。")
			return
		}
		season := 0
		if raw := r.URL.Query().Get("season"); raw != "" {
			season, err = strconv.Atoi(raw)
			if err != nil || season < 1 {
				reply(http.StatusBadRequest, "季数无效。")
				return
			}
		}
		ctx := r.Context()
		state := em.State(ctx)
		if !state.Configured {
			reply(http.StatusOK, "连接 Emby 后可检测缺集。")
			return
		}
		if state.Index == nil {
			reply(http.StatusOK, "Emby 片库尚未同步，请稍后检测。")
			return
		}
		item, inLibrary := state.Index.byTMDB[embyItemKey{tmdbID: id}]
		if !inLibrary {
			reply(http.StatusOK, "整部剧未在 Emby 片库中找到。")
			return
		}
		if client == nil || !client.HasToken() {
			reply(http.StatusOK, "连接 TMDB 后可对比分集排期。")
			return
		}
		seasons, lastAired, err := client.TVSeasons(ctx, id)
		if err != nil {
			reply(http.StatusBadGateway, "暂时无法读取分季信息，请重试。")
			return
		}
		if len(seasons) == 0 {
			reply(http.StatusOK, "暂无可检测的分季资料。")
			return
		}
		if season == 0 {
			season = seasons[0]
			if slices.Contains(seasons, lastAired) {
				season = lastAired
			}
		} else if !slices.Contains(seasons, season) {
			reply(http.StatusBadRequest, "没有该季的分集资料。")
			return
		}
		schedule, err := client.TVSeasonEpisodes(ctx, id, season)
		if err != nil {
			reply(http.StatusBadGateway, "暂时无法读取本季分集排期，请重试。")
			return
		}
		episodes := em.RefreshSeriesEpisodes(ctx, item.ID)
		if episodes == nil {
			reply(http.StatusBadGateway, "暂时无法读取 Emby 分集，请重试。")
			return
		}
		have := map[int]bool{}
		for _, ep := range episodes {
			if ep.Season == season && ep.Episode > 0 {
				have[ep.Episode] = true
			}
		}
		today := now().In(catalog.Beijing).Format(time.DateOnly)
		upcoming := map[int]bool{}
		for _, ep := range schedule {
			if ep.Day >= today && !have[ep.Number] {
				upcoming[ep.Number] = true
			}
		}
		missing := missingAiredEpisodeNumbers(schedule, 1, have, today)
		missing = slices.DeleteFunc(missing, func(number int) bool { return upcoming[number] })
		summary := fmt.Sprintf("第 %d 季 · 已入库 %d 集", season, len(have))
		switch {
		case len(missing) > 0:
			summary += fmt.Sprintf(" · 缺 %d 集", len(missing))
		case len(have) == 0:
			summary += " · 暂无可核对的已播集"
		default:
			summary += " · 未发现缺集"
		}
		if len(upcoming) > 0 {
			summary += fmt.Sprintf(" · 待播 %d 集", len(upcoming))
		}
		writeJSONResponse(w, http.StatusOK, actorEpisodeCheck{
			Season: season, Seasons: seasons, Summary: summary,
			Missing: episodeRange(missing), MissingNumbers: missing, EmbyItemID: item.ID,
		})
	}
}
