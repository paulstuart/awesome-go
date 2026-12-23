package catalog

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/avelino/awesome-go/pkg/markdown"
)

// readmeWithSubCategories mirrors the real README's shape: a <details>-wrapped
// table of contents, one h2 category with no sub-headings, and one h2 category
// followed by two h3 sub-categories. The h3 sections are what an h2-only
// sibling bound would incorrectly absorb.
const readmeWithSubCategories = `# Awesome Go

## Contents

<details>
<summary>Expand contents</summary>

- [Awesome Go](#awesome-go)
  - [Contents](#contents)
  - [Audio and Music](#audio-and-music)
  - [Database](#database)
    - [Database Drivers](#database-drivers)
    - [SQL Query Builders](#sql-query-builders)

</details>

## Audio and Music

Libraries for manipulating audio.

- [beep](https://github.com/gopxl/beep) - A little package for playing sounds.

## Database

Databases implemented in Go.

- [tidb](https://github.com/pingcap/tidb) - A distributed SQL database.

### Database Drivers

Drivers for connecting to databases.

- [pgx](https://github.com/jackc/pgx) - PostgreSQL driver.
- [mysql](https://github.com/go-sql-driver/mysql) - MySQL driver.

### SQL Query Builders

Libraries for building SQL queries.

- [squirrel](https://github.com/Masterminds/squirrel) - Fluent SQL generator.
`

func writeReadme(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "README.md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture readme: %v", err)
	}
	return path
}

func linkTitles(cat Category) []string {
	titles := make([]string, 0, len(cat.Links))
	for _, l := range cat.Links {
		titles = append(titles, l.Title)
	}
	sort.Strings(titles)
	return titles
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestExtractCategories_NoSubCategoryBleed is the regression test for the
// sub-category link bleed: bounding a heading's lists by "h2" alone made every
// section swallow the lists of the sub-sections that followed it, duplicating
// projects into ancestor and sibling categories.
func TestExtractCategories_NoSubCategoryBleed(t *testing.T) {
	categories, projects, err := LoadFromReadme(writeReadme(t, readmeWithSubCategories))
	if err != nil {
		t.Fatalf("LoadFromReadme: %v", err)
	}

	want := map[string][]string{
		"#audio-and-music":    {"beep"},
		"#database":           {"tidb"},
		"#database-drivers":   {"mysql", "pgx"},
		"#sql-query-builders": {"squirrel"},
	}

	for selector, wantTitles := range want {
		cat, ok := categories[selector]
		if !ok {
			t.Errorf("category %s missing from extraction", selector)
			continue
		}
		if got := linkTitles(cat); !equalStrings(got, wantTitles) {
			t.Errorf("category %s links = %v, want %v", selector, got, wantTitles)
		}
	}

	// The Contents heading is wrapped in <details>, so it has no sibling <ul>
	// and must not surface as a category of every TOC anchor.
	if cat, ok := categories["#contents"]; ok {
		t.Errorf("#contents extracted as a category with %d links, want it skipped", len(cat.Links))
	}

	// Every project must appear exactly once across the whole catalog.
	seen := make(map[string]int)
	for _, p := range projects {
		seen[p.URL]++
	}
	for url, n := range seen {
		if n != 1 {
			t.Errorf("project %s appears %d times, want 1", url, n)
		}
	}
	if len(projects) != 5 {
		t.Errorf("got %d projects, want 5", len(projects))
	}
}

// TestExtractCategories_PlainListContents covers the non-<details> path, where
// the contents list is a direct <ul> sibling of the #contents heading.
func TestExtractCategories_PlainListContents(t *testing.T) {
	const readme = `# Awesome Go

## Contents

- [Awesome Go](#awesome-go)
  - [Audio and Music](#audio-and-music)

## Audio and Music

Libraries for manipulating audio.

- [beep](https://github.com/gopxl/beep) - A little package for playing sounds.
`

	html, err := markdown.ToHTML([]byte(readme))
	if err != nil {
		t.Fatalf("ToHTML: %v", err)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(html))
	if err != nil {
		t.Fatalf("NewDocumentFromReader: %v", err)
	}

	categories, err := ExtractCategories(doc)
	if err != nil {
		t.Fatalf("ExtractCategories: %v", err)
	}

	cat, ok := categories["#audio-and-music"]
	if !ok {
		t.Fatalf("category #audio-and-music missing; got %d categories", len(categories))
	}
	if got := linkTitles(cat); !equalStrings(got, []string{"beep"}) {
		t.Errorf("links = %v, want [beep]", got)
	}
	if cat.Title != "Audio and Music" {
		t.Errorf("Title = %q, want %q", cat.Title, "Audio and Music")
	}
	if cat.Slug != "audio-and-music" {
		t.Errorf("Slug = %q, want %q", cat.Slug, "audio-and-music")
	}
	if cat.Description != "Libraries for manipulating audio." {
		t.Errorf("Description = %q, want %q", cat.Description, "Libraries for manipulating audio.")
	}
}

func TestLoadFromReadme_MissingFile(t *testing.T) {
	_, _, err := LoadFromReadme(filepath.Join(t.TempDir(), "does-not-exist.md"))
	if err == nil {
		t.Fatal("expected an error for a missing readme, got nil")
	}
}

func TestParseRepoURL(t *testing.T) {
	tests := []struct {
		name              string
		rawURL            string
		host, owner, repo string
		ok                bool
	}{
		{
			name:   "github",
			rawURL: "https://github.com/avelino/awesome-go",
			host:   "github", owner: "avelino", repo: "awesome-go", ok: true,
		},
		{
			name:   "github with trailing slash",
			rawURL: "https://github.com/avelino/awesome-go/",
			host:   "github", owner: "avelino", repo: "awesome-go", ok: true,
		},
		{
			name:   "github deep link keeps the repo segment",
			rawURL: "https://github.com/jackc/pgx/tree/master/pgxpool",
			host:   "github", owner: "jackc", repo: "pgx", ok: true,
		},
		{
			name:   "gitlab",
			rawURL: "https://gitlab.com/group/project",
			host:   "gitlab", owner: "group", repo: "project", ok: true,
		},
		{
			name:   "gitlab subgroup takes the last segment as repo",
			rawURL: "https://gitlab.com/group/subgroup/project",
			host:   "gitlab", owner: "group", repo: "project", ok: true,
		},
		{name: "github owner only", rawURL: "https://github.com/avelino"},
		{name: "unsupported host", rawURL: "https://bitbucket.org/owner/repo"},
		{name: "non-repo url", rawURL: "https://example.com"},
		{name: "malformed url", rawURL: "://not a url"},
		{name: "empty", rawURL: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, owner, repo, ok := ParseRepoURL(tt.rawURL)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if host != tt.host || owner != tt.owner || repo != tt.repo {
				t.Errorf("got (%q, %q, %q), want (%q, %q, %q)",
					host, owner, repo, tt.host, tt.owner, tt.repo)
			}
		})
	}
}

