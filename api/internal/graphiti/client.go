// Package graphiti is Weaver's client for the Graphiti service: the bearer-token
// HTTP API in graphiti/ that keeps one temporal knowledge graph per source
// repository. The memory-graph worker, the status route and curation call it.
package graphiti

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// DefaultTimeout bounds every call but Ingest and Draft.
	DefaultTimeout = 15 * time.Second
	// IngestTimeout bounds Ingest, which waits on the service's LLM extraction.
	IngestTimeout = 10 * time.Minute
	// DraftTimeout bounds Draft, which waits on the service's LLM.
	DraftTimeout = 5 * time.Minute
	// maxBody caps a response read from the service.
	maxBody = 8 << 20
	// unknownKey is the RejectedError key when the body carries none.
	unknownKey = "unknown"
	// groupPrefix starts every group name; the rest is a repository ID in hex.
	groupPrefix = "repo_"
)

var (
	// ErrUnavailable is a dial failure, a timeout or a 5xx from the service.
	ErrUnavailable = errors.New("graphiti is unavailable")
	// ErrTooLarge is the service refusing an episode that exceeds its size cap (413).
	ErrTooLarge = errors.New("episode too large")
	// ErrEpisodeNotFound is the service answering 404 to RemoveEpisode.
	ErrEpisodeNotFound = errors.New("graphiti has no such episode")

	groupPattern = regexp.MustCompile(`^repo_[0-9a-f]{32}$`)
)

// RejectedError is the service answering any other 4xx, a 401 included: a wrong
// token or a malformed request is a fault to fix, not one to retry. Key is the
// service's error key, or "unknown" when the body carries none.
type RejectedError struct {
	Status int
	Key    string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("graphiti rejected the request (%d): %s", e.Status, e.Key)
}

// Health is GET /health: which of the service's dependencies are usable. LLM
// only means configured; the service never calls the LLM to answer.
type Health struct {
	OK       bool `json:"ok"`
	FalkorDB bool `json:"falkordb"`
	Embedder bool `json:"embedder"`
	LLM      bool `json:"llm"`
}

// Entity is a graph node an edge joins.
type Entity struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// Edge is one fact of the graph. The times are nil when the graph holds none.
type Edge struct {
	UUID      string     `json:"uuid"`
	Fact      string     `json:"fact"`
	Name      string     `json:"name"`
	Source    Entity     `json:"source"`
	Target    Entity     `json:"target"`
	ValidAt   *time.Time `json:"valid_at"`
	InvalidAt *time.Time `json:"invalid_at"`
	ExpiredAt *time.Time `json:"expired_at"`
	Episodes  []string   `json:"episodes"`
}

// IngestRequest is POST /groups/{group}/episodes' body: one memory file version.
type IngestRequest struct {
	VersionID         string    `json:"version_id"`
	Path              string    `json:"path"`
	Content           string    `json:"content"`
	Author            string    `json:"author"`
	Agent             *string   `json:"agent"`
	LoomSession       *string   `json:"loom_session"`
	ReferenceTime     time.Time `json:"reference_time"`
	PreviousEpisodeID *string   `json:"previous_episode_id"`
}

// IngestResult is the episode the service created and the edges it touched.
type IngestResult struct {
	EpisodeID string `json:"episode_id"`
	Edges     []Edge `json:"edges"`
}

// UpdatedEdge is an edge that lost an episode but still has others.
type UpdatedEdge struct {
	UUID     string   `json:"uuid"`
	Episodes []string `json:"episodes"`
}

// RemoveResult is what removing an episode did to the graph's edges.
type RemoveResult struct {
	DeletedEdges []string      `json:"deleted_edges"`
	UpdatedEdges []UpdatedEdge `json:"updated_edges"`
}

// DraftFile is one memory file, in a draft request or result.
type DraftFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// DraftFact is a fact a curation issue names and the facts that replaced it.
type DraftFact struct {
	Fact       string   `json:"fact"`
	ReplacedBy []string `json:"replaced_by"`
}

// DraftIssue is one curation finding: Kind is "invalid" or "duplicate".
type DraftIssue struct {
	Kind  string      `json:"kind"`
	Facts []DraftFact `json:"facts"`
}

// DraftRequest is POST /proposals/draft's body.
type DraftRequest struct {
	Files  []DraftFile  `json:"files"`
	Issues []DraftIssue `json:"issues"`
}

// DraftResult is the rewritten files and the service's reason for them.
type DraftResult struct {
	Files  []DraftFile `json:"files"`
	Reason string      `json:"reason"`
}

// Client calls one Graphiti service.
type Client struct {
	baseURL    string
	token      string
	http       *http.Client
	ingestHTTP *http.Client
	draftHTTP  *http.Client
}

// New returns a Client for the service at baseURL, authenticating with token.
func New(baseURL, token string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		http:       &http.Client{Timeout: DefaultTimeout},
		ingestHTTP: &http.Client{Timeout: IngestTimeout},
		draftHTTP:  &http.Client{Timeout: DraftTimeout},
	}
}

