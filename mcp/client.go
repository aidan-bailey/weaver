package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Client is an HTTP client for the Weaver REST API.
type Client struct {
	baseURL    string
	apiKey     string
	namespace  string // active namespace slug (empty = default)
	httpClient *http.Client
}

// NewClient creates a new Weaver API client.
func NewClient(baseURL, apiKey, namespace string) *Client {
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKey:    apiKey,
		namespace: namespace,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Namespace is the API response for a namespace.
type Namespace struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	IsDefault   bool   `json:"is_default"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// --- Response types ---

type apiResponse struct {
	Data json.RawMessage `json:"data"`
	Meta *listMeta       `json:"meta,omitempty"`
}

type apiError struct {
	Error struct {
		Code     string            `json:"code"`
		ErrorKey string            `json:"error_key"`
		Message  string            `json:"message"`
		Params   map[string]string `json:"params"`
	} `json:"error"`
}

type listMeta struct {
	Cursor  *string `json:"cursor"`
	HasMore bool    `json:"has_more"`
	Total   int     `json:"total"`
}

// kindAgent is the API's "kind" for a user that stands for an agent.
const kindAgent = "agent"

type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	GlobalRole  string `json:"global_role"`
	Kind        string `json:"kind"`
}

type Project struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Key               string  `json:"key"`
	Description       *string `json:"description,omitempty"`
	DefaultWorkflowID *string `json:"default_workflow_id,omitempty"`
	ItemCounter       int     `json:"item_counter"`
	MemberCount       int     `json:"member_count,omitempty"`
	OpenCount         int     `json:"open_count,omitempty"`
	InProgressCount   int     `json:"in_progress_count,omitempty"`
	NamespaceSlug     string  `json:"namespace_slug,omitempty"` // the real slug: `default`, never `d`
	CreatedAt         string  `json:"created_at"`
	UpdatedAt         string  `json:"updated_at"`
}

type ParentSummary struct {
	ID             string `json:"id"`
	ProjectKey     string `json:"project_key"`
	ItemNumber     int    `json:"item_number"`
	DisplayID      string `json:"display_id"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	StatusCategory string `json:"status_category"`
}

type SubItemSummary struct {
	Total     int `json:"total"`
	Completed int `json:"completed"`
	Blocked   int `json:"blocked"`
}

// BlockerSummary counts a work item's open blockers.
type BlockerSummary struct {
	Open int `json:"open"`
}

// WorkItemWarning is advice the API returns alongside a successful update.
type WorkItemWarning struct {
	Code           string   `json:"code"`
	Blockers       []string `json:"blockers"`
	HiddenBlockers int      `json:"hidden_blockers"`
}

type SubItemDetail struct {
	ID                  string          `json:"id"`
	ProjectID           string          `json:"project_id"`
	ProjectKey          string          `json:"project_key"`
	ItemNumber          int             `json:"item_number"`
	DisplayID           string          `json:"display_id"`
	Type                string          `json:"type"`
	Title               string          `json:"title"`
	Status              string          `json:"status"`
	StatusCategory      string          `json:"status_category"`
	Priority            string          `json:"priority"`
	AssigneeID          *string         `json:"assignee_id,omitempty"`
	AssigneeDisplayName *string         `json:"assignee_display_name,omitempty"`
	Position            int             `json:"position"`
	SubItemSummary      *SubItemSummary `json:"sub_item_summary,omitempty"`
}

type SubItemList struct {
	Items     []SubItemDetail `json:"items"`
	Total     int             `json:"total"`
	Completed int             `json:"completed"`
}

type WorkItem struct {
	ID             string          `json:"id"`
	ProjectKey     string          `json:"project_key"`
	ItemNumber     int             `json:"item_number"`
	DisplayID      string          `json:"display_id"`
	URL            string          `json:"url,omitempty"`
	Type           string          `json:"type"`
	Title          string          `json:"title"`
	Description    *string         `json:"description,omitempty"`
	Status         string          `json:"status"`
	Priority       string          `json:"priority"`
	AssigneeID     *string         `json:"assignee_id,omitempty"`
	ReporterID     string          `json:"reporter_id"`
	ReporterName   string          `json:"reporter_name,omitempty"`
	QueueID        *string         `json:"queue_id,omitempty"`
	MilestoneID    *string         `json:"milestone_id,omitempty"`
	ParentID       *string         `json:"parent_id,omitempty"`
	Parent         *ParentSummary  `json:"parent,omitempty"`
	SubItemSummary *SubItemSummary `json:"sub_item_summary,omitempty"`
	BlockerSummary *BlockerSummary `json:"blocker_summary,omitempty"`
	// OpenFindingsCount is how many open item-check findings the item shows;
	// zero when the feature is off.
	OpenFindingsCount int `json:"open_findings_count"`
	// Repositories is set on list rows only; one item's links come from ListItemRepos.
	Repositories     []ItemRepoSummary `json:"repositories,omitempty"`
	EstimatedSeconds *int              `json:"estimated_seconds,omitempty"`
	Warnings         []WorkItemWarning `json:"warnings,omitempty"` // PATCH responses only
	Visibility       string            `json:"visibility"`
	Labels           []string          `json:"labels"`
	Complexity       *string           `json:"complexity,omitempty"`
	DueDate          *string           `json:"due_date,omitempty"`
	ResolvedAt       *string           `json:"resolved_at,omitempty"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`

	// Set only on rows of the global list (GET /api/v1/items).
	NamespaceSlug  string `json:"namespace_slug,omitempty"`
	NamespaceName  string `json:"namespace_name,omitempty"`
	ProjectName    string `json:"project_name,omitempty"`
	StatusCategory string `json:"status_category,omitempty"`
}

// ItemRepoSummary is a linked repository as a work item list row carries it.
type ItemRepoSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type WorkItemList struct {
	Items   []WorkItem `json:"items"`
	Cursor  *string    `json:"cursor"`
	HasMore bool       `json:"has_more"`
	Total   int        `json:"total"`
}

