package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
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

type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	GlobalRole  string `json:"global_role"`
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
	ID             string            `json:"id"`
	ProjectKey     string            `json:"project_key"`
	ItemNumber     int               `json:"item_number"`
	DisplayID      string            `json:"display_id"`
	URL            string            `json:"url,omitempty"`
	Type           string            `json:"type"`
	Title          string            `json:"title"`
	Description    *string           `json:"description,omitempty"`
	Status         string            `json:"status"`
	Priority       string            `json:"priority"`
	AssigneeID     *string           `json:"assignee_id,omitempty"`
	ReporterID     string            `json:"reporter_id"`
	QueueID        *string           `json:"queue_id,omitempty"`
	MilestoneID    *string           `json:"milestone_id,omitempty"`
	Parent         *ParentSummary    `json:"parent,omitempty"`
	SubItemSummary *SubItemSummary   `json:"sub_item_summary,omitempty"`
	BlockerSummary *BlockerSummary   `json:"blocker_summary,omitempty"`
	Warnings       []WorkItemWarning `json:"warnings,omitempty"` // PATCH responses only
	Visibility     string            `json:"visibility"`
	Labels         []string          `json:"labels"` // qualified names
	LabelDetails   []ItemLabel       `json:"label_details"`
	Complexity     *int              `json:"complexity,omitempty"`
	DueDate        *string           `json:"due_date,omitempty"`
	ResolvedAt     *string           `json:"resolved_at,omitempty"`
	CreatedAt      string            `json:"created_at"`
	UpdatedAt      string            `json:"updated_at"`

	// Set only on rows of the global list (GET /api/v1/items).
	NamespaceSlug  string `json:"namespace_slug,omitempty"`
	NamespaceName  string `json:"namespace_name,omitempty"`
	ProjectName    string `json:"project_name,omitempty"`
	StatusCategory string `json:"status_category,omitempty"`
}

// ItemLabel is a label record as the API returns it for a work item or a
// project.
type ItemLabel struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Color          string `json:"color"`
	Description    string `json:"description"`
	Scope          string `json:"scope"`
	RepositoryID   string `json:"repository_id,omitempty"`
	RepositoryName string `json:"repository_name,omitempty"`
}

// QualifiedName is the name a request accepts and a work item lists: a
// repository's label is written <repository>/<label>, any other label by name.
func (l ItemLabel) QualifiedName() string {
	if l.RepositoryName != "" {
		return l.RepositoryName + "/" + l.Name
	}
	return l.Name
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
}

