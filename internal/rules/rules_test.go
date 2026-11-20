package rules

import (
	"strings"
	"testing"
)

func TestVerifiedRulesRejectBadOrIncompleteConfig(t *testing.T) {
	if got, err := decode(defaults); err != nil || len(got.Tracks["iqiyi"]) != 1 || got.Exclusions["iqiyi/5695878872450501"].Title != "超能足球" {
		t.Fatalf("defaults incomplete: %v", err)
	}
	for _, raw := range []string{
		`{}`,
		string(defaults) + ` {}`,
		strings.Replace(string(defaults), `"tracks":`, `"unexpected": 1, "tracks":`, 1),
		strings.Replace(string(defaults), `https://v.qq.com/x/cover/`, `https://untrusted.example/`, 1),
	} {
		if _, err := decode([]byte(raw)); err == nil {
			t.Fatal("invalid override accepted")
		}
	}
}
