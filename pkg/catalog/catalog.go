// Package catalog parses the awesome-go README into structured, categorized
// project data. It is the shared extraction layer used both by the static-site
// generator (main.go) and by out-of-band tooling such as cmd/gather.
//
// The parsing reuses the same goquery + pkg/markdown pipeline as the site
// build, so callers get category context and both GitHub and GitLab links
// without re-implementing README parsing.
package catalog

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/avelino/awesome-go/pkg/markdown"
	"github.com/avelino/awesome-go/pkg/slug"
)

// Link contains info about an awesome-go entry.
type Link struct {
	Title       string
	URL         string
	Description string
	ProjectSlug string // non-empty if project page exists → internal link
}

// Category describes a link category.
type Category struct {
	Title       string
	Slug        string
	Description string
	Links       []Link
}

// RepoMeta holds metadata fetched from the GitHub/GitLab APIs.
type RepoMeta struct {
	Stars      int      `json:"stars"`
	Forks      int      `json:"forks"`
	License    string   `json:"license"`
	Language   string   `json:"language"`
	Topics     []string `json:"topics"`
	LastPush   string   `json:"last_push"`
	OpenIssues int      `json:"open_issues"`
	Archived   bool     `json:"archived"`
	FetchedAt  string   `json:"fetched_at"`
}

// Project represents an individual project extracted from the README.
type Project struct {
	Title         string
	URL           string
	Description   string
	Slug          string
	Host          string // "github" or "gitlab"
	Owner         string
	Repo          string
	Meta          *RepoMeta
	CategoryTitle string
	CategorySlug  string
	Related       []Link
}

