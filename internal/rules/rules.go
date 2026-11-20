package rules

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/atomjaylee/juhou/internal/catalog"
)

//go:embed verified.json
var defaults []byte

type Track struct{ ID, Video, Title, Page, Poster string }
type Exclusion struct{ Title, Reason string }
type Artwork struct {
	ID   int64
	Path string
}

type rules struct {
	Tracks       map[string][]Track
	EpisodeIDs   map[string]int64 `json:"episode_tmdb_ids"`
	PremiereIDs  map[string]int64 `json:"premiere_tmdb_ids"`
	Exclusions   map[string]Exclusion
	Artwork      map[string]Artwork
	MovieMatches map[string]string       `json:"movie_matches"`
	MovieHistory map[string]catalog.Item `json:"movie_history"`
	IQiyiMovies  map[int64]int64         `json:"verified_iqiyi_movies"`
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9_=-]{1,90}$`)
var posterPath = regexp.MustCompile(`^/[A-Za-z0-9_-]+\.(jpg|png|webp)$`)
var active = func() rules {
	r, err := decode(defaults)
	if err != nil {
		panic(err)
	}
	return r
}()

// Load replaces the embedded defaults with a complete reviewed file. It is
// called once, before the server and workers start.
func Load(path string) error {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const max = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return err
	}
	if len(data) > max {
		return fmt.Errorf("verified rules exceed %d bytes", max)
	}
	r, err := decode(data)
	if err == nil {
		active = r
	}
	return err
}

func decode(data []byte) (rules, error) {
	var r rules
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, err
	}
	if d.Decode(new(any)) != io.EOF {
		return r, fmt.Errorf("verified rules must contain one JSON document")
	}
	if r.Tracks == nil || r.EpisodeIDs == nil || r.PremiereIDs == nil || r.Exclusions == nil || r.Artwork == nil || r.MovieMatches == nil || r.MovieHistory == nil || r.IQiyiMovies == nil {
		return r, fmt.Errorf("verified rules must contain all eight sections")
	}
	for platform, tracks := range r.Tracks {
		domain := map[string]string{"iqiyi": "iqiyi.com", "youku": "youku.com", "mango": "mgtv.com", "tencent": "qq.com"}[platform]
		if domain == "" {
			return r, fmt.Errorf("unsupported track platform %q", platform)
		}
		seen := map[string]bool{}
		for _, t := range tracks {
			if !identifier.MatchString(t.ID) || ((platform == "tencent" || platform == "mango") && !identifier.MatchString(t.Video)) || !nonEmpty(t.Title) || catalog.TrustedURL(t.Page, domain) == "" || (t.Poster != "" && catalog.TrustedURL(t.Poster, "iqiyipic.com") == "" && catalog.TrustedURL(t.Poster, "hitv.com") == "") || seen[t.ID] {
				return r, fmt.Errorf("invalid or duplicate %s track %q", platform, t.ID)
			}
			seen[t.ID] = true
		}
	}
	for _, ids := range []map[string]int64{r.EpisodeIDs, r.PremiereIDs} {
		for key, id := range ids {
			if !strings.Contains(key, "/") || id < 1 {
				return r, fmt.Errorf("invalid TMDB mapping %q", key)
			}
		}
	}
	for id, video := range r.IQiyiMovies {
		if id < 1 || video < 1 {
			return r, fmt.Errorf("invalid verified iQiyi movie %d", id)
		}
	}
	for key, e := range r.Exclusions {
		if !nonEmpty(e.Title) || !nonEmpty(e.Reason) {
			return r, fmt.Errorf("exclusion %q needs title and reason", key)
		}
	}
	for key, a := range r.Artwork {
		if a.ID < 1 || !posterPath.MatchString(a.Path) {
			return r, fmt.Errorf("invalid artwork %q", key)
		}
	}
	for platform, item := range r.MovieHistory {
		domain := map[string]string{"iqiyi": "iqiyi.com", "youku-movie": "youku.com", "mango": "mgtv.com"}[platform]
		if domain == "" || !item.Movie || !item.MovieHistory || !identifier.MatchString(item.ID) || !nonEmpty(item.Title) || catalog.TrustedURL(item.Page, domain) == "" || !strings.Contains(item.Date, "年") || catalog.DateLabel(item.Date) == "" {
			return r, fmt.Errorf("invalid archived movie for %q", platform)
		}
	}
	return r, nil
}
func nonEmpty(s string) bool            { return strings.TrimSpace(s) != "" }
func Tracks(platform string) []Track    { return active.Tracks[platform] }
func EpisodeID(key string) int64        { return active.EpisodeIDs[key] }
func PremiereID(key string) int64       { return active.PremiereIDs[key] }
func Excluded(key string) bool          { _, ok := active.Exclusions[key]; return ok }
func Exclusions() map[string]Exclusion  { return active.Exclusions }
func TMDBExcluded(id int64) bool        { return Excluded("tmdb/" + strconv.FormatInt(id, 10)) }
func Poster(key string) (Artwork, bool) { a, ok := active.Artwork[key]; return a, ok }
func Match(key string) string           { return active.MovieMatches[key] }
func MovieHistory(platform string) (catalog.Item, bool) {
	i, ok := active.MovieHistory[platform]
	return i, ok
}
func IQiyiMovie(id int64) int64 { return active.IQiyiMovies[id] }
