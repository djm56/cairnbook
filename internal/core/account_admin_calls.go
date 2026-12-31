package core

import "context"

// AdminAccounts is the set of admin calls the web UI's /ui/admin pages make (DESIGN §5.6.8, §5.6.12):
// the user calls of account_users.go and the key and audit calls of account_admin.go. None of them
// is on Service, as the own-key calls (OwnKeys) are not: the UI is handed this one small interface
// and the server passes its core, so the adapters of Service stay as they are. Every call needs a
// password session whose user is an admin (rule 13); core refuses any other caller, a key of any
// scope included, before any other check.
type AdminAccounts interface {
	// UserList lists every user. See Local.UserList.
	UserList(ctx context.Context) ([]UserSummary, error)
	// UserCreate makes a user with a one-time password. See Local.UserCreate.
	UserCreate(ctx context.Context, req UserCreateRequest) (*UserCreated, error)
	// UserDisable disables a user, revoking their keys and ending their sessions. See Local.UserDisable.
	UserDisable(ctx context.Context, req UserDisableRequest) (*UserChanged, error)
	// UserEnable enables a disabled user. See Local.UserEnable.
	UserEnable(ctx context.Context, req UserEnableRequest) error
	// UserRoleSet changes a user's role. See Local.UserRoleSet.
	UserRoleSet(ctx context.Context, req UserRoleSetRequest) (*UserChanged, error)
	// UserPasswordReset makes a new one-time password for a user. See Local.UserPasswordReset.
	UserPasswordReset(ctx context.Context, req UserPasswordResetRequest) (*PasswordResetResult, error)
	// KeyListAll lists every key with its owner. See Local.KeyListAll.
	KeyListAll(ctx context.Context) ([]KeyInfo, error)
	// KeyRevokeAny revokes any active key. See Local.KeyRevokeAny.
	KeyRevokeAny(ctx context.Context, req KeyRevokeAnyRequest) error
	// KeyReassign moves an active key to another owner. See Local.KeyReassign.
	KeyReassign(ctx context.Context, req KeyReassignRequest) error
	// AccountEventList reads one page of the account audit trail. See Local.AccountEventList.
	AccountEventList(ctx context.Context, req AccountEventListRequest) (*AccountEventPage, error)
	// RedactFind lists every field that holds a text. See Local.RedactFind.
	RedactFind(ctx context.Context, req RedactFindRequest) (*RedactFindResult, error)
	// RedactApply replaces a text with the marker in the chosen fields. See Local.RedactApply.
	RedactApply(ctx context.Context, req RedactApplyRequest) (*RedactApplyResult, error)
	// RedactCheckpoint runs the -wal checkpoint again after a busy one. See Local.RedactCheckpoint.
	RedactCheckpoint(ctx context.Context) (string, error)
	// ProjectAdminList lists every project, archived ones included. See Local.ProjectAdminList.
	ProjectAdminList(ctx context.Context) ([]AdminProject, error)
	// ProjectArchive hides a project from the lists. See Local.ProjectArchive.
	ProjectArchive(ctx context.Context, req ProjectArchiveRequest) error
	// ProjectUnarchive puts an archived project back. See Local.ProjectUnarchive.
	ProjectUnarchive(ctx context.Context, req ProjectArchiveRequest) error
	// AddonList lists the add-ons of this build and their state. See Local.AddonList.
	AddonList(ctx context.Context) (*AddonListResult, error)
	// AddonSet turns an add-on on or off. See Local.AddonSet.
	AddonSet(ctx context.Context, req AddonSetRequest) error
	// AddonSettingsSet saves the settings of an add-on. See Local.AddonSettingsSet.
	AddonSettingsSet(ctx context.Context, req AddonSettingsRequest) error
	// AddonKeySet stores the write-only provider key of an add-on. See Local.AddonKeySet.
	AddonKeySet(ctx context.Context, req AddonKeySetRequest) (AddonKeyInfo, error)
	// AddonKeyClear removes the provider key of an add-on. See Local.AddonKeyClear.
	AddonKeyClear(ctx context.Context, req AddonKeyClearRequest) error
	// AddonJobsPaused lists the paused add-on jobs. See Local.AddonJobsPaused.
	AddonJobsPaused(ctx context.Context) ([]PausedJob, error)
	// AddonJobResume resumes a paused add-on job. See Local.AddonJobResume.
	AddonJobResume(ctx context.Context, req AddonJobResumeRequest) error
	// ReviewRunList reads one page of the AI review's run history. See Local.ReviewRunList.
	ReviewRunList(ctx context.Context, req ReviewRunListRequest) (*ReviewRunPage, error)
}

var _ AdminAccounts = (*Local)(nil)
