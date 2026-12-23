package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/avelino/awesome-go/pkg/catalog"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var aliasRE = regexp.MustCompile(`(r\d+): repository\(owner: "o", name: "([^"]+)"\)`)

// fakeGitHub answers like GitHub does: HTTP 200 even when individual repos
// fail, with a null (or partial) entry plus a typed error for its alias.
func fakeGitHub(t *testing.T, requests *int) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		*requests++
		var req GraphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		matches := aliasRE.FindAllStringSubmatch(req.Query, -1)
		alone := len(matches) == 1

		var data, errs []string
		fail := func(alias, value, kind, path string) {
			data = append(data, fmt.Sprintf(`%q:%s`, alias, value))
			errs = append(errs, fmt.Sprintf(`{"type":%q,"path":[%q%s],"message":"x"}`, kind, alias, path))
		}
		for _, m := range matches {
			alias, name := m[1], m[2]
			ok := fmt.Sprintf(`{"nameWithOwner":"o/%s","stargazerCount":7}`, name)
			switch {
			case name == "gone":
				fail(alias, "null", "NOT_FOUND", "")
			case name == "broken", name == "slow" && !alone:
				fail(alias, "null", "TIMEOUT", "")
			case name == "partial" && !alone:
				fail(alias, `{"nameWithOwner":"o/partial"}`, "TIMEOUT", `,"releases","nodes",0`)
			default:
				data = append(data, fmt.Sprintf(`%q:%s`, alias, ok))
			}
		}
		body := fmt.Sprintf(`{"data":{%s},"errors":[%s]}`, strings.Join(data, ","), strings.Join(errs, ","))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
}

func TestFetchAllRetriesReposLostToPartialErrors(t *testing.T) {
	var projects []*catalog.Project
	for _, name := range []string{"fine", "slow", "partial", "gone", "broken"} {
		projects = append(projects, &catalog.Project{Host: "github", Owner: "o", Repo: name})
	}

	requests := 0
	f := NewFetcher("token")
	f.HTTPClient = fakeGitHub(t, &requests)
	got, errs := f.FetchAll(context.Background(), projects)

	for _, name := range []string{"fine", "slow", "partial"} {
		if got["o/"+name].StargazerCount != 7 {
			t.Errorf("%s: got %+v, want complete metrics", name, got["o/"+name])
		}
	}
	for _, name := range []string{"gone", "broken"} {
		if _, ok := got["o/"+name]; ok {
			t.Errorf("%s: unexpectedly present", name)
		}
	}
	// Only the live-but-failing repo is reported; a deleted one is expected.
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "o/broken") {
		t.Errorf("errs = %v, want exactly one, for o/broken", errs)
	}
	if requests > 8 {
		t.Errorf("made %d requests; retries should cover only the failed repos", requests)
	}
}