type Comment struct {
	ID         string  `json:"id"`
	AuthorID   *string `json:"author_id,omitempty"`
	Body       string  `json:"body"`
	Visibility string  `json:"visibility"`
	EditCount  int     `json:"edit_count"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
	// ViaAgent is the assistant agent that wrote the comment; nil when a person did.
	ViaAgent *ViaAgent `json:"via_agent,omitempty"`
}

// ViaAgent names the assistant agent behind a comment.
type ViaAgent struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type Workflow struct {
	ID          string           `json:"id"`
	ProjectID   *string          `json:"project_id,omitempty"`
	Name        string           `json:"name"`
	Description *string          `json:"description,omitempty"`
	IsDefault   bool             `json:"is_default"`
	Statuses    []WorkflowStatus `json:"statuses"`
	// AgentMovesItems is whether agent sessions move items of the workflow.
	AgentMovesItems bool   `json:"agent_moves_items"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type WorkflowStatus struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name"`
	Category    string  `json:"category"`
	Position    int     `json:"position"`
	Color       *string `json:"color,omitempty"`
}

// SearchResult represents a single result from the /api/v1/search endpoint.
type SearchResult struct {
	EntityType    string  `json:"entity_type"`
	EntityID      string  `json:"entity_id"`
	ProjectKey    string  `json:"project_key,omitempty"`
	ItemNumber    *int    `json:"item_number,omitempty"`
	NamespaceSlug string  `json:"namespace_slug,omitempty"`
	ResourcePath  string  `json:"resource_path,omitempty"`
	URL           string  `json:"url,omitempty"`
	Status        string  `json:"status,omitempty"`
	Score         float64 `json:"score"`
	Content       string  `json:"snippet"`
}

// SearchParams are the /api/v1/search query parameters; zero values are omitted.
type SearchParams struct {
	Query, EntityTypes, Project, Namespace string // EntityTypes is comma-separated
	Limit                                  int
}

// SearchSection is the fts or semantic half of a /api/v1/search response.
type SearchSection struct {
	Results   []SearchResult `json:"results"`
	Available bool           `json:"available"` // semantic only
	Status    string         `json:"status"`    // semantic only: "complete" or "error"
}

// SearchResponse is a /api/v1/search response: full-text and semantic hits.
type SearchResponse struct {
	FTS      SearchSection `json:"fts"`
	Semantic SearchSection `json:"semantic"`
}

// nsPrefix returns the namespace path prefix for project-scoped API routes.
func (c *Client) nsPrefix() string {
	if c.namespace != "" && c.namespace != "default" {
		return "/" + c.namespace
	}
	return "/default"
}

// --- API methods ---

func (c *Client) doRequest(method, path string, body interface{}) ([]byte, error) {
	return c.doRequestContext(context.Background(), method, path, body)
}