type Workflow struct {
	ID          string           `json:"id"`
	ProjectID   *string          `json:"project_id,omitempty"`
	Name        string           `json:"name"`
	Description *string          `json:"description,omitempty"`
	IsDefault   bool             `json:"is_default"`
	Statuses    []WorkflowStatus `json:"statuses"`
	CreatedAt   string           `json:"created_at"`
	UpdatedAt   string           `json:"updated_at"`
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
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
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
			return nil, errors.New(formatAPIError(apiErr, resp.StatusCode))
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	return respBody, nil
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

// Search performs a cross-project search via /api/v1/search (namespace-agnostic)
// and returns its full-text hits.
func (c *Client) Search(query, entityType string, limit int) ([]SearchResult, error) {
	res, err := c.SearchAll(SearchParams{Query: query, EntityTypes: entityType, Limit: limit})
	if err != nil {
		return nil, err
	}
	return res.FTS.Results, nil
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

func (c *Client) ListProjects() ([]Project, error) {
	data, err := c.doRequest("GET", "/api/v1"+c.nsPrefix()+"/projects", nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var projects []Project
	if err := json.Unmarshal(resp.Data, &projects); err != nil {
		return nil, fmt.Errorf("decode projects: %w", err)
	}
	return projects, nil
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

type ListWorkItemsParams struct {
	Project          string // empty lists across every project the user can reach
	Statuses         []string
	StatusCategories []string // no-project lists only; Statuses are per-workflow
	Priorities       []string
	Types            []string
	Assignee         string
	Milestones       []string
	Repositories     []string
	LabelsAll        []string // items carrying every one of these labels (names or ids)
	LabelsAny        []string // items carrying at least one
	LabelsNone       []string // items carrying none
	Parent           string
	HasParent        *bool
	HasSubItems      *bool
	Dependency       string // "blocked" or "ready"
	Search           string
	Limit            int
}

func (c *Client) ListWorkItems(params ListWorkItemsParams) (*WorkItemList, error) {
	q := url.Values{}
	if params.Search != "" {
		q.Set("q", params.Search)
	}
	if len(params.Statuses) > 0 {
		q.Set("status", strings.Join(params.Statuses, ","))
	}
	if len(params.Priorities) > 0 {
		q.Set("priority", strings.Join(params.Priorities, ","))
	}
	if len(params.Types) > 0 {
		q.Set("type", strings.Join(params.Types, ","))
	}
	if params.Assignee != "" {
		q.Set("assignees", params.Assignee)
	}
	if len(params.Milestones) > 0 {
		q.Set("milestones", strings.Join(params.Milestones, ","))
	}
	if len(params.Repositories) > 0 {
		q.Set("repositories", strings.Join(params.Repositories, ","))
	}
	if len(params.LabelsAll) > 0 {
		q.Set("labels_all", strings.Join(params.LabelsAll, ","))
	}
	if len(params.LabelsAny) > 0 {
		q.Set("labels_any", strings.Join(params.LabelsAny, ","))
	}
	if len(params.LabelsNone) > 0 {
		q.Set("labels_none", strings.Join(params.LabelsNone, ","))
	}
	if params.Parent != "" {
		q.Set("parent", params.Parent)
	}
	if params.HasParent != nil {
		q.Set("has_parent", fmt.Sprintf("%t", *params.HasParent))
	}
	if params.Dependency != "" {
		q.Set("dependency", params.Dependency)
	}
	if params.HasSubItems != nil {
		q.Set("has_sub_items", fmt.Sprintf("%t", *params.HasSubItems))
	}
	if params.Limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", params.Limit))
	}

	var path string
	if params.Project == "" {
		if len(params.StatusCategories) > 0 {
			q.Set("status_category", strings.Join(params.StatusCategories, ","))
		}
		// Narrow to the namespace nsPrefix resolves for project routes:
		// the set_namespace override, else WEAVER_NAMESPACE, else the
		// saved credentials'. The default namespace is the global view.
		if c.namespace != "" && c.namespace != "default" {
			q.Set("namespace", c.namespace)
		}
		path = "/api/v1/items"
	} else {
		path = fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items", url.PathEscape(params.Project))
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}

	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}

	// The list endpoint returns {data: [...], meta: {...}}
	var raw struct {
		Data []WorkItem `json:"data"`
		Meta listMeta   `json:"meta"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode work items: %w", err)
	}

	return &WorkItemList{
		Items:   raw.Data,
		Cursor:  raw.Meta.Cursor,
		HasMore: raw.Meta.HasMore,
		Total:   raw.Meta.Total,
	}, nil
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

type CreateWorkItemParams struct {
	Project       string   `json:"-"`
	Title         string   `json:"title"`
	Type          string   `json:"type,omitempty"`
	Priority      string   `json:"priority,omitempty"`
	Description   *string  `json:"description,omitempty"`
	AssigneeID    *string  `json:"assignee_id,omitempty"`
	Labels        []string `json:"labels,omitempty"`
	DueDate       *string  `json:"due_date,omitempty"`
	RepositoryIDs []string `json:"repository_ids,omitempty"`
}

func (c *Client) CreateWorkItem(params CreateWorkItemParams) (*WorkItem, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items", url.PathEscape(params.Project))
	data, err := c.doRequest("POST", path, params)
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

func (c *Client) UploadAttachment(projectKey string, itemNumber int, filePath, comment string) (*Attachment, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer f.Close()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, fmt.Errorf("create form file: %w", err)
	}
	if _, err := io.Copy(part, f); err != nil {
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
			return nil, errors.New(formatAPIError(apiErr, resp.StatusCode))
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
	Assigned      *bool   `json:"assigned,omitempty"` // set on a work item's links only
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

// ListProjectLabels lists every label that reaches a project.
func (c *Client) ListProjectLabels(projectKey string) ([]ItemLabel, error) {
	return c.listLabels(fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/labels", url.PathEscape(projectKey)))
}

// ListItemLabels lists the labels that reach a work item.
func (c *Client) ListItemLabels(projectKey string, itemNumber int) ([]ItemLabel, error) {
	return c.listLabels(fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/labels", url.PathEscape(projectKey), itemNumber))
}

func (c *Client) listLabels(path string) ([]ItemLabel, error) {
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var labels []ItemLabel
	if err := json.Unmarshal(resp.Data, &labels); err != nil {
		return nil, fmt.Errorf("decode labels: %w", err)
	}
	return labels, nil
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

func (c *Client) UnlinkItemRepo(projectKey string, itemNumber int, repoID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/repositories/%s",
		url.PathEscape(projectKey), itemNumber, url.PathEscape(repoID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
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

// DownloadAttachment downloads an attachment and saves it to destPath.
func (c *Client) DownloadAttachment(projectKey string, itemNumber int, attachmentID, destPath string) (int64, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/attachments/%s", url.PathEscape(projectKey), itemNumber, url.PathEscape(attachmentID))
	reqURL := c.baseURL + path

	req, err := http.NewRequest("GET", reqURL, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("API error %d: %s", resp.StatusCode, string(body))
	}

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

func (c *Client) GetMilestone(projectKey, milestoneID string) (*Milestone, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/milestones/%s", url.PathEscape(projectKey), url.PathEscape(milestoneID))
	data, err := c.doRequest("GET", path, nil)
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

func (c *Client) GetQueue(projectKey, queueID string) (*Queue, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/queues/%s", url.PathEscape(projectKey), url.PathEscape(queueID))
	data, err := c.doRequest("GET", path, nil)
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

func (c *Client) InboxCount() (int, error) {
	data, err := c.doRequest("GET", "/api/v1/user/inbox/count", nil)
	if err != nil {
		return 0, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, fmt.Errorf("decode response: %w", err)
	}
	var result struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return 0, fmt.Errorf("decode count: %w", err)
	}
	return result.Count, nil
}

func (c *Client) ClearCompletedInbox() (int, error) {
	data, err := c.doRequest("DELETE", "/api/v1/user/inbox/completed", nil)
	if err != nil {
		return 0, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, fmt.Errorf("decode response: %w", err)
	}
	var result struct {
		Removed int `json:"removed"`
	}
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return 0, fmt.Errorf("decode result: %w", err)
	}
	return result.Removed, nil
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

type CreateSubItemParams struct {
	Title       string  `json:"title"`
	Type        string  `json:"type,omitempty"`
	ProjectKey  string  `json:"project_key,omitempty"`
	Priority    string  `json:"priority,omitempty"`
	Description *string `json:"description,omitempty"`
	AssigneeID  *string `json:"assignee_id,omitempty"`
}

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

func (c *Client) postSubItem(projectKey string, itemNumber int, body interface{}) (*SubItemDetail, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/sub-items", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("POST", path, body)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var item SubItemDetail
	if err := json.Unmarshal(resp.Data, &item); err != nil {
		return nil, fmt.Errorf("decode sub-item: %w", err)
	}
	return &item, nil
}

func (c *Client) CreateSubItem(projectKey string, itemNumber int, params CreateSubItemParams) (*SubItemDetail, error) {
	return c.postSubItem(projectKey, itemNumber, params)
}

func (c *Client) LinkSubItem(projectKey string, itemNumber int, childDisplayID string, replaceParent bool) (*SubItemDetail, error) {
	return c.postSubItem(projectKey, itemNumber, map[string]interface{}{
		"child_display_id": childDisplayID,
		"replace_parent":   replaceParent,
	})
}

func (c *Client) UnlinkSubItem(projectKey string, itemNumber int, childID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/sub-items/%s",
		url.PathEscape(projectKey), itemNumber, url.PathEscape(childID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}

func (c *Client) ReorderSubItems(projectKey string, itemNumber int, orderedIDs []string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/sub-items/reorder",
		url.PathEscape(projectKey), itemNumber)
	_, err := c.doRequest("PATCH", path, map[string][]string{"ordered_ids": orderedIDs})
	return err
}