// GroupID is the service's group name for a source repository: "repo_" and
// the ID's 32 lowercase hex digits.
func GroupID(repoID uuid.UUID) string {
	return groupPrefix + strings.ReplaceAll(repoID.String(), "-", "")
}

// RepoIDFromGroup is GroupID's inverse; it is false for any other name.
func RepoIDFromGroup(group string) (uuid.UUID, bool) {
	if !groupPattern.MatchString(group) {
		return uuid.UUID{}, false
	}
	id, err := uuid.Parse(strings.TrimPrefix(group, groupPrefix))
	if err != nil {
		return uuid.UUID{}, false
	}
	return id, true
}

// Health reports the service's dependencies. It needs no token, but sends one.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	if err := c.call(ctx, c.http, http.MethodGet, "/health", nil, &h); err != nil {
		return Health{}, err
	}
	return h, nil
}

// Ingest adds one memory file version to the group's graph.
func (c *Client) Ingest(ctx context.Context, group string, req IngestRequest) (*IngestResult, error) {
	req.ReferenceTime = req.ReferenceTime.UTC()
	var out IngestResult
	if err := c.call(ctx, c.ingestHTTP, http.MethodPost, groupPath(group)+"/episodes", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveEpisode removes an episode and the edges only it supported. A 404 is
// ErrEpisodeNotFound.
func (c *Client) RemoveEpisode(ctx context.Context, group, episodeID string) (*RemoveResult, error) {
	var out RemoveResult
	path := groupPath(group) + "/episodes/" + url.PathEscape(episodeID)
	err := c.call(ctx, c.http, http.MethodDelete, path, nil, &out, func(status int) error {
		if status == http.StatusNotFound {
			return ErrEpisodeNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListGroups lists the groups that have a graph.
func (c *Client) ListGroups(ctx context.Context) ([]string, error) {
	var out struct {
		Groups []string `json:"groups"`
	}
	if err := c.call(ctx, c.http, http.MethodGet, "/groups", nil, &out); err != nil {
		return nil, err
	}
	if out.Groups == nil {
		out.Groups = []string{}
	}
	return out.Groups, nil
}

// DropGroup deletes the group's graph. A group with no graph is not an error.
func (c *Client) DropGroup(ctx context.Context, group string) error {
	return c.call(ctx, c.http, http.MethodDelete, groupPath(group), nil, nil)
}

// Draft asks the service's LLM to rewrite memory files so they stop stating
// the facts the issues name.
func (c *Client) Draft(ctx context.Context, req DraftRequest) (*DraftResult, error) {
	// The service's lists are required: a nil slice would marshal as null.
	files := append([]DraftFile{}, req.Files...)
	issues := make([]DraftIssue, 0, len(req.Issues))
	for _, issue := range req.Issues {
		facts := make([]DraftFact, 0, len(issue.Facts))
		for _, f := range issue.Facts {
			facts = append(facts, DraftFact{Fact: f.Fact, ReplacedBy: append([]string{}, f.ReplacedBy...)})
		}
		issues = append(issues, DraftIssue{Kind: issue.Kind, Facts: facts})
	}
	req = DraftRequest{Files: files, Issues: issues}
	var out DraftResult
	if err := c.call(ctx, c.draftHTTP, http.MethodPost, "/proposals/draft", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func groupPath(group string) string {
	return "/groups/" + url.PathEscape(group)
}

// statusOption adjusts how call maps a status; a non-nil error replaces the
// default mapping.
type statusOption func(status int) error

// call sends one request, maps the service's status to the package's errors
// and decodes a 2xx body into out when out is non-nil. It never puts the token
// or a body in an error.
func (c *Client) call(ctx context.Context, hc *http.Client, method, path string, in, out any, opts ...statusOption) error {
	var rdr io.Reader
	if in != nil {
		body, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encoding graphiti request %s %s: %w", method, path, err)
		}
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return fmt.Errorf("building graphiti request %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %s %s: %v", ErrUnavailable, method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("%w: reading %s %s: %v", ErrUnavailable, method, path, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decoding graphiti response %s %s: %w", method, path, err)
		}
		return nil
	}
	for _, opt := range opts {
		if err := opt(resp.StatusCode); err != nil {
			return err
		}
	}
	return statusError(method, path, resp.StatusCode, data)
}

// statusError maps a non-2xx status from the service to the package's errors.
func statusError(method, path string, status int, data []byte) error {
	switch {
	case status == http.StatusRequestEntityTooLarge:
		return ErrTooLarge
	case status >= 400 && status < 500:
		return &RejectedError{Status: status, Key: errorKey(data)}
	default:
		return fmt.Errorf("%w: %s %s answered %d", ErrUnavailable, method, path, status)
	}
}

// errorKey is the service's {"error": "<key>"} key, or "unknown".
func errorKey(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return e.Error
	}
	return unknownKey
}