// TestBuildProjects_SkipsNonRepoLinks checks that entries pointing outside
// GitHub/GitLab are dropped from the project list but leave the category's
// other links intact.
func TestBuildProjects_SkipsNonRepoLinks(t *testing.T) {
	categories := map[string]Category{
		"#tools": {
			Title: "Tools",
			Slug:  "tools",
			Links: []Link{
				{Title: "gopls", URL: "https://github.com/golang/tools"},
				{Title: "docs", URL: "https://go.dev/doc"},
			},
		},
	}

	projects := BuildProjects(categories)
	if len(projects) != 1 {
		t.Fatalf("got %d projects, want 1", len(projects))
	}
	if projects[0].Repo != "tools" || projects[0].Owner != "golang" {
		t.Errorf("got %s/%s, want golang/tools", projects[0].Owner, projects[0].Repo)
	}
	if projects[0].CategoryTitle != "Tools" || projects[0].CategorySlug != "tools" {
		t.Errorf("category context = %q/%q, want Tools/tools",
			projects[0].CategoryTitle, projects[0].CategorySlug)
	}

	// The repo link gets an internal slug recorded on the category; the
	// non-repo link keeps an empty ProjectSlug so it stays an external link.
	if got := categories["#tools"].Links[0].ProjectSlug; got != projects[0].Slug {
		t.Errorf("Links[0].ProjectSlug = %q, want %q", got, projects[0].Slug)
	}
	if got := categories["#tools"].Links[1].ProjectSlug; got != "" {
		t.Errorf("Links[1].ProjectSlug = %q, want empty", got)
	}
}

