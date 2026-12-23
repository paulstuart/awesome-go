// Package main contains code for generate static site.
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	template2 "html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/avelino/awesome-go/pkg/catalog"
	"github.com/avelino/awesome-go/pkg/gather"
	"github.com/avelino/awesome-go/pkg/markdown"
	"github.com/avelino/awesome-go/pkg/observatory"
	cp "github.com/otiai10/copy"

	"github.com/PuerkitoBio/goquery"
)

// SitemapData holds data for sitemap generation
type SitemapData struct {
	Categories map[string]catalog.Category
	Projects   []*catalog.Project
}

// Source files
const readmePath = "README.md"

// Dataset written by cmd/gather
const catalogPath = "projects.jsonl"
const metricsPath = "metrics.tsv"

// This files should be copied 'as is' to outDir directory
var staticFiles = []string{
	"tmpl/assets",
	"tmpl/robots.txt",
}

// Templates
//
//go:embed tmpl/*.tmpl.html tmpl/*.tmpl.xml
var tplFs embed.FS

var tpl = template.Must(
	template.New("").Funcs(template.FuncMap{
		"now": func() string { return time.Now().Format("2006-01-02") },
		"jsonEscape": func(s string) string {
			b, _ := json.Marshal(s)
			if len(b) < 2 {
				return ""
			}
			return string(b[1 : len(b)-1])
		},
	}).ParseFS(tplFs, "tmpl/*.tmpl.html", "tmpl/*.tmpl.xml"),
)

// Output files
const outDir = "out/" // NOTE: trailing slash is required

var outIndexFile = filepath.Join(outDir, "index.html")
var outObservatoryFile = filepath.Join(outDir, "observatory", "index.html")
var outSitemapFile = filepath.Join(outDir, "sitemap.xml")

func main() {
	if err := buildStaticSite(); err != nil {
		panic(err)
	}
}

func buildStaticSite() error {
	if err := dropCreateDir(outDir); err != nil {
		return fmt.Errorf("drop-create out dir: %w", err)
	}

	if err := renderIndex(readmePath, outIndexFile); err != nil {
		return fmt.Errorf("convert markdown to html: %w", err)
	}

	input, err := os.ReadFile(outIndexFile)
	if err != nil {
		return fmt.Errorf("read converted html: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(input))
	if err != nil {
		return fmt.Errorf("create goquery instance: %w", err)
	}

	categories, err := catalog.ExtractCategories(doc)
	if err != nil {
		return fmt.Errorf("extract categories: %w", err)
	}

	projects := catalog.BuildProjects(categories)
	if err := fetchProjectMeta(projects); err != nil {
		return fmt.Errorf("fetch project metadata: %w", err)
	}

	if err := renderCategories(categories); err != nil {
		return fmt.Errorf("render categories: %w", err)
	}

	if err := renderProjects(projects); err != nil {
		return fmt.Errorf("render projects: %w", err)
	}

	if err := rewriteLinksInIndex(doc, categories); err != nil {
		return fmt.Errorf("rewrite links in index: %w", err)
	}

	if err := renderSitemap(categories, projects); err != nil {
		return fmt.Errorf("render sitemap: %w", err)
	}

	if err := renderObservatory(outObservatoryFile); err != nil {
		return fmt.Errorf("render observatory: %w", err)
	}

	for _, srcFilename := range staticFiles {
		dstFilename := filepath.Join(outDir, filepath.Base(srcFilename))
		fmt.Printf("Copy static file: %s -> %s\n", srcFilename, dstFilename)
		if err := cp.Copy(srcFilename, dstFilename); err != nil {
			return fmt.Errorf("copy static file `%s` to `%s`: %w", srcFilename, dstFilename, err)
		}
	}

	return nil
}

// dropCreateDir drop and create output directory
func dropCreateDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove dir: %w", err)
	}

	if err := mkdirAll(dir); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}

	return nil
}

func mkdirAll(path string) error {
	_, err := os.Stat(path)
	// directory is exists
	if err == nil {
		return nil
	}

	// unexpected error
	if !os.IsNotExist(err) {
		return fmt.Errorf("unexpected result of dir stat: %w", err)
	}

	// directory is not exists
	if err := os.MkdirAll(path, 0755); err != nil {
		return fmt.Errorf("midirAll: %w", err)
	}

	return nil
}

func renderCategories(categories map[string]catalog.Category) error {
	for _, category := range categories {
		categoryDir := filepath.Join(outDir, category.Slug)
		if err := mkdirAll(categoryDir); err != nil {
			return fmt.Errorf("create category dir `%s`: %w", categoryDir, err)
		}

		// FIXME: embed templates
		categoryIndexFilename := filepath.Join(categoryDir, "index.html")
		fmt.Printf("Write category Index file: %s\n", categoryIndexFilename)

		buf := bytes.NewBuffer(nil)
		if err := tpl.Lookup("category-index.tmpl.html").Execute(buf, category); err != nil {
			return fmt.Errorf("render category `%s`: %w", categoryDir, err)
		}

		// Sanitize HTML. This is not necessary, but allows to have content
		// of all html files in same style.
		{
			doc, err := goquery.NewDocumentFromReader(buf)
			if err != nil {
				return fmt.Errorf("create goquery instance for `%s`: %w", categoryDir, err)
			}

			html, err := doc.Html()
			if err != nil {
				return fmt.Errorf("render goquery html for `%s`: %w", categoryDir, err)
			}

			if err := os.WriteFile(categoryIndexFilename, []byte(html), 0644); err != nil {
				return fmt.Errorf("write category file `%s`: %w", categoryDir, err)
			}
		}
	}

	return nil
}

