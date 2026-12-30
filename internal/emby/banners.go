package emby

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// MediaFolder represents a top-level Emby library folder.
type MediaFolder struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	CollectionType  string `json:"collection_type,omitempty"`
	PrimaryImageTag string `json:"primary_image_tag,omitempty"`
}

// FolderPosterItem represents a candidate poster item inside a media folder.
type FolderPosterItem struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Type            string  `json:"type,omitempty"`
	Year            int     `json:"year,omitempty"`
	Rating          float64 `json:"rating,omitempty"`
	PrimaryImageTag string  `json:"primary_image_tag,omitempty"`
}

// ListMediaFolders returns all top-level Emby libraries.
func (c *Client) ListMediaFolders(ctx context.Context) ([]MediaFolder, error) {
	data, err := c.getJSON(ctx, "/emby/Library/MediaFolders")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Items []struct {
			ID             string            `json:"Id"`
			Name           string            `json:"Name"`
			CollectionType string            `json:"CollectionType"`
			ImageTags      map[string]string `json:"ImageTags"`
		} `json:"Items"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("解析 Emby 媒体库列表失败: %w", err)
	}
	out := make([]MediaFolder, 0, len(payload.Items))
	for _, it := range payload.Items {
		id := strings.TrimSpace(it.ID)
		name := strings.TrimSpace(it.Name)
		if id == "" || name == "" {
			continue
		}
		out = append(out, MediaFolder{
			ID:              id,
			Name:            name,
			CollectionType:  strings.ToLower(strings.TrimSpace(it.CollectionType)),
			PrimaryImageTag: strings.TrimSpace(it.ImageTags["Primary"]),
		})
	}
	return out, nil
}

// ListFolderPosters returns top-rated/recent items with primary posters inside a media folder.
func (c *Client) ListFolderPosters(ctx context.Context, parentID string, limit int, random bool) ([]FolderPosterItem, error) {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return nil, errors.New("缺少媒体库 ID")
	}
	if limit <= 0 || limit > 48 {
		limit = 24
	}
	sortBy := "CommunityRating,DateCreated"
	if random {
		sortBy = "Random"
	}
	queryItems := func(includeTypes string) ([]FolderPosterItem, error) {
		q := url.Values{
			"ParentId":        {parentID},
			"Recursive":       {"true"},
			"HasPrimaryImage": {"true"},
			"SortBy":          {sortBy},
			"SortOrder":       {"Descending"},
			"Limit":           {strconv.Itoa(limit)},
			"Fields":          {"ProductionYear,CommunityRating"},
		}
		if includeTypes != "" {
			q.Set("IncludeItemTypes", includeTypes)
		}
		data, err := c.getJSON(ctx, "/emby/Items?"+q.Encode())
		if err != nil {
			return nil, err
		}
		var payload struct {
			Items []struct {
				ID              string            `json:"Id"`
				Name            string            `json:"Name"`
				Type            string            `json:"Type"`
				ProductionYear  int               `json:"ProductionYear"`
				CommunityRating float64           `json:"CommunityRating"`
				ImageTags       map[string]string `json:"ImageTags"`
			} `json:"Items"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			return nil, fmt.Errorf("解析 Emby 海报列表失败: %w", err)
		}
		out := make([]FolderPosterItem, 0, len(payload.Items))
		for _, it := range payload.Items {
			id := strings.TrimSpace(it.ID)
			tag := strings.TrimSpace(it.ImageTags["Primary"])
			if id == "" || tag == "" {
				continue
			}
			out = append(out, FolderPosterItem{
				ID:              id,
				Name:            strings.TrimSpace(it.Name),
				Type:            strings.TrimSpace(it.Type),
				Year:            it.ProductionYear,
				Rating:          it.CommunityRating,
				PrimaryImageTag: tag,
			})
		}
		return out, nil
	}

	items, err := queryItems("Movie,Series,BoxSet")
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		items, err = queryItems("")
	}
	return items, err
}

var ErrImageNotFound = errors.New("image not found")

// FetchItemImage downloads an item's image bytes from Emby.
func (c *Client) FetchItemImage(ctx context.Context, itemID, imageType string, maxWidth int) ([]byte, string, error) {
	itemID = strings.TrimSpace(itemID)
	imageType = strings.TrimSpace(imageType)
	if itemID == "" {
		return nil, "", errors.New("缺少条目 ID")
	}
	if imageType == "" {
		imageType = "Primary"
	}
	q := url.Values{"quality": {"90"}}
	if maxWidth > 0 {
		q.Set("maxWidth", strconv.Itoa(maxWidth))
	}
	fetchPath := func(embyPath string) (int, []byte, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+embyPath, nil)
		if err != nil {
			return 0, nil, "", err
		}
		req.Header.Set("X-Emby-Token", c.apiKey)
		req.Header.Set("Accept", "image/*")
		resp, err := c.http.Do(req)
		if err != nil {
			return 0, nil, "", err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
		if err != nil {
			return resp.StatusCode, nil, "", err
		}
		return resp.StatusCode, data, resp.Header.Get("Content-Type"), nil
	}

	embyPath := "/emby/Items/" + url.PathEscape(itemID) + "/Images/" + url.PathEscape(imageType) + "?" + q.Encode()
	status, data, ct, err := fetchPath(embyPath)
	if err != nil {
		return nil, "", err
	}
	if status == http.StatusNotFound {
		altPath := strings.TrimPrefix(embyPath, "/emby")
		status2, data2, ct2, err2 := fetchPath(altPath)
		if err2 != nil {
			return nil, "", err2
		}
		status, data, ct = status2, data2, ct2
	}
	if status == http.StatusNotFound {
		return nil, "", ErrImageNotFound
	}
	if status < 200 || status >= 300 {
		return nil, "", fmt.Errorf("拉取 Emby 图片失败 (%d)", status)
	}
	if len(data) == 0 || len(data) > 8<<20 {
		return nil, "", errors.New("Emby 图片为空或超出大小限制")
	}
	return data, ct, nil
}

// UploadItemImage uploads a Primary/Backdrop image to Emby (base64-encoded body per Emby REST API spec).
func (c *Client) UploadItemImage(ctx context.Context, itemID, imageType, contentType string, imageBytes []byte) error {
	itemID = strings.TrimSpace(itemID)
	imageType = strings.TrimSpace(imageType)
	if itemID == "" {
		return errors.New("缺少条目 ID")
	}
	if imageType == "" {
		imageType = "Primary"
	}
	if contentType == "" {
		contentType = "image/png"
	}
	if len(imageBytes) == 0 {
		return errors.New("图片内容为空")
	}
	encoded := make([]byte, base64.StdEncoding.EncodedLen(len(imageBytes)))
	base64.StdEncoding.Encode(encoded, imageBytes)

	postPath := func(embyPath string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+embyPath, bytes.NewReader(encoded))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("X-Emby-Token", c.apiKey)
		req.Header.Set("Content-Type", contentType)
		resp, err := c.http.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, data, nil
	}

	embyPath := "/emby/Items/" + url.PathEscape(itemID) + "/Images/" + url.PathEscape(imageType)
	status, data, err := postPath(embyPath)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		status2, data2, err2 := postPath(strings.TrimPrefix(embyPath, "/emby"))
		if err2 != nil {
			return err2
		}
		status, data = status2, data2
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("Emby 鉴权失败 (%d)，请确认 API Key 具有管理员权限", status)
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg == "" {
			msg = http.StatusText(status)
		}
		return fmt.Errorf("上传 Emby 封面失败 (%d): %s", status, msg)
	}
	return nil
}