// TestBuildProjects_Related checks the sibling list: capped at 10 and never
// containing the project itself.
func TestBuildProjects_Related(t *testing.T) {
	links := make([]Link, 0, 12)
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		links = append(links, Link{Title: name, URL: "https://github.com/owner/" + name})
	}
	categories := map[string]Category{
		"#big": {Title: "Big", Slug: "big", Links: links},
	}

	projects := BuildProjects(categories)
	if len(projects) != 12 {
		t.Fatalf("got %d projects, want 12", len(projects))
	}

	for _, p := range projects {
		if len(p.Related) != 10 {
			t.Errorf("%s: got %d related, want 10", p.Repo, len(p.Related))
		}
		for _, r := range p.Related {
			if r.ProjectSlug == p.Slug {
				t.Errorf("%s: related list contains the project itself", p.Repo)
			}
		}
	}
}

// TestBuildProjects_RelatedStaysInCategory guards against siblings leaking
// across categories.
func TestBuildProjects_RelatedStaysInCategory(t *testing.T) {
	categories := map[string]Category{
		"#one": {
			Title: "One", Slug: "one",
			Links: []Link{
				{Title: "a", URL: "https://github.com/owner/a"},
				{Title: "b", URL: "https://github.com/owner/b"},
			},
		},
		"#two": {
			Title: "Two", Slug: "two",
			Links: []Link{{Title: "c", URL: "https://github.com/owner/c"}},
		},
	}

	bySlug := make(map[string]*Project)
	for _, p := range BuildProjects(categories) {
		bySlug[p.Repo] = p
	}

	if got := len(bySlug["a"].Related); got != 1 {
		t.Errorf("a: got %d related, want 1", got)
	} else if bySlug["a"].Related[0].Title != "b" {
		t.Errorf("a: related = %q, want b", bySlug["a"].Related[0].Title)
	}
	if got := len(bySlug["c"].Related); got != 0 {
		t.Errorf("c: got %d related, want 0 (sole member of its category)", got)
	}
}

// TestExtractCategories_TitleIsFirstLinkOnly covers two ways extra links leaked
// into an entry: links inside the description, and the "back to top" link that
// markdown folds into a section's last item when no blank line separates them.
func TestExtractCategories_TitleIsFirstLinkOnly(t *testing.T) {
	path := writeReadme(t, `# Awesome Go

## Contents

- [Awesome Go](#awesome-go)
  - [Validation](#validation)

## Validation

- [igdb](https://github.com/Henry-Sarabia/igdb) - Client for the [Internet Game Database API](https://api.igdb.com/).
- [Zog](https://github.com/Oudwins/zog) - A [Zod](https://github.com/colinhacks/zod) inspired schema builder.
  **[⬆ back to top](#contents)**
`)

	categories, _, err := LoadFromReadme(path)
	if err != nil {
		t.Fatalf("LoadFromReadme: %v", err)
	}

	want := []Link{
		{
			Title:       "igdb",
			URL:         "https://github.com/Henry-Sarabia/igdb",
			Description: "igdb - Client for the Internet Game Database API.",
			ProjectSlug: "igdb-henry-sarabia-github",
		},
		{
			Title:       "Zog",
			URL:         "https://github.com/Oudwins/zog",
			Description: "Zog - A Zod inspired schema builder.",
			ProjectSlug: "zog-oudwins-github",
		},
	}
	got := categories["#validation"].Links
	if len(got) != len(want) {
		t.Fatalf("got %d links, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("link %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
}

func TestParseRepoURL_RejectsNonHTTPSchemes(t *testing.T) {
	for _, raw := range []string{
		"javascript://github.com/a/b%0aalert(1)",
		"data://gitlab.com/a/b",
		"//github.com/a/b",
	} {
		if _, _, _, ok := ParseRepoURL(raw); ok {
			t.Errorf("ParseRepoURL(%q) accepted a non-http(s) URL", raw)
		}
	}
}

func TestExtractCategories_DropsNonHTTPLinks(t *testing.T) {
	path := writeReadme(t, `# Awesome Go

## Contents

- [Awesome Go](#awesome-go)
  - [Validation](#validation)

## Validation

- [bad](<javascript://github.com/a/b%0aalert(1)>) - Script link.
- [plain](http://example.com/x) - Not a repository.
`)
	categories, projects, err := LoadFromReadme(path)
	if err != nil {
		t.Fatalf("LoadFromReadme: %v", err)
	}
	links := categories["#validation"].Links
	if len(links) != 2 || links[0].URL != "" || links[1].URL != "http://example.com/x" {
		t.Errorf("links = %+v, want the script URL blanked and the http URL kept", links)
	}
	if len(projects) != 0 {
		t.Errorf("projects = %+v, want none", projects)
	}
}