// renderObservatory builds the project dashboard from the committed dataset. It
// makes no network calls; refresh the data with cmd/gather.
func renderObservatory(outFilename string) error {
	projects, err := gather.ReadDataset(catalogPath, metricsPath)
	if err != nil {
		return err
	}

	buf := bytes.NewBuffer(nil)
	if err := observatory.Render(buf, projects); err != nil {
		return err
	}

	if err := mkdirAll(filepath.Dir(outFilename)); err != nil {
		return err
	}

	fmt.Printf("Write Observatory file: %s\n", outFilename)
	return os.WriteFile(outFilename, buf.Bytes(), 0644)
}

func renderSitemap(categories map[string]catalog.Category, projects []*catalog.Project) error {
	f, err := os.Create(outSitemapFile)
	if err != nil {
		return fmt.Errorf("create sitemap file `%s`: %w", outSitemapFile, err)
	}

	fmt.Printf("Render Sitemap to: %s\n", outSitemapFile)

	data := SitemapData{
		Categories: categories,
		Projects:   projects,
	}

	if err := tpl.Lookup("sitemap.tmpl.xml").Execute(f, data); err != nil {
		return fmt.Errorf("render sitemap: %w", err)
	}

	return nil
}

func rewriteLinksInIndex(doc *goquery.Document, categories map[string]catalog.Category) error {
	var iterErr error
	doc.
		Find("body #content ul li ul li a").
		EachWithBreak(func(_ int, s *goquery.Selection) bool {
			href, hrefExists := s.Attr("href")
			if !hrefExists {
				// FIXME: looks like is an error. Tag `a` in our case always
				//   	  should have `href` attr.
				return true
			}

			// do not replace links if no page has been created for it
			_, catExists := categories[href]
			if !catExists {
				return true
			}

			linkURL, err := url.Parse(href)
			if err != nil {
				iterErr = err
				return false
			}

			if linkURL.Fragment != "" && linkURL.Fragment != "contents" {
				s.SetAttr("href", linkURL.Fragment)
			}

			return true
		})

	if iterErr != nil {
		return iterErr
	}

	fmt.Printf("Rewrite links in Index file: %s\n", outIndexFile)
	resultHTML, err := doc.Html()
	if err != nil {
		return fmt.Errorf("render html: %w", err)
	}

	if err := os.WriteFile(outIndexFile, []byte(resultHTML), 0644); err != nil {
		return fmt.Errorf("rewrite index file: %w", err)
	}

	return nil
}

// renderIndex generate site html (index.html) from markdown file
func renderIndex(srcFilename, outFilename string) error {
	input, err := os.ReadFile(srcFilename)
	if err != nil {
		return err
	}

	body, err := markdown.ToHTML(input)
	if err != nil {
		return err
	}

	f, err := os.Create(outFilename)
	if err != nil {
		return err
	}

	fmt.Printf("Write Index file: %s\n", outIndexFile)
	data := map[string]interface{}{
		"Body": template2.HTML(body),
	}
	if err := tpl.Lookup("index.tmpl.html").Execute(f, data); err != nil {
		return err
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("close index file: %w", err)
	}

	return nil
}

// fetchProjectMeta fetches metadata from GitHub/GitLab APIs with file-per-repo caching
func fetchProjectMeta(projects []*catalog.Project) error {
	if os.Getenv("AWESOME_SKIP_FETCH") != "" {
		log.Println("AWESOME_SKIP_FETCH set, skipping metadata fetch")
		return nil
	}

	token := os.Getenv("GITHUB_TOKEN")
	client := &http.Client{Timeout: 10 * time.Second}
	fetched := 0

	for _, p := range projects {
		cached, err := readCachedMeta(p)
		if err == nil && cached != nil {
			p.Meta = cached
			continue
		}

		var meta *catalog.RepoMeta
		switch p.Host {
		case "github":
			meta = fetchGitHubMeta(client, p.Owner, p.Repo, token)
		case "gitlab":
			meta = fetchGitLabMeta(client, p.URL)
		}

		if meta != nil {
			meta.FetchedAt = time.Now().Format("2006-01-02")
			p.Meta = meta
			if err := writeCachedMeta(p, meta); err != nil {
				log.Printf("warning: cache write failed for %s/%s: %v", p.Owner, p.Repo, err)
			}
			fetched++
		}

		time.Sleep(50 * time.Millisecond)
	}

	fmt.Printf("Fetched metadata for %d projects (%d from cache)\n", fetched, len(projects)-fetched)
	return nil
}

