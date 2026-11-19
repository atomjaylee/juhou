package iqiyi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
	"golang.org/x/net/html"
)

const Source = "https://www.iqiyi.com/newOnlinePCW"
const maxResponse = 2 << 20

type Item struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Date    string `json:"scheduled_display,omitempty"`
	RawDate string `json:"schedule_source_text,omitempty"`
	Page    string `json:"page_url,omitempty"`
	Poster  string `json:"poster_url,omitempty"`
}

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
	return Parse(resp.Body)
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
		if channel.Literal != "2" {
			continue
		}
		online, ok := field("isOnline").(*ast.BooleanLiteral)
		if !ok {
			return nil, fmt.Errorf("invalid drama online flag")
		}
		if online.Value {
			continue
		}
		id, ok := field("id").(*ast.NumberLiteral)
		title := text(field("name"))
		if !ok || title == "" {
			return nil, fmt.Errorf("invalid upcoming drama identity")
		}
		if _, err := strconv.ParseUint(id.Literal, 10, 64); err != nil || id.Literal == "0" || seen[id.Literal] {
			return nil, fmt.Errorf("invalid or duplicate upcoming drama ID")
		}
		seen[id.Literal] = true
		raw := text(field("publishText"))
		items = append(items, Item{id.Literal, title, dateLabel(raw), raw,
			trustedURL(text(field("pageUrl")), "iqiyi.com"), trustedURL(text(field("thumbnail")), "iqiyipic.com")})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("no upcoming dramas in source snapshot")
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

func trustedURL(raw, domain string) string {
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

func dateLabel(raw string) string {
	m := schedule.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	year := 2000 // Allow Feb 29 when the source does not specify a year.
	if m[2] != "" {
		year, _ = strconv.Atoi(m[2])
	}
	month, _ := strconv.Atoi(m[3])
	day, _ := strconv.Atoi(m[4])
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if year == 0 || int(d.Month()) != month || d.Day() != day {
		return ""
	}
	return strings.TrimSpace(m[1] + m[3] + "月" + m[4] + "日 " + m[5])
}
