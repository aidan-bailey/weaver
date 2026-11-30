package model

import (
	"time"

	"github.com/google/uuid"
)

// GitHub App installation statuses.
const (
	GitHubInstallationActive    = "active"
	GitHubInstallationSuspended = "suspended"
	GitHubInstallationRemoved   = "removed"
)

// Source repository auth sources: SourceRepo.AuthSource and the API's "auth".
const (
	SourceRepoAuthToken = "token"
	SourceRepoAuthApp   = "app"
	SourceRepoAuthNone  = "none"
)

// SourceRepoErrAppUnavailable is the sync error key for a repository whose
// GitHub App installation is gone or suspended, or whose App credentials
// GitHub rejected. It is stored in sync_error, so never rename it.
const SourceRepoErrAppUnavailable = "repo_app_unavailable"

// GitHubInstallation is an installation of this instance's GitHub App on a
// GitHub account. It holds no secret.
type GitHubInstallation struct {
	ID                  uuid.UUID `json:"id"`
	InstallationID      int64     `json:"installation_id"`
	AccountLogin        string    `json:"account_login"`
	AccountType         string    `json:"account_type"`
	RepositorySelection string    `json:"repository_selection"`
	Status              string    `json:"status"`
	LastReconciledAt    time.Time `json:"last_reconciled_at"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// GitHubInstallationGrant is one namespace an installation is granted to.
type GitHubInstallationGrant struct {
	InstallationID uuid.UUID `json:"-"`
	NamespaceID    uuid.UUID `json:"-"`
	Slug           string    `json:"slug"`
	DisplayName    string    `json:"name"`
}

// GitHubInstallationView is an installation with the namespaces granted it.
type GitHubInstallationView struct {
	GitHubInstallation
	Namespaces []GitHubInstallationGrant `json:"namespaces"`
}

// GitHubAppView is the system admin's view of the App.
type GitHubAppView struct {
	Configured    bool                     `json:"configured"`
	InstallURL    string                   `json:"install_url"`
	Installations []GitHubInstallationView `json:"installations"`
}

// GitHubAppRepo is a repository an installation can see, as the picker shows it.
type GitHubAppRepo struct {
	FullName    string `json:"full_name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Private     bool   `json:"private"`
	Archived    bool   `json:"archived"`
	Registered  bool   `json:"registered"` // already in the namespace catalog
}

// GitHubAppRepoList is the picker's list. Truncated is set when the
// installation has more repositories than one listing returns.
type GitHubAppRepoList struct {
	Repositories []GitHubAppRepo `json:"repositories"`
	Truncated    bool            `json:"truncated"`
}