// doRequestContext is doRequest bound to ctx: cancelling it abandons the
// request, which the client's own timeout cannot shorten.
func (c *Client) doRequestContext(ctx context.Context, method, path string, body interface{}) ([]byte, error) {
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		var apiErr apiError
		if json.Unmarshal(respBody, &apiErr) == nil && apiErr.Error.Message != "" {
			return nil, newAPIError(apiErr, resp.StatusCode)
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	return respBody, nil
}

// APIError is an error the API answered with: its status, and the key and
// message of its body. Error is formatAPIError's line.
type APIError struct {
	Status  int
	Key     string // "" for an error without one
	Message string
	line    string
}

func (e *APIError) Error() string { return e.line }

func newAPIError(body apiError, status int) *APIError {
	return &APIError{Status: status, Key: body.Error.ErrorKey, Message: body.Error.Message, line: formatAPIError(body, status)}
}

// formatAPIError renders an API error as "<message> (HTTP <code>)". A keyed
// error adds its key and params, sorted by name, so a caller can tell one
// failure from another with the same status: "<message> (HTTP 400, error_key
// k, a=1, b=2)".
func formatAPIError(apiErr apiError, status int) string {
	e := apiErr.Error
	if e.ErrorKey == "" {
		return fmt.Sprintf("%s (HTTP %d)", e.Message, status)
	}
	details := fmt.Sprintf("HTTP %d, error_key %s", status, e.ErrorKey)
	for _, k := range slices.Sorted(maps.Keys(e.Params)) {
		details += fmt.Sprintf(", %s=%s", k, e.Params[k])
	}
	return fmt.Sprintf("%s (%s)", e.Message, details)
}

func (c *Client) GetMe() (*User, error) {
	data, err := c.doRequest("GET", "/api/v1/auth/me", nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var user User
	if err := json.Unmarshal(resp.Data, &user); err != nil {
		return nil, fmt.Errorf("decode user: %w", err)
	}
	return &user, nil
}

func (c *Client) ListNamespaces() ([]Namespace, error) {
	data, err := c.doRequest("GET", "/api/v1/namespaces", nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var namespaces []Namespace
	if err := json.Unmarshal(resp.Data, &namespaces); err != nil {
		return nil, fmt.Errorf("decode namespaces: %w", err)
	}
	return namespaces, nil
}

// SearchAll calls /api/v1/search and returns both its full-text and semantic
// sections. The endpoint ignores the client's namespace; Namespace narrows it.
func (c *Client) SearchAll(p SearchParams) (*SearchResponse, error) {
	q := url.Values{}
	q.Set("q", p.Query)
	if p.EntityTypes != "" {
		q.Set("entity_type", p.EntityTypes)
	}
	if p.Project != "" {
		q.Set("project", p.Project)
	}
	if p.Namespace != "" {
		q.Set("namespace", p.Namespace)
	}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	data, err := c.doRequest("GET", "/api/v1/search?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data SearchResponse `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode search response: %w", err)
	}
	return &resp.Data, nil
}

func (c *Client) GetProject(key string) (*Project, error) {
	data, err := c.doRequest("GET", "/api/v1"+c.nsPrefix()+"/projects/"+url.PathEscape(key), nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var project Project
	if err := json.Unmarshal(resp.Data, &project); err != nil {
		return nil, fmt.Errorf("decode project: %w", err)
	}
	return &project, nil
}

func (c *Client) GetWorkItem(projectKey string, itemNumber int) (*WorkItem, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var item WorkItem
	if err := json.Unmarshal(resp.Data, &item); err != nil {
		return nil, fmt.Errorf("decode work item: %w", err)
	}
	return &item, nil
}

func (c *Client) UpdateWorkItem(projectKey string, itemNumber int, updates map[string]interface{}) (*WorkItem, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("PATCH", path, updates)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var item WorkItem
	if err := json.Unmarshal(resp.Data, &item); err != nil {
		return nil, fmt.Errorf("decode work item: %w", err)
	}
	return &item, nil
}

func (c *Client) ListComments(projectKey string, itemNumber int) ([]Comment, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/comments", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var comments []Comment
	if err := json.Unmarshal(resp.Data, &comments); err != nil {
		return nil, fmt.Errorf("decode comments: %w", err)
	}
	return comments, nil
}

type CreateCommentParams struct {
	Body       string `json:"body"`
	Visibility string `json:"visibility,omitempty"`
}

func (c *Client) CreateComment(projectKey string, itemNumber int, params CreateCommentParams) (*Comment, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/comments", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var comment Comment
	if err := json.Unmarshal(resp.Data, &comment); err != nil {
		return nil, fmt.Errorf("decode comment: %w", err)
	}
	return &comment, nil
}

func (c *Client) ListWorkflows() ([]Workflow, error) {
	data, err := c.doRequest("GET", "/api/v1/admin/workflows", nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var workflows []Workflow
	if err := json.Unmarshal(resp.Data, &workflows); err != nil {
		return nil, fmt.Errorf("decode workflows: %w", err)
	}
	return workflows, nil
}

type Attachment struct {
	ID          string `json:"id"`
	UploaderID  string `json:"uploader_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Comment     string `json:"comment"`
	DownloadURL string `json:"download_url"`
	CreatedAt   string `json:"created_at"`
}

// UploadAttachment uploads a local file, sent as application/octet-stream.
func (c *Client) UploadAttachment(projectKey string, itemNumber int, filePath, comment string) (*Attachment, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer f.Close()
	return c.uploadAttachment(projectKey, itemNumber, filepath.Base(filePath), "application/octet-stream", f, comment)
}

// UploadAttachmentContent uploads content held in memory as filename, of
// contentType.
func (c *Client) UploadAttachmentContent(projectKey string, itemNumber int, filename, contentType string, content []byte, comment string) (*Attachment, error) {
	return c.uploadAttachment(projectKey, itemNumber, filename, contentType, bytes.NewReader(content), comment)
}

// uploadAttachment sends r as the item's new attachment: one multipart file
// part named filename, of contentType, and the comment when there is one.
func (c *Client) uploadAttachment(projectKey string, itemNumber int, filename, contentType string, r io.Reader, comment string) (*Attachment, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("file", filename)},
		"Content-Type":        {contentType},
	})
	if err != nil {
		return nil, fmt.Errorf("create form file: %w", err)
	}
	if _, err := io.Copy(part, r); err != nil {
		return nil, fmt.Errorf("copy file: %w", err)
	}

	if comment != "" {
		if err := writer.WriteField("comment", comment); err != nil {
			return nil, fmt.Errorf("write comment field: %w", err)
		}
	}

	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/attachments", url.PathEscape(projectKey), itemNumber)
	req, err := http.NewRequest("POST", c.baseURL+path, &body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	// Use a longer timeout for file uploads
	uploadClient := &http.Client{Timeout: 2 * time.Minute}
	resp, err := uploadClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upload failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		var apiErr apiError
		if json.Unmarshal(respBody, &apiErr) == nil && apiErr.Error.Message != "" {
			return nil, newAPIError(apiErr, resp.StatusCode)
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	var apiResp apiResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var attachment Attachment
	if err := json.Unmarshal(apiResp.Data, &attachment); err != nil {
		return nil, fmt.Errorf("decode attachment: %w", err)
	}
	return &attachment, nil
}

type Event struct {
	ID        string                 `json:"id"`
	EventType string                 `json:"event_type"`
	Actor     *EventActor            `json:"actor,omitempty"`
	FieldName *string                `json:"field_name,omitempty"`
	OldValue  *string                `json:"old_value,omitempty"`
	NewValue  *string                `json:"new_value,omitempty"`
	Metadata  map[string]interface{} `json:"metadata"`
	CreatedAt string                 `json:"created_at"`
}

type EventActor struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type Relation struct {
	ID              string `json:"id"`
	SourceDisplayID string `json:"source_display_id"`
	SourceTitle     string `json:"source_title"`
	TargetDisplayID string `json:"target_display_id"`
	TargetTitle     string `json:"target_title"`
	RelationType    string `json:"relation_type"`
	CreatedBy       string `json:"created_by"`
	CreatedAt       string `json:"created_at"`
}

func (c *Client) ListEvents(projectKey string, itemNumber int) ([]Event, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/events", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var events []Event
	if err := json.Unmarshal(resp.Data, &events); err != nil {
		return nil, fmt.Errorf("decode events: %w", err)
	}
	return events, nil
}

func (c *Client) CreateRelation(projectKey string, itemNumber int, targetDisplayID, relationType string) (*Relation, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/relations", url.PathEscape(projectKey), itemNumber)
	params := map[string]string{
		"target_display_id": targetDisplayID,
		"relation_type":     relationType,
	}
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var relation Relation
	if err := json.Unmarshal(resp.Data, &relation); err != nil {
		return nil, fmt.Errorf("decode relation: %w", err)
	}
	return &relation, nil
}

// Finding is an item-check finding as the item asked about shows it:
// Statement is that item's side, OtherStatement the other item's
// (findingResponse in api/internal/handler/workitem_findings.go).
type Finding struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	Confidence     string `json:"confidence"`
	Explanation    string `json:"explanation"`
	Statement      string `json:"statement"`
	OtherStatement string `json:"other_statement"`
	Other          struct {
		DisplayID string `json:"display_id"`
		Title     string `json:"title"`
		Status    string `json:"status"`
	} `json:"other"`
}

// ListFindings lists the item's open findings (no include_dismissed).
func (c *Client) ListFindings(projectKey string, itemNumber int) ([]Finding, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/findings", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var findings []Finding
	if err := json.Unmarshal(resp.Data, &findings); err != nil {
		return nil, fmt.Errorf("decode findings: %w", err)
	}
	return findings, nil
}

func (c *Client) ListRelations(projectKey string, itemNumber int) ([]Relation, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/relations", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var relations []Relation
	if err := json.Unmarshal(resp.Data, &relations); err != nil {
		return nil, fmt.Errorf("decode relations: %w", err)
	}
	return relations, nil
}

// SourceRepo is a source repository as the API returns it.
type SourceRepo struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	FullName      *string `json:"full_name,omitempty"`
	URL           string  `json:"url"`
	Provider      string  `json:"provider"`
	Description   *string `json:"description"`
	DefaultBranch *string `json:"default_branch"`
	Visibility    *string `json:"visibility"`
	Archived      *bool   `json:"archived"`
	SyncStatus    string  `json:"sync_status"`
	NamespaceSlug string  `json:"namespace_slug,omitempty"` // set on the cross-namespace list
	Assigned      *bool   `json:"assigned,omitempty"`       // set on a work item's links only
	// CodeIntelligence is the repository's switch for the symbol tools.
	CodeIntelligence bool `json:"code_intelligence"`
}

func (c *Client) ListProjectRepos(projectKey string) ([]SourceRepo, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/repositories", url.PathEscape(projectKey))
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var repos []SourceRepo
	if err := json.Unmarshal(resp.Data, &repos); err != nil {
		return nil, fmt.Errorf("decode repositories: %w", err)
	}
	return repos, nil
}

func (c *Client) LinkItemRepo(projectKey string, itemNumber int, repoID string) (*SourceRepo, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/repositories", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("POST", path, map[string]string{"repository_id": repoID})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var repo SourceRepo
	if err := json.Unmarshal(resp.Data, &repo); err != nil {
		return nil, fmt.Errorf("decode repository: %w", err)
	}
	return &repo, nil
}

// ListItemRepos lists the repositories linked to a work item.
func (c *Client) ListItemRepos(projectKey string, itemNumber int) ([]SourceRepo, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/repositories", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var repos []SourceRepo
	if err := json.Unmarshal(resp.Data, &repos); err != nil {
		return nil, fmt.Errorf("decode repositories: %w", err)
	}
	return repos, nil
}

// SplitItemInput is one item of a split: the linked repository it takes and an
// optional title (the API's default is "<title> (<repo>)").
type SplitItemInput struct {
	SourceRepositoryID string `json:"source_repository_id"`
	Title              string `json:"title,omitempty"`
}

// SplitWorkItem splits a work item into one new item per linked repository,
// each blocking the original. items must list every linked repository once.
func (c *Client) SplitWorkItem(projectKey string, itemNumber int, items []SplitItemInput) ([]WorkItem, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/split", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("POST", path, map[string]any{"items": items})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var out struct {
		Items []WorkItem `json:"items"`
	}
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return nil, fmt.Errorf("decode split items: %w", err)
	}
	return out.Items, nil
}

// Screen is the part of the API's reply to a shown screen that the tool names
// (api/internal/model/assistant_screen.go, AssistantScreen without its html).
type Screen struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// ShowScreen stores a screen on the assistant chat the client's key belongs to.
func (c *Client) ShowScreen(title, html string) (*Screen, error) {
	data, err := c.doRequest("POST", "/api/v1/assistant/screens", map[string]string{"title": title, "html": html})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var out Screen
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return nil, fmt.Errorf("decode screen: %w", err)
	}
	return &out, nil
}

// AgentPullRequest is the part of the API's reply to an agent's pull request
// that the tool names (agentPullRequestResponse in
// api/internal/handler/pull_request.go): the pull request detail's fields it
// prints, plus already_open, url and github_url (null until Weaver has opened
// the pull request on GitHub).
type AgentPullRequest struct {
	Number       int     `json:"number"`
	Title        string  `json:"title"`
	HeadCommit   *string `json:"head_commit"`
	OpenedCommit *string `json:"opened_commit"`
	AlreadyOpen  bool    `json:"already_open"`
	URL          string  `json:"url"`
	GitHubURL    *string `json:"github_url"`
}

// OpenAgentPullRequest opens a pull request for the session the client's key
// belongs to, or returns the one it already has open.
func (c *Client) OpenAgentPullRequest(ctx context.Context, title, description string) (*AgentPullRequest, error) {
	data, err := c.doRequestContext(ctx, "POST", "/api/v1/user/agent-pull-request", map[string]string{"title": title, "description": description})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var out AgentPullRequest
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return nil, fmt.Errorf("decode pull request: %w", err)
	}
	return &out, nil
}

func (c *Client) UnlinkItemRepo(projectKey string, itemNumber int, repoID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/repositories/%s",
		url.PathEscape(projectKey), itemNumber, url.PathEscape(repoID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// Label is a label record as GET .../projects/{key}/labels returns it
// (labelResponse in api/internal/handler/label.go).
type Label struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Color          string `json:"color"`
	Description    string `json:"description"`
	Scope          string `json:"scope"` // global, namespace, project or repository
	RepositoryName string `json:"repository_name,omitempty"`
	ItemCount      int    `json:"item_count"`
}

// QualifiedName is the name a request accepts and a work item lists: a
// repository's label is written <repository>/<label>, any other by its name.
func (l Label) QualifiedName() string {
	if l.RepositoryName != "" {
		return l.RepositoryName + "/" + l.Name
	}
	return l.Name
}

// ListProjectLabels lists every label that reaches a project.
func (c *Client) ListProjectLabels(projectKey string) ([]Label, error) {
	var labels []Label
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/labels", url.PathEscape(projectKey))
	if err := c.getData(path, "labels", &labels); err != nil {
		return nil, err
	}
	return labels, nil
}

// ListScopeLabels lists the labels a scope's collection route returns (path,
// as labelScope.Path gives it): the scope's own and those it inherits.
func (c *Client) ListScopeLabels(path string) ([]Label, error) {
	var labels []Label
	if err := c.getData(path, "labels", &labels); err != nil {
		return nil, err
	}
	return labels, nil
}

// CreateLabel adds a label to the scope whose collection route is path.
func (c *Client) CreateLabel(path, name, color, description string) (*Label, error) {
	body := map[string]string{"name": name, "color": color, "description": description}
	return c.labelWrite("POST", path, body)
}

// UpdateLabel edits a label, sending exactly the fields of patch.
func (c *Client) UpdateLabel(id string, patch map[string]string) (*Label, error) {
	return c.labelWrite("PATCH", "/api/v1/labels/"+url.PathEscape(id), patch)
}

// DeleteLabel deletes a label, which comes off every item that carries it.
func (c *Client) DeleteLabel(id string) error {
	_, err := c.doRequest("DELETE", "/api/v1/labels/"+url.PathEscape(id), nil)
	return err
}

func (c *Client) labelWrite(method, path string, body map[string]string) (*Label, error) {
	data, err := c.doRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var l Label
	if err := json.Unmarshal(resp.Data, &l); err != nil {
		return nil, fmt.Errorf("decode label: %w", err)
	}
	return &l, nil
}

// ChangeItemLabels adds and removes labels (names or ids) on a work item in
// one request and returns the updated item.
func (c *Client) ChangeItemLabels(projectKey string, itemNumber int, add, remove []string) (*WorkItem, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/labels", url.PathEscape(projectKey), itemNumber)
	body := struct {
		Add    []string `json:"add,omitempty"`
		Remove []string `json:"remove,omitempty"`
	}{add, remove}
	data, err := c.doRequest("POST", path, body)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var item WorkItem
	if err := json.Unmarshal(resp.Data, &item); err != nil {
		return nil, fmt.Errorf("decode work item: %w", err)
	}
	return &item, nil
}

func (c *Client) ListAttachments(projectKey string, itemNumber int) ([]Attachment, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/attachments", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var attachments []Attachment
	if err := json.Unmarshal(resp.Data, &attachments); err != nil {
		return nil, fmt.Errorf("decode attachments: %w", err)
	}
	return attachments, nil
}

type TimeEntry struct {
	ID              string  `json:"id"`
	UserID          string  `json:"user_id"`
	StartedAt       string  `json:"started_at"`
	DurationSeconds int     `json:"duration_seconds"`
	Description     *string `json:"description,omitempty"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
}

type TimeEntryList struct {
	Entries            []TimeEntry `json:"entries"`
	TotalLoggedSeconds int         `json:"total_logged_seconds"`
}

type CreateTimeEntryParams struct {
	StartedAt       string `json:"started_at"`
	DurationSeconds int    `json:"duration_seconds"`
	Description     string `json:"description,omitempty"`
}

func (c *Client) CreateTimeEntry(projectKey string, itemNumber int, params CreateTimeEntryParams) (*TimeEntry, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/time-entries", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var entry TimeEntry
	if err := json.Unmarshal(resp.Data, &entry); err != nil {
		return nil, fmt.Errorf("decode time entry: %w", err)
	}
	return &entry, nil
}

func (c *Client) ListTimeEntries(projectKey string, itemNumber int) (*TimeEntryList, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/time-entries", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	// The API returns {data: {entries: [...], total_logged_seconds: N}}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var list TimeEntryList
	if err := json.Unmarshal(resp.Data, &list); err != nil {
		return nil, fmt.Errorf("decode time entries: %w", err)
	}
	return &list, nil
}

func (c *Client) UpdateTimeEntry(projectKey string, itemNumber int, entryID string, updates map[string]interface{}) (*TimeEntry, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/time-entries/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(entryID))
	data, err := c.doRequest("PATCH", path, updates)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var entry TimeEntry
	if err := json.Unmarshal(resp.Data, &entry); err != nil {
		return nil, fmt.Errorf("decode time entry: %w", err)
	}
	return &entry, nil
}

func (c *Client) DeleteTimeEntry(projectKey string, itemNumber int, entryID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/time-entries/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(entryID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- New types ---

type ProjectMember struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Kind        string `json:"kind"`
	CreatedAt   string `json:"created_at"`
}

type Milestone struct {
	ID          string  `json:"id"`
	ProjectID   string  `json:"project_id"`
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
	DueDate     *string `json:"due_date,omitempty"`
	Status      string  `json:"status"`
	OpenCount   int     `json:"open_count"`
	ClosedCount int     `json:"closed_count"`
	TotalCount  int     `json:"total_count"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
}

type Queue struct {
	ID              string  `json:"id"`
	ProjectID       string  `json:"project_id"`
	Name            string  `json:"name"`
	Description     *string `json:"description,omitempty"`
	QueueType       string  `json:"queue_type"`
	IsPublic        bool    `json:"is_public"`
	DefaultPriority string  `json:"default_priority"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
}

// --- Project member methods ---

func (c *Client) ListMembers(projectKey string) ([]ProjectMember, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/members", url.PathEscape(projectKey))
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var members []ProjectMember
	if err := json.Unmarshal(resp.Data, &members); err != nil {
		return nil, fmt.Errorf("decode members: %w", err)
	}
	return members, nil
}

type AddMemberParams struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
}

func (c *Client) AddMember(projectKey string, params AddMemberParams) (*ProjectMember, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/members", url.PathEscape(projectKey))
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var member ProjectMember
	if err := json.Unmarshal(resp.Data, &member); err != nil {
		return nil, fmt.Errorf("decode member: %w", err)
	}
	return &member, nil
}

func (c *Client) UpdateMemberRole(projectKey, userID, role string) (*ProjectMember, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/members/%s", url.PathEscape(projectKey), url.PathEscape(userID))
	data, err := c.doRequest("PATCH", path, map[string]string{"role": role})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var member ProjectMember
	if err := json.Unmarshal(resp.Data, &member); err != nil {
		return nil, fmt.Errorf("decode member: %w", err)
	}
	return &member, nil
}

func (c *Client) RemoveMember(projectKey, userID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/members/%s", url.PathEscape(projectKey), url.PathEscape(userID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Project CRUD ---

type CreateProjectParams struct {
	Name        string  `json:"name"`
	Key         string  `json:"key"`
	Description *string `json:"description,omitempty"`
}

func (c *Client) CreateProject(params CreateProjectParams) (*Project, error) {
	data, err := c.doRequest("POST", "/api/v1"+c.nsPrefix()+"/projects", params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var project Project
	if err := json.Unmarshal(resp.Data, &project); err != nil {
		return nil, fmt.Errorf("decode project: %w", err)
	}
	return &project, nil
}

func (c *Client) UpdateProject(key string, updates map[string]interface{}) (*Project, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s", url.PathEscape(key))
	data, err := c.doRequest("PATCH", path, updates)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var project Project
	if err := json.Unmarshal(resp.Data, &project); err != nil {
		return nil, fmt.Errorf("decode project: %w", err)
	}
	return &project, nil
}

func (c *Client) DeleteProject(key string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s", url.PathEscape(key))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Work item delete ---

func (c *Client) DeleteWorkItem(projectKey string, itemNumber int) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d", url.PathEscape(projectKey), itemNumber)
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Comment update/delete ---

func (c *Client) UpdateComment(projectKey string, itemNumber int, commentID, body string) (*Comment, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/comments/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(commentID))
	data, err := c.doRequest("PATCH", path, map[string]string{"body": body})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var comment Comment
	if err := json.Unmarshal(resp.Data, &comment); err != nil {
		return nil, fmt.Errorf("decode comment: %w", err)
	}
	return &comment, nil
}

func (c *Client) DeleteComment(projectKey string, itemNumber int, commentID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/comments/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(commentID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Relation delete ---

func (c *Client) DeleteRelation(projectKey string, itemNumber int, relationID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/relations/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(relationID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Attachment download ---

// openAttachment requests an attachment's file. The caller closes the body.
func (c *Client) openAttachment(projectKey string, itemNumber int, attachmentID string) (*http.Response, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/attachments/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(attachmentID))
	req, err := http.NewRequest("GET", c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API error %d: %s", resp.StatusCode, string(body))
	}
	return resp, nil
}

// DownloadAttachmentContent returns an attachment's bytes, refusing a file
// larger than max bytes, whatever its listing said, without reading past it.
func (c *Client) DownloadAttachmentContent(projectKey string, itemNumber int, attachmentID string, max int64) ([]byte, error) {
	resp, err := c.openAttachment(projectKey, itemNumber, attachmentID)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("read attachment: %w", err)
	}
	if int64(len(content)) > max {
		return nil, fmt.Errorf("the file is larger than %d bytes", max)
	}
	return content, nil
}

// DownloadAttachment downloads an attachment and saves it to destPath.
func (c *Client) DownloadAttachment(projectKey string, itemNumber int, attachmentID, destPath string) (int64, error) {
	resp, err := c.openAttachment(projectKey, itemNumber, attachmentID)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	f, err := os.Create(destPath)
	if err != nil {
		return 0, fmt.Errorf("create file: %w", err)
	}
	defer f.Close()

	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return 0, fmt.Errorf("write file: %w", err)
	}
	return n, nil
}

// --- Attachment delete ---

func (c *Client) DeleteAttachment(projectKey string, itemNumber int, attachmentID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/attachments/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(attachmentID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Milestone methods ---

type CreateMilestoneParams struct {
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
	DueDate     *string `json:"due_date,omitempty"`
}

func (c *Client) ListMilestones(projectKey string) ([]Milestone, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/milestones", url.PathEscape(projectKey))
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var milestones []Milestone
	if err := json.Unmarshal(resp.Data, &milestones); err != nil {
		return nil, fmt.Errorf("decode milestones: %w", err)
	}
	return milestones, nil
}

func (c *Client) CreateMilestone(projectKey string, params CreateMilestoneParams) (*Milestone, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/milestones", url.PathEscape(projectKey))
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var milestone Milestone
	if err := json.Unmarshal(resp.Data, &milestone); err != nil {
		return nil, fmt.Errorf("decode milestone: %w", err)
	}
	return &milestone, nil
}

func (c *Client) UpdateMilestone(projectKey, milestoneID string, updates map[string]interface{}) (*Milestone, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/milestones/%s", url.PathEscape(projectKey), url.PathEscape(milestoneID))
	data, err := c.doRequest("PATCH", path, updates)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var milestone Milestone
	if err := json.Unmarshal(resp.Data, &milestone); err != nil {
		return nil, fmt.Errorf("decode milestone: %w", err)
	}
	return &milestone, nil
}

func (c *Client) DeleteMilestone(projectKey, milestoneID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/milestones/%s", url.PathEscape(projectKey), url.PathEscape(milestoneID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- Queue methods ---

type CreateQueueParams struct {
	Name            string  `json:"name"`
	QueueType       string  `json:"queue_type"`
	Description     *string `json:"description,omitempty"`
	IsPublic        bool    `json:"is_public"`
	DefaultPriority string  `json:"default_priority,omitempty"`
}

func (c *Client) ListQueues(projectKey string) ([]Queue, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/queues", url.PathEscape(projectKey))
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var queues []Queue
	if err := json.Unmarshal(resp.Data, &queues); err != nil {
		return nil, fmt.Errorf("decode queues: %w", err)
	}
	return queues, nil
}

func (c *Client) CreateQueue(projectKey string, params CreateQueueParams) (*Queue, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/queues", url.PathEscape(projectKey))
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var queue Queue
	if err := json.Unmarshal(resp.Data, &queue); err != nil {
		return nil, fmt.Errorf("decode queue: %w", err)
	}
	return &queue, nil
}

func (c *Client) UpdateQueue(projectKey, queueID string, updates map[string]interface{}) (*Queue, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/queues/%s", url.PathEscape(projectKey), url.PathEscape(queueID))
	data, err := c.doRequest("PATCH", path, updates)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var queue Queue
	if err := json.Unmarshal(resp.Data, &queue); err != nil {
		return nil, fmt.Errorf("decode queue: %w", err)
	}
	return &queue, nil
}

func (c *Client) DeleteQueue(projectKey, queueID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/queues/%s", url.PathEscape(projectKey), url.PathEscape(queueID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

// --- User search ---

func (c *Client) SearchUsers(query string) ([]User, error) {
	path := "/api/v1/users?q=" + url.QueryEscape(query)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var users []User
	if err := json.Unmarshal(resp.Data, &users); err != nil {
		return nil, fmt.Errorf("decode users: %w", err)
	}
	return users, nil
}

// --- Inbox methods ---

type InboxItem struct {
	ID                  string  `json:"id"`
	WorkItemID          string  `json:"work_item_id"`
	Position            int     `json:"position"`
	DisplayID           string  `json:"display_id"`
	Title               string  `json:"title"`
	Type                string  `json:"type"`
	Status              string  `json:"status"`
	StatusCategory      string  `json:"status_category"`
	Priority            string  `json:"priority"`
	ProjectKey          string  `json:"project_key"`
	ProjectName         string  `json:"project_name"`
	AssigneeID          *string `json:"assignee_id,omitempty"`
	AssigneeDisplayName string  `json:"assignee_display_name,omitempty"`
	Description         string  `json:"description,omitempty"`
	DueDate             *string `json:"due_date,omitempty"`
	CreatedAt           string  `json:"created_at"`
	UpdatedAt           string  `json:"updated_at"`
}

type InboxList struct {
	Items   []InboxItem `json:"items"`
	Cursor  string      `json:"cursor"`
	HasMore bool        `json:"has_more"`
	Total   int         `json:"total"`
}

type ListInboxParams struct {
	Search           string
	IncludeCompleted bool
	Limit            int
}

func (c *Client) ListInbox(params ListInboxParams) (*InboxList, error) {
	q := url.Values{}
	if params.Search != "" {
		q.Set("search", params.Search)
	}
	if params.IncludeCompleted {
		q.Set("include_completed", "true")
	}
	if params.Limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", params.Limit))
	}

	path := "/api/v1/user/inbox"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}

	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var list InboxList
	if err := json.Unmarshal(resp.Data, &list); err != nil {
		return nil, fmt.Errorf("decode inbox: %w", err)
	}
	return &list, nil
}

func (c *Client) AddToInbox(workItemID string) error {
	_, err := c.doRequest("POST", "/api/v1/user/inbox", map[string]string{"work_item_id": workItemID})
	return err
}

func (c *Client) RemoveFromInbox(inboxItemID string) error {
	path := fmt.Sprintf("/api/v1/user/inbox/%s", url.PathEscape(inboxItemID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

func (c *Client) ReorderInboxItem(inboxItemID string, position int) error {
	path := fmt.Sprintf("/api/v1/user/inbox/%s", url.PathEscape(inboxItemID))
	_, err := c.doRequest("PATCH", path, map[string]int{"position": position})
	return err
}

func (c *Client) ListProjectStatuses(projectKey string) ([]WorkflowStatus, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/workflows/statuses", url.PathEscape(projectKey))
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var statuses []WorkflowStatus
	if err := json.Unmarshal(resp.Data, &statuses); err != nil {
		return nil, fmt.Errorf("decode statuses: %w", err)
	}
	return statuses, nil
}

// --- Sub-item methods ---

func (c *Client) ListSubItems(projectKey string, itemNumber int) (*SubItemList, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/sub-items", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Data []SubItemDetail `json:"data"`
		Meta struct {
			Total     int `json:"total"`
			Completed int `json:"completed"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode sub-items: %w", err)
	}
	return &SubItemList{
		Items:     raw.Data,
		Total:     raw.Meta.Total,
		Completed: raw.Meta.Completed,
	}, nil
}

func (c *Client) ReorderSubItems(projectKey string, itemNumber int, orderedIDs []string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/sub-items/reorder",
		url.PathEscape(projectKey), itemNumber)
	_, err := c.doRequest("PATCH", path, map[string][]string{"ordered_ids": orderedIDs})
	return err
}

// --- CI runs ---

// CIRunsSummary reads each repository's sync state and default-branch gate.
func (c *Client) CIRunsSummary(q url.Values) (*ciSummary, error) {
	path := "/api/v1/ci-runs/summary"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var summary ciSummary
	if err := json.Unmarshal(resp.Data, &summary); err != nil {
		return nil, fmt.Errorf("decode CI summary: %w", err)
	}
	return &summary, nil
}

// ListCIRuns lists runs, newest first. A comma in run_id stays a comma.
func (c *Client) ListCIRuns(q url.Values) (*ciRunList, error) {
	path := "/api/v1/ci-runs"
	if len(q) > 0 {
		path += "?" + encodeCIQuery(q)
	}
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	list := &ciRunList{}
	if err := json.Unmarshal(resp.Data, &list.Runs); err != nil {
		return nil, fmt.Errorf("decode CI runs: %w", err)
	}
	if resp.Meta != nil {
		list.HasMore = resp.Meta.HasMore
		if resp.Meta.Cursor != nil {
			list.Cursor = *resp.Meta.Cursor
		}
	}
	return list, nil
}

// GetCIRun reads one run with its jobs, steps and log excerpts.
func (c *Client) GetCIRun(repoID string, runID int64) (*ciRunDetail, error) {
	data, err := c.doRequest("GET", fmt.Sprintf("/api/v1/ci-runs/%s/%d", url.PathEscape(repoID), runID), nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var detail ciRunDetail
	if err := json.Unmarshal(resp.Data, &detail); err != nil {
		return nil, fmt.Errorf("decode CI run: %w", err)
	}
	return &detail, nil
}

// --- Code graphs ---

// The answers of a repository's code graph routes, as far as the graph tools
// read them (the response structs of api/internal/handler/code_graph.go).
// Nodes and Links of an answer refer to places in its own Nodes.

// CodeGraphMeta is what an answer was read from.
type CodeGraphMeta struct {
	Commit     string            `json:"commit"`
	BuiltAt    string            `json:"built_at"`
	HeadCommit string            `json:"head_commit"`
	Behind     bool              `json:"behind"`
	Files      int               `json:"files"`
	FilesRead  int               `json:"files_read"`
	LastError  *CodeGraphFailure `json:"last_error"`
}

// CodeGraphFailure is why a newer graph could not be built.
type CodeGraphFailure struct {
	Message string `json:"message"`
}

// CodeGraphGroupRef names a group.
type CodeGraphGroupRef struct {
	Name  string `json:"name"`
	Place string `json:"place"`
}

// CodeGraphNode is a file, function or definition. A file has no line, and
// only some answers give a comment and a group.
type CodeGraphNode struct {
	Name    string             `json:"name"`
	Path    string             `json:"path"`
	Line    int                `json:"line"`
	Links   int                `json:"links"`
	Comment string             `json:"comment"`
	Group   *CodeGraphGroupRef `json:"group"`
}

// CodeGraphLink says how one node of an answer uses another.
type CodeGraphLink struct {
	From     int    `json:"from"`
	To       int    `json:"to"`
	Relation string `json:"relation"`
	Guess    bool   `json:"guess"`
}

// CodeGraphCounts is how much a graph holds.
type CodeGraphCounts struct {
	Files       int `json:"files"`
	Functions   int `json:"functions"`
	Definitions int `json:"definitions"`
	Links       int `json:"links"`
	Guesses     int `json:"guesses"`
	Groups      int `json:"groups"`
}

// CodeGraphSizedGroup is a group of an outline, with its most linked members.
type CodeGraphSizedGroup struct {
	CodeGraphGroupRef
	Size int      `json:"size"`
	Top  []string `json:"top"`
}

// CodeGraphOutline is a graph as a whole. Truncated says a list was cut.
type CodeGraphOutline struct {
	CodeGraphMeta
	Counts     CodeGraphCounts       `json:"counts"`
	Groups     []CodeGraphSizedGroup `json:"groups"`
	MostLinked []CodeGraphNode       `json:"most_linked"`
	Truncated  bool                  `json:"truncated"`
}

// CodeGraphGroup is one group and its members, the most linked first. Size is
// the group's, which is more than the members sent when the API cut them.
type CodeGraphGroup struct {
	CodeGraphMeta
	Group struct {
		CodeGraphGroupRef
		Size int `json:"size"`
	} `json:"group"`
	Nodes     []CodeGraphNode `json:"nodes"`
	Truncated bool            `json:"truncated"`
}

// CodeGraphAnswer is a question's nodes, best first, and the links among them.
type CodeGraphAnswer struct {
	CodeGraphMeta
	Nodes   []CodeGraphNode `json:"nodes"`
	Links   []CodeGraphLink `json:"links"`
	Unknown []string        `json:"unknown"`
}

// CodeGraphRoute is a way through the graph: Links[i] joins Nodes[i] and
// Nodes[i+1], whichever way it points.
type CodeGraphRoute struct {
	Nodes []int           `json:"nodes"`
	Links []CodeGraphLink `json:"links"`
}

// CodeGraphRoutes is what two names fit, and the routes between them.
type CodeGraphRoutes struct {
	CodeGraphMeta
	Nodes  []CodeGraphNode  `json:"nodes"`
	From   []int            `json:"from"`
	To     []int            `json:"to"`
	Routes []CodeGraphRoute `json:"routes"`
}

// CodeGraph gets the outline of a repository's code graph.
func (c *Client) CodeGraph(repoID string) (*CodeGraphOutline, error) {
	var out CodeGraphOutline
	if err := c.repoGet(repoID, "graph", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CodeGraphGroup gets one group, by its name or "name · place".
func (c *Client) CodeGraphGroup(repoID, name string) (*CodeGraphGroup, error) {
	var out CodeGraphGroup
	if err := c.repoGet(repoID, "graph/group", url.Values{"name": {name}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchCodeGraph asks a question of a repository's code graph, for at most
// limit nodes; 0 leaves the number to the API.
func (c *Client) SearchCodeGraph(repoID, question string, limit int) (*CodeGraphAnswer, error) {
	q := url.Values{"q": {question}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out CodeGraphAnswer
	if err := c.repoGet(repoID, "graph/search", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CodeGraphPaths gets the routes between what two names fit.
func (c *Client) CodeGraphPaths(repoID, from, to string) (*CodeGraphRoutes, error) {
	var out CodeGraphRoutes
	if err := c.repoGet(repoID, "graph/paths", url.Values{"from": {from}, "to": {to}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
