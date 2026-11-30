package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	perPage  = 100
	maxPages = 10
)

// Installation is one installation of the App, as GET /app/installations lists it.
type Installation struct {
	ID                  int64
	AccountLogin        string
	AccountType         string // "User" or "Organization" (other values are possible for enterprises)
	RepositorySelection string // "all" or "selected"
	Suspended           bool
}

// Repo is a repository an installation can access.
type Repo struct {
	FullName    string
	HTMLURL     string
	Description string
	Private     bool
	Archived    bool
}

// ListInstallations lists the App's installations, following pagination for
// at most maxPages pages. complete is false when the cap stopped it.
func (c *Client) ListInstallations(ctx context.Context) ([]Installation, bool, error) {
	next := fmt.Sprintf("%s/app/installations?per_page=%d", c.baseURL, perPage)
	var out []Installation
	for page := 0; page < maxPages && next != ""; page++ {
		appJWT, err := c.appJWT()
		if err != nil {
			return nil, false, err
		}
		var body []struct {
			ID      int64 `json:"id"`
			Account struct {
				Login string `json:"login"`
				Type  string `json:"type"`
			} `json:"account"`
			RepositorySelection string     `json:"repository_selection"`
			SuspendedAt         *time.Time `json:"suspended_at"`
		}
		next, err = c.getPage(ctx, next, appJWT, appError, &body)
		if err != nil {
			return nil, false, fmt.Errorf("listing github app installations: %w", err)
		}
		for _, in := range body {
			out = append(out, Installation{
				ID:                  in.ID,
				AccountLogin:        in.Account.Login,
				AccountType:         in.Account.Type,
				RepositorySelection: in.RepositorySelection,
				Suspended:           in.SuspendedAt != nil,
			})
		}
	}
	return out, next == "", nil
}

// ListInstallationRepos lists the repositories installationID can access,
// with an installation token, for at most maxPages pages. truncated is true
// when the cap stopped it. A rejected token is dropped from the cache.
func (c *Client) ListInstallationRepos(ctx context.Context, installationID int64) ([]Repo, bool, error) {
	next := fmt.Sprintf("%s/installation/repositories?per_page=%d", c.baseURL, perPage)
	var out []Repo
	for page := 0; page < maxPages && next != ""; page++ {
		token, err := c.Token(ctx, installationID)
		if err != nil {
			return nil, false, err
		}
		var body struct {
			Repositories []struct {
				FullName    string  `json:"full_name"`
				HTMLURL     string  `json:"html_url"`
				Description *string `json:"description"`
				Private     bool    `json:"private"`
				Archived    bool    `json:"archived"`
			} `json:"repositories"`
		}
		next, err = c.getPage(ctx, next, token, installationError, &body)
		if err != nil {
			c.forget(installationID)
			return nil, false, fmt.Errorf("listing installation repositories: %w", err)
		}
		for _, r := range body.Repositories {
			repo := Repo{FullName: r.FullName, HTMLURL: r.HTMLURL, Private: r.Private, Archived: r.Archived}
			if r.Description != nil {
				repo.Description = *r.Description
			}
			out = append(out, repo)
		}
	}
	return out, next != "", nil
}

// getPage GETs endpoint with bearer, maps a non-200 with mapErr, decodes the
// body into v, and returns the next page's URL ("" on the last page).
func (c *Client) getPage(ctx context.Context, endpoint, bearer string, mapErr func(*http.Response) error, v any) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, endpoint, bearer)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", mapErr(resp)
	}
	if err := decode(resp, v); err != nil {
		return "", err
	}
	return c.nextLink(resp.Header), nil
}

// nextLink returns the rel="next" URL from a Link header, only when it points
// at baseURL, so a forged header cannot send the App's credentials elsewhere.
func (c *Client) nextLink(h http.Header) string {
	for _, part := range strings.Split(h.Get("Link"), ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(segs[0]), "<>")
		for _, param := range segs[1:] {
			if strings.TrimSpace(param) == `rel="next"` && strings.HasPrefix(target, c.baseURL+"/") {
				return target
			}
		}
	}
	return ""
}