// LoadFromReadme reads a README markdown file, renders it, and returns the
// extracted categories together with the flattened, categorized projects. It
// is the one-call convenience wrapper around the goquery pipeline.
func LoadFromReadme(readmePath string) (map[string]Category, []*Project, error) {
	input, err := os.ReadFile(readmePath)
	if err != nil {
		return nil, nil, fmt.Errorf("read readme: %w", err)
	}

	html, err := markdown.ToHTML(input)
	if err != nil {
		return nil, nil, fmt.Errorf("render markdown: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(html))
	if err != nil {
		return nil, nil, fmt.Errorf("create goquery instance: %w", err)
	}

	categories, err := ExtractCategories(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("extract categories: %w", err)
	}

	projects := BuildProjects(categories)
	return categories, projects, nil
}

// isHTTP reports whether u is an http(s) URL. Checking the host is not enough,
// since a script URL can carry an allowed one:
// javascript://github.com/a/b%0aalert(1).
func isHTTP(u *url.URL) bool {
	return u.Scheme == "https" || u.Scheme == "http"
}

// ParseRepoURL extracts host, owner, and repo from a GitHub or GitLab URL.
func ParseRepoURL(rawURL string) (host, owner, repo string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", "", false
	}

	if !isHTTP(u) {
		return "", "", "", false
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")

	switch u.Hostname() {
	case "github.com":
		if len(parts) < 2 {
			return "", "", "", false
		}
		return "github", parts[0], parts[1], true
	case "gitlab.com":
		if len(parts) < 2 {
			return "", "", "", false
		}
		return "gitlab", parts[0], parts[len(parts)-1], true
	}

	return "", "", "", false
}

// ExtractCategories walks the rendered README document and returns a map of
// category anchor selector → Category.
func ExtractCategories(doc *goquery.Document) (map[string]Category, error) {
	categories := make(map[string]Category)
	var rootErr error

	contentsHeading := doc.Find("body #contents")
	// Support both direct <ul> sibling and <ul> wrapped in <details>
	contentsList := contentsHeading.NextFiltered("ul")
	if contentsList.Length() == 0 {
		contentsList = contentsHeading.NextFiltered("details").Find("ul").First()
	}

	contentsList.
		Find("ul").
		EachWithBreak(func(_ int, selUl *goquery.Selection) bool {
			if rootErr != nil {
				return false
			}

			selUl.
				Find("li a").
				EachWithBreak(func(_ int, s *goquery.Selection) bool {
					selector, exists := s.Attr("href")
					if !exists {
						return true
					}

					category, err := extractCategory(doc, selector)
					if err != nil {
						// Skip entries without links (e.g. #contents, #awesome-go)
						return true
					}

					categories[selector] = *category

					return true
				})

			return true
		})

	if rootErr != nil {
		return nil, fmt.Errorf("extract categories: %w", rootErr)
	}

	return categories, nil
}

func extractCategory(doc *goquery.Document, selector string) (*Category, error) {
	var category Category
	var err error

	doc.Find(selector).EachWithBreak(func(_ int, selCatHeader *goquery.Selection) bool {
		selDescr := selCatHeader.NextFiltered("p")
		// Collect only the link lists that belong to THIS heading: siblings up
		// to the next heading of any level. Bounding by "h2" alone (as an
		// earlier version did) made each sub-category swallow the lists of all
		// following sub-categories, duplicating every project into its
		// ancestor/sibling categories.
		ul := selCatHeader.NextUntil("h1, h2, h3, h4, h5, h6").Filter("ul")

		var links []Link
		ul.Find("li").Each(func(_ int, selLi *goquery.Selection) {
			// A section's last item can absorb the "back to top" link that
			// follows it (markdown lazy continuation). Work on a clone: the
			// site build renders doc again after extraction.
			selLi = selLi.Clone()
			selLi.Find(`a[href="#contents"]`).Remove()

			// The entry is the first link; later ones belong to the description.
			selLink := selLi.Find("a").First()
			linkURL, _ := selLink.Attr("href")
			// Templates put this straight into an href, so let only web links by.
			if u, err := url.Parse(linkURL); err != nil || !isHTTP(u) {
				linkURL = ""
			}
			link := Link{
				Title: selLink.Text(),
				// FIXME(kazhuravlev): Title contains only title but
				// 	description contains Title + description
				Description: strings.TrimSpace(selLi.Text()),
				URL:         linkURL,
			}
			links = append(links, link)
		})

		// FIXME: In this case we would have an empty category in main index.html with link to 404 page.
		if len(links) == 0 {
			err = errors.New("category does not contain links")
			return false
		}

		category = Category{
			Slug:        slug.Generate(selCatHeader.Text()),
			Title:       selCatHeader.Text(),
			Description: selDescr.Text(),
			Links:       links,
		}

		return true
	})

	if err != nil {
		return nil, fmt.Errorf("build a category: %w", err)
	}

	return &category, nil
}

// BuildProjects creates Project structs from category links, assigns internal
// link slugs, and populates each project's Related siblings (up to 10 per
// category). It mutates the passed categories map to record ProjectSlug on
// each link.
func BuildProjects(categories map[string]Category) []*Project {
	var projects []*Project

	for key, cat := range categories {
		for i, link := range cat.Links {
			host, owner, repo, ok := ParseRepoURL(link.URL)
			if !ok {
				continue
			}

			projectSlug := slug.Generate(repo + "-" + owner + "-" + host)
			cat.Links[i].ProjectSlug = projectSlug

			p := &Project{
				Title:         link.Title,
				URL:           link.URL,
				Description:   link.Description,
				Slug:          projectSlug,
				Host:          host,
				Owner:         owner,
				Repo:          repo,
				CategoryTitle: cat.Title,
				CategorySlug:  cat.Slug,
			}
			projects = append(projects, p)
		}
		categories[key] = cat
	}

	// Populate Related: group by category, pick up to 10 siblings
	byCat := make(map[string][]*Project)
	for _, p := range projects {
		byCat[p.CategorySlug] = append(byCat[p.CategorySlug], p)
	}
	for _, p := range projects {
		var related []Link
		for _, s := range byCat[p.CategorySlug] {
			if s.Slug == p.Slug {
				continue
			}
			related = append(related, Link{
				Title:       s.Title,
				URL:         s.URL,
				Description: s.Description,
				ProjectSlug: s.Slug,
			})
			if len(related) >= 10 {
				break
			}
		}
		p.Related = related
	}

	return projects
}
