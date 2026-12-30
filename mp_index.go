package main

import (
	"strings"

	"github.com/atomjaylee/juhou/internal/moviepilot"
)

type mpSubIndex struct {
	bySeason      map[mpSeasonKey]moviepilot.Subscription
	byTMDB        map[mpTMDBKey]moviepilot.Subscription
	byTitleSeason map[mpTitleKey]moviepilot.Subscription
	byTitle       map[mpTitleAnyKey]moviepilot.Subscription
}

type mpSeasonKey struct {
	tmdbID  int64
	isMovie bool
	season  int
}

type mpTMDBKey struct {
	tmdbID  int64
	isMovie bool
}

type mpTitleKey struct {
	title   string
	isMovie bool
	season  int
}

type mpTitleAnyKey struct {
	title   string
	isMovie bool
}

func normalizeMPTitle(raw string) string {
	return strings.TrimSpace(strings.ToLower(raw))
}

func buildMPSubIndex(subs []moviepilot.Subscription) mpSubIndex {
	idx := mpSubIndex{
		bySeason:      make(map[mpSeasonKey]moviepilot.Subscription, len(subs)),
		byTMDB:        make(map[mpTMDBKey]moviepilot.Subscription, len(subs)),
		byTitleSeason: make(map[mpTitleKey]moviepilot.Subscription, len(subs)),
		byTitle:       make(map[mpTitleAnyKey]moviepilot.Subscription, len(subs)),
	}
	for _, s := range subs {
		isMovie := s.IsMovie()
		if s.TMDBID > 0 {
			sk := mpSeasonKey{tmdbID: s.TMDBID, isMovie: isMovie, season: s.Season}
			if _, exists := idx.bySeason[sk]; !exists {
				idx.bySeason[sk] = s
			}
			if isMovie || s.Season == 0 {
				tk := mpTMDBKey{tmdbID: s.TMDBID, isMovie: isMovie}
				if _, exists := idx.byTMDB[tk]; !exists {
					idx.byTMDB[tk] = s
				}
			}
		}
		if title := normalizeMPTitle(s.Name); title != "" {
			tk := mpTitleKey{title: title, isMovie: isMovie, season: s.Season}
			if _, exists := idx.byTitleSeason[tk]; !exists {
				idx.byTitleSeason[tk] = s
			}
			ak := mpTitleAnyKey{title: title, isMovie: isMovie}
			if _, exists := idx.byTitle[ak]; !exists {
				idx.byTitle[ak] = s
			}
		}
	}
	return idx
}

func (idx mpSubIndex) match(tmdbID int64, season int, isMovie bool) (moviepilot.Subscription, bool) {
	if tmdbID <= 0 {
		return moviepilot.Subscription{}, false
	}
	if isMovie {
		if s, ok := idx.byTMDB[mpTMDBKey{tmdbID: tmdbID, isMovie: true}]; ok {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	if season > 0 {
		if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: season}]; ok {
			return s, true
		}
		if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: 0}]; ok {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	// Season unknown on card: match season 1 or generic subscription if unique/present.
	if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: 0}]; ok {
		return s, true
	}
	if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: 1}]; ok {
		return s, true
	}
	for k, s := range idx.bySeason {
		if k.tmdbID == tmdbID && !k.isMovie {
			return s, true
		}
	}
	return moviepilot.Subscription{}, false
}

func (idx mpSubIndex) matchCard(tmdbID int64, title string, season int, isMovie bool) (moviepilot.Subscription, bool) {
	if s, ok := idx.match(tmdbID, season, isMovie); ok {
		return s, true
	}
	norm := normalizeMPTitle(title)
	if norm == "" {
		return moviepilot.Subscription{}, false
	}
	compatible := func(s moviepilot.Subscription) bool {
		return tmdbID <= 0 || s.TMDBID <= 0 || s.TMDBID == tmdbID
	}
	if isMovie {
		if s, ok := idx.byTitle[mpTitleAnyKey{title: norm, isMovie: true}]; ok && compatible(s) {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	if season > 0 {
		if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: season}]; ok && compatible(s) {
			return s, true
		}
		if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: 0}]; ok && compatible(s) {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: 0}]; ok && compatible(s) {
		return s, true
	}
	if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: 1}]; ok && compatible(s) {
		return s, true
	}
	if s, ok := idx.byTitle[mpTitleAnyKey{title: norm, isMovie: false}]; ok && compatible(s) {
		return s, true
	}
	return moviepilot.Subscription{}, false
}

func formatMPQuality(s moviepilot.Subscription) string {
	var parts []string
	if res := strings.TrimSpace(s.Resolution); res != "" {
		parts = append(parts, res)
	} else if q := strings.TrimSpace(s.Quality); q != "" {
		parts = append(parts, q)
	}
	if eff := strings.TrimSpace(s.Effect); eff != "" {
		parts = append(parts, eff)
	}
	if s.BestVersion {
		parts = append(parts, "洗版")
	}
	return strings.Join(parts, " · ")
}
