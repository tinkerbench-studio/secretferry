package config

import (
	"strings"
	"testing"
)

func deployKeyJSON(entries ...string) []byte {
	return []byte(`{"deployKeys":[` + strings.Join(entries, ",") + `]}`)
}

const goodKey = `{"name":"release","repository":"o/r","environment":"release","secret":"KEY"}`

func TestDeployKeyDefaultsItsTitleAndRenderLeavesItOut(t *testing.T) {
	cfg, err := Parse(deployKeyJSON(goodKey), "x.json")
	if err != nil {
		t.Fatal(err)
	}
	key, ok := cfg.DeployKey("release")
	if !ok || key.Title != "secretferry: release/KEY" || key.Write {
		t.Errorf("%+v", key)
	}
	text := Render(cfg.Raw)
	if strings.Contains(text, "title") || strings.Contains(text, "write") {
		t.Errorf("a default was written out:\n%s", text)
	}
	if _, err := Parse([]byte(text), "x.json"); err != nil {
		t.Fatal(err)
	}
}

func TestDeployKeysThatAreRefused(t *testing.T) {
	with := func(field, value string) string {
		old := map[string]string{"name": `"release"`, "repository": `"o/r"`, "environment": `"release"`, "secret": `"KEY"`}[field]
		return strings.Replace(goodKey, `"`+field+`":`+old, `"`+field+`":`+value, 1)
	}
	for name, c := range map[string]struct {
		entries []string
		want    string
	}{
		"name":            {[]string{with("name", `"Release"`)}, "name must be"},
		"repository":      {[]string{with("repository", `"o"`)}, "owner/name"},
		"a path":          {[]string{with("repository", `"o/.."`)}, "owner/name"},
		"environment":     {[]string{with("environment", `""`)}, "environment"},
		"secret":          {[]string{with("secret", `"my-key"`)}, "upper-case"},
		"reserved secret": {[]string{with("secret", `"GITHUB_KEY"`)}, "GITHUB_"},
		"name twice":      {[]string{goodKey, goodKey}, "declared twice"},
		"secret twice":    {[]string{goodKey, strings.Replace(with("name", `"b"`), `}`, `,"title":"b"}`, 1)}, "two deploy keys set"},
		"title twice": {[]string{
			strings.Replace(goodKey, `}`, `,"title":"t"}`, 1),
			`{"name":"b","repository":"O/R","environment":"release","secret":"B","title":"t"}`,
		}, "have the title"},
	} {
		if _, err := Parse(deployKeyJSON(c.entries...), "x.json"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