func cacheFilePath(p *catalog.Project) string {
	return filepath.Join(".cache", "repos", p.Owner, p.Repo+".json")
}

func readCachedMeta(p *catalog.Project) (*catalog.RepoMeta, error) {
	data, err := os.ReadFile(cacheFilePath(p))
	if err != nil {
		return nil, err
	}

	var meta catalog.RepoMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}

	fetchedAt, err := time.Parse("2006-01-02", meta.FetchedAt)
	if err != nil {
		return nil, err
	}
	if time.Since(fetchedAt) > 7*24*time.Hour {
		return nil, fmt.Errorf("cache stale")
	}

	return &meta, nil
}

func writeCachedMeta(p *catalog.Project, meta *catalog.RepoMeta) error {
	path := cacheFilePath(p)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0644)
}

func fetchGitHubMeta(client *http.Client, owner, repo, token string) *catalog.RepoMeta {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/%s", owner, repo)
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil
	}

	req.Header.Set("Accept", "application/vnd.github.v3+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	var ghRepo struct {
		StargazersCount int `json:"stargazers_count"`
		ForksCount      int `json:"forks_count"`
		License         *struct {
			SpdxID string `json:"spdx_id"`
		} `json:"license"`
		Language        string   `json:"language"`
		Topics          []string `json:"topics"`
		PushedAt        string   `json:"pushed_at"`
		OpenIssuesCount int      `json:"open_issues_count"`
		Archived        bool     `json:"archived"`
	}

	if err := json.Unmarshal(body, &ghRepo); err != nil {
		return nil
	}

	license := ""
	if ghRepo.License != nil {
		license = ghRepo.License.SpdxID
	}

	lastPush := ""
	if ghRepo.PushedAt != "" {
		if t, err := time.Parse(time.RFC3339, ghRepo.PushedAt); err == nil {
			lastPush = t.Format("2006-01-02")
		}
	}

	return &catalog.RepoMeta{
		Stars:      ghRepo.StargazersCount,
		Forks:      ghRepo.ForksCount,
		License:    license,
		Language:   ghRepo.Language,
		Topics:     ghRepo.Topics,
		LastPush:   lastPush,
		OpenIssues: ghRepo.OpenIssuesCount,
		Archived:   ghRepo.Archived,
	}
}

func fetchGitLabMeta(client *http.Client, projectURL string) *catalog.RepoMeta {
	u, err := url.Parse(projectURL)
	if err != nil {
		return nil
	}

	path := strings.Trim(u.Path, "/")
	// Remove tree/branch paths (e.g., /-/tree/main/...)
	if idx := strings.Index(path, "/-/"); idx != -1 {
		path = path[:idx]
	}

	apiURL := fmt.Sprintf("https://gitlab.com/api/v4/projects/%s", url.PathEscape(path))
	resp, err := client.Get(apiURL)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	var glProject struct {
		StarCount  int `json:"star_count"`
		ForksCount int `json:"forks_count"`
		License    *struct {
			Key string `json:"key"`
		} `json:"license"`
		Topics          []string `json:"topics"`
		LastActivityAt  string   `json:"last_activity_at"`
		OpenIssuesCount int      `json:"open_issues_count"`
		Archived        bool     `json:"archived"`
	}

	if err := json.Unmarshal(body, &glProject); err != nil {
		return nil
	}

	license := ""
	if glProject.License != nil {
		license = glProject.License.Key
	}

	lastPush := ""
	if glProject.LastActivityAt != "" {
		if t, err := time.Parse(time.RFC3339, glProject.LastActivityAt); err == nil {
			lastPush = t.Format("2006-01-02")
		}
	}

	return &catalog.RepoMeta{
		Stars:      glProject.StarCount,
		Forks:      glProject.ForksCount,
		License:    license,
		Language:   "Go",
		Topics:     glProject.Topics,
		LastPush:   lastPush,
		OpenIssues: glProject.OpenIssuesCount,
		Archived:   glProject.Archived,
	}
}

func renderProjects(projects []*catalog.Project) error {
	for _, p := range projects {
		projectDir := filepath.Join(outDir, p.CategorySlug, p.Slug)
		if err := mkdirAll(projectDir); err != nil {
			return fmt.Errorf("create project dir %s: %w", projectDir, err)
		}

		projectFile := filepath.Join(projectDir, "index.html")

		buf := bytes.NewBuffer(nil)
		if err := tpl.Lookup("project.tmpl.html").Execute(buf, p); err != nil {
			return fmt.Errorf("render project %s: %w", p.Slug, err)
		}

		doc, err := goquery.NewDocumentFromReader(buf)
		if err != nil {
			return fmt.Errorf("goquery for project %s: %w", p.Slug, err)
		}

		html, err := doc.Html()
		if err != nil {
			return fmt.Errorf("html for project %s: %w", p.Slug, err)
		}

		if err := os.WriteFile(projectFile, []byte(html), 0644); err != nil {
			return fmt.Errorf("write project file %s: %w", p.Slug, err)
		}
	}

	fmt.Printf("Rendered %d project pages\n", len(projects))
	return nil
}
