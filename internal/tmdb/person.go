package tmdb

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

type PersonProfile struct {
	ID          int64
	Name        string
	Biography   string
	ProfilePath string         `json:"profile_path"`
	Works       []PersonCredit `json:"-"`
	Instagram   string         `json:"-"`
}

type PersonCredit struct {
	ID           int64
	MediaType    string `json:"media_type"`
	Title        string
	Name         string
	Character    string
	PosterPath   string  `json:"poster_path"`
	ReleaseDate  string  `json:"release_date"`
	FirstAirDate string  `json:"first_air_date"`
	VoteAverage  float64 `json:"vote_average"`
	VoteCount    int     `json:"vote_count"`
	Popularity   float64
	Adult        bool
}

func (p PersonProfile) PortraitURL() string {
	if !posterPath.MatchString(p.ProfilePath) {
		return ""
	}
	return "https://image.tmdb.org/t/p/w185" + p.ProfilePath
}

func (c *Client) Person(ctx context.Context, id int64) (PersonProfile, error) {
	var data struct {
		PersonProfile
		Credits struct {
			Cast []PersonCredit
		} `json:"combined_credits"`
		ExternalIDs struct {
			Instagram string `json:"instagram_id"`
		} `json:"external_ids"`
		Translations struct {
			Entries []struct {
				Language string `json:"iso_639_1"`
				Data     struct{ Biography string }
			} `json:"translations"`
		}
	}
	if id < 1 || !c.get(ctx, "person/"+strconv.FormatInt(id, 10)+"?language=zh-CN&append_to_response=combined_credits,external_ids,translations", &data) || data.ID != id || strings.TrimSpace(data.Name) == "" {
		return PersonProfile{}, fmt.Errorf("TMDB person %d unavailable", id)
	}
	profile := data.PersonProfile
	profile.Works = data.Credits.Cast
	profile.Instagram = data.ExternalIDs.Instagram
	profile.Biography = strings.TrimSpace(profile.Biography)
	if profile.Biography == "" {
		for _, translation := range data.Translations.Entries {
			bio := strings.TrimSpace(translation.Data.Biography)
			if bio == "" {
				continue
			}
			if translation.Language == "zh" {
				profile.Biography = bio
				break
			}
			if translation.Language == "en" {
				profile.Biography = bio
			}
		}
	}
	return profile, nil
}
