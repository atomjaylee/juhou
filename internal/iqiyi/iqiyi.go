package iqiyi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
	"golang.org/x/net/html"
)

const Source = "https://www.iqiyi.com/newOnlinePCW"
const maxResponse = 2 << 20

type Item = catalog.Item

func Fetch(ctx context.Context, client *http.Client) ([]Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Source, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("source HTTP status %d", resp.StatusCode)
	}
	items, err := Parse(resp.Body)
	if err != nil {
		return nil, err
	}
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	responseDate, _ := http.ParseTime(resp.Header.Get("Date"))
	for i := range items {
		if !items[i].Movie && items[i].Date == "" {
			items[i].Date = relativePremiere(items[i].RawDate, modified, responseDate, time.Now())
		}
	}
	return items, nil
}

var relativeOpening = regexp.MustCompile(`^(今日|今天|明日|明天|后天)\s*((?:[01]?\d|2[0-3]):[0-5]\d)\s*(?:上线|开播)$`)

func relativePremiere(text string, modified, responseDate, now time.Time) string {
	m := relativeOpening.FindStringSubmatch(text)
	if m == nil || modified.IsZero() || responseDate.IsZero() || modified.After(responseDate) || now.Sub(modified) > 6*time.Hour || responseDate.After(now.Add(2*time.Minute)) {
		return ""
	}
	day := modified.In(catalog.Beijing)
	if day.Format(time.DateOnly) != now.In(catalog.Beijing).Format(time.DateOnly) {
		return ""
	}
	offset := 0
	switch m[1] {
	case "明日", "明天":
		offset = 1
	case "后天":
		offset = 2
	}
	return day.AddDate(0, 0, offset).Format("2006年1月2日") + " " + m[2]
}

func Parse(r io.Reader) ([]Item, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("source response too large")
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		if kind != html.StartTagToken {
			continue
		}
		name, _ := z.TagName()
		if string(name) != "script" || z.Next() != html.TextToken {
			continue
		}
		if script := strings.TrimSpace(string(z.Text())); strings.HasPrefix(script, "window.__NUXT__=") {
			return parsePayload(script)
		}
	}
	return nil, fmt.Errorf("Nuxt payload not found")
}

// Inspect the expected data shape; never evaluate the downloaded JavaScript.
func parsePayload(script string) ([]Item, error) {
	p, err := parser.ParseFile(nil, "", script, 0, parser.WithDisableSourceMaps)
	if err != nil || len(p.Body) != 1 {
		return nil, fmt.Errorf("invalid Nuxt payload")
	}
	stmt, _ := p.Body[0].(*ast.ExpressionStatement)
	if stmt == nil {
		return nil, fmt.Errorf("unexpected Nuxt statement")
	}
	assignment, _ := stmt.Expression.(*ast.AssignExpression)
	if assignment == nil {
		return nil, fmt.Errorf("missing Nuxt assignment")
	}
	call, _ := assignment.Right.(*ast.CallExpression)
	if call == nil {
		return nil, fmt.Errorf("missing Nuxt wrapper")
	}
	fn, _ := call.Callee.(*ast.FunctionLiteral)
	if fn == nil || len(fn.Body.List) != 1 || len(fn.ParameterList.List) != len(call.ArgumentList) {
		return nil, fmt.Errorf("unexpected Nuxt wrapper")
	}
	bindings := map[string]ast.Expression{}
	for i, binding := range fn.ParameterList.List {
		if id, ok := binding.Target.(*ast.Identifier); ok {
			bindings[id.Name.String()] = call.ArgumentList[i]
		}
	}
	ret, _ := fn.Body.List[0].(*ast.ReturnStatement)
	if ret == nil {
		return nil, fmt.Errorf("missing Nuxt return value")
	}
	pages, _ := property(ret.Argument, "data").(*ast.ArrayLiteral)
	if pages == nil || len(pages.Value) == 0 {
		return nil, fmt.Errorf("missing Nuxt page data")
	}
	videos, _ := property(pages.Value[0], "allVideos").(*ast.ArrayLiteral)
	if videos == nil {
		return nil, fmt.Errorf("missing allVideos list")
	}
	var items []Item
	seen := map[string]bool{}
	for _, row := range videos.Value {
		field := func(key string) ast.Expression {
			value := property(row, key)
			if id, ok := value.(*ast.Identifier); ok {
				return bindings[id.Name.String()]
			}
			return value
		}
		channel, ok := field("cid").(*ast.NumberLiteral)
		if !ok {
			return nil, fmt.Errorf("invalid allVideos channel")
		}
		movie := channel.Literal == "1"
		if !movie && channel.Literal != "2" {
			continue
		}
		online, ok := field("isOnline").(*ast.BooleanLiteral)
		if !ok {
			return nil, fmt.Errorf("invalid title online flag")
		}
		if online.Value {
			continue
		}
		id, ok := field("id").(*ast.NumberLiteral)
		title := text(field("name"))
		if !ok || title == "" {
			return nil, fmt.Errorf("invalid upcoming title identity")
		}
		if _, err := strconv.ParseUint(id.Literal, 10, 64); err != nil || id.Literal == "0" || seen[id.Literal] {
			return nil, fmt.Errorf("invalid or duplicate upcoming title ID")
		}
		seen[id.Literal] = true
		raw := text(field("publishText"))
		var cast []string
		if stars, ok := property(row, "star").(*ast.ArrayLiteral); ok {
			for _, star := range stars.Value {
				name := property(star, "name")
				if id, ok := name.(*ast.Identifier); ok {
					name = bindings[id.Name.String()]
				}
				if actor := text(name); actor != "" {
					cast = append(cast, actor)
				}
			}
		}
		poster := catalog.TrustedURL(text(field("thumbnail")), "iqiyipic.com")
		items = append(items, Item{ID: id.Literal, Title: title, Date: catalog.DateLabel(raw), RawDate: raw, Movie: movie, Cast: cast,
			Page: catalog.TrustedURL(text(field("pageUrl")), "iqiyi.com"), Poster: posterSize.ReplaceAllString(poster, "_480_640.jpg"), Fallback: poster})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("no upcoming titles in source snapshot")
	}
	return items, nil
}

func property(expr ast.Expression, key string) ast.Expression {
	if obj, ok := expr.(*ast.ObjectLiteral); ok {
		for _, value := range obj.Value {
			if prop, ok := value.(*ast.PropertyKeyed); ok && !prop.Computed && text(prop.Key) == key {
				return prop.Value
			}
		}
	}
	return nil
}

func text(expr ast.Expression) string {
	if s, ok := expr.(*ast.StringLiteral); ok {
		return strings.TrimSpace(s.Value.String())
	}
	return ""
}

var posterSize = regexp.MustCompile(`_(?:141_188|120_160)\.jpg$`)
