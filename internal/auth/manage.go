package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// Link lifetimes. An invite is for someone who may take days to get to it; a
// password reset is for someone waiting on it.
const (
	InviteTTL = 7 * 24 * time.Hour
	ResetTTL  = 24 * time.Hour
)

// Errors returned by the account management methods.
var (
	// ErrLastOwner refuses demoting or disabling the tree's only active owner,
	// which would leave no one able to manage it. The account store enforces
	// it in the write itself, so it holds across processes sharing a database.
	ErrLastOwner = errors.New("the tree's last owner cannot be demoted or disabled")
	// ErrInvalidLink is an invite or reset link that is unknown, expired or
	// already used.
	ErrInvalidLink = errors.New("this link is not valid: it is wrong, expired or already used")
	// ErrUserNotFound is a management action on a user who is not a member.
	ErrUserNotFound = errors.New("user not found")
)

// Actor is who asks for an account change, for the auth audit log: the
// signed-in user (uuid.Nil from the CLI or before sign-in) and their address.
type Actor struct {
	UserID   uuid.UUID
	ClientIP string
}

// CommandLine is the actor of `myfamily user` commands: no signed-in user,
// and "cli" in place of a client address.
var CommandLine = Actor{ClientIP: "cli"}

// Link is a single-use invite or password reset token and when it expires.
// The token is shown once, to whoever issued it; only its hash is stored.
// ID is that hash, the ID the link is listed and revoked by.
type Link struct {
	ID        string
	Token     string
	ExpiresAt time.Time
}

// audit records action on subject (which may be nil) in the auth audit log.
func (s *Service) audit(ctx context.Context, by Actor, action repository.AuthAction, subject *repository.User, detail string) {
	entry := repository.AuthAuditEntry{Action: action, ActorID: by.UserID, Detail: detail, ClientIP: by.ClientIP}
	if subject != nil {
		entry.SubjectID, entry.Username = subject.ID, subject.Username
	}
	s.auditEntry(ctx, entry)
}

// auditEntry appends entry, stamped now. A failure to record is logged, not
// returned: the action it describes has already happened. The log is
// best-effort by design (AC-005).
func (s *Service) auditEntry(ctx context.Context, entry repository.AuthAuditEntry) {
	entry.At = s.now().UTC()
	if err := s.store.AppendAuthAudit(ctx, &entry); err != nil {
		slog.Error("auth: could not write the auth audit log", "action", entry.Action, "error", err)
	}
}

// AuditAnonymousAccess records that by changed the tree's anonymous access
// to access. The change itself is a tree setting, saved by its caller.
func (s *Service) AuditAnonymousAccess(ctx context.Context, by Actor, access repository.AnonymousAccess) {
	s.audit(ctx, by, repository.AuthActionAnonymousAccessChanged, nil, string(access))
}

// AuditTreeEmptied records that by emptied the tree (#1869). The emptied
// tree's own history went with it, so this entry is the record of who did it
// and when; detail says what it held.
func (s *Service) AuditTreeEmptied(ctx context.Context, by Actor, detail string) {
	s.audit(ctx, by, repository.AuthActionTreeEmptied, nil, detail)
}

// Auth audit page sizes: the default when none is asked for, and the most
// one page may hold.
const (
	DefaultAuthAuditLimit = 50
	MaxAuthAuditLimit     = 100
)

// AuthAudit returns a page of up to limit audit entries, newest first,
// starting after cursor (the newest, for ""), and the cursor of the next
// page, or "" on the last. A limit below 1 means DefaultAuthAuditLimit and
// one above MaxAuthAuditLimit is cut to it, so no request reads the whole log
// at once. A cursor is the ID of the last entry of the page before, as a
// decimal; one that is not a whole number from 1 up is ErrInvalidInput.
func (s *Service) AuthAudit(ctx context.Context, limit int, cursor string) ([]repository.AuthAuditEntry, string, error) {
	if limit < 1 {
		limit = DefaultAuthAuditLimit
	}
	limit = min(limit, MaxAuthAuditLimit)
	var before int64
	if cursor != "" {
		id, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || id < 1 {
			return nil, "", fmt.Errorf("%w: unknown audit cursor", ErrInvalidInput)
		}
		before = id
	}
	// One more than the page tells whether another page follows.
	entries, err := s.store.ListAuthAudit(ctx, limit+1, before)
	if err != nil || len(entries) <= limit {
		return entries, "", err
	}
	entries = entries[:limit]
	return entries, strconv.FormatInt(entries[limit-1].ID, 10), nil
}

// Members returns every member of the tree, by username.
func (s *Service) Members(ctx context.Context) ([]repository.Member, error) {
	return s.store.ListMembers(ctx, repository.DefaultTreeID)
}

// Member returns the member with userID, or ErrUserNotFound.
func (s *Service) Member(ctx context.Context, userID uuid.UUID) (*repository.Member, error) {
	members, err := s.Members(ctx)
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].User.ID == userID {
			return &members[i], nil
		}
	}
	return nil, ErrUserNotFound
}

// CreateInvite issues an invite link that creates an account with role.
func (s *Service) CreateInvite(ctx context.Context, by Actor, role repository.Role) (*Link, error) {
	if !role.Valid() {
		return nil, invalid("role must be viewer, editor or owner")
	}
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	invite := &repository.Invite{
		TokenHash: hashToken(token), TreeID: repository.DefaultTreeID, Role: role,
		CreatedBy: by.UserID, CreatedAt: now, ExpiresAt: now.Add(InviteTTL),
	}
	if err := s.store.CreateInvite(ctx, invite); err != nil {
		return nil, fmt.Errorf("create invite: %w", err)
	}
	s.audit(ctx, by, repository.AuthActionInviteCreated, nil, string(role))
	return &Link{ID: invite.TokenHash, Token: token, ExpiresAt: invite.ExpiresAt}, nil
}

// AcceptInvite creates an account from an invite link, with the invite's
// role, and signs it in, returning the account, its role and the session
// token. clientIP is the caller's address.
func (s *Service) AcceptInvite(ctx context.Context, token, username, displayName, password, clientIP string) (*repository.User, repository.Role, string, error) {
	var user *repository.User
	var invite *repository.Invite
	err := s.useLink(clientIP, func() error {
		var err error
		if user, err = s.newUser(ctx, username, displayName, password); err != nil {
			return err
		}
		invite, err = s.store.AcceptInvite(ctx, hashToken(strings.TrimSpace(token)), s.now().UTC(), user)
		switch {
		case errors.Is(err, repository.ErrLinkNotFound):
			return ErrInvalidLink
		case errors.Is(err, repository.ErrUsernameTaken):
			return invalid("username %q is already taken", user.Username)
		case err != nil:
			return fmt.Errorf("accept invite: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, "", "", err
	}
	s.audit(ctx, Actor{UserID: user.ID, ClientIP: clientIP}, repository.AuthActionInviteAccepted, user, string(invite.Role))
	sessionToken, err := s.startSession(ctx, user.ID)
	if err != nil {
		return nil, "", "", fmt.Errorf("%w: %w", ErrCreatedNotSignedIn, err)
	}
	return user, invite.Role, sessionToken, nil
}

// PendingInvites returns the tree's invites that have not expired, newest
// first. A pending link's ID is its token's hash, which names the link
// without being able to use it.
func (s *Service) PendingInvites(ctx context.Context) ([]repository.Invite, error) {
	return s.store.ListInvites(ctx, repository.DefaultTreeID, s.now().UTC())
}

// RevokeInvite withdraws the pending invite with id (its token's hash), so
// the link fails as an expired one does. It returns ErrInvalidLink when no
// such invite is pending.
func (s *Service) RevokeInvite(ctx context.Context, by Actor, id string) error {
	invite, err := s.store.RevokeInvite(ctx, id, s.now().UTC())
	if errors.Is(err, repository.ErrLinkNotFound) {
		return ErrInvalidLink
	}
	if err != nil {
		return fmt.Errorf("revoke invite: %w", err)
	}
	s.audit(ctx, by, repository.AuthActionInviteRevoked, nil, string(invite.Role))
	return nil
}

// useLink runs use, which redeems an invite or reset link for clientIP, and
// counts it against clientIP's limit when the link is invalid. Each try
// hashes a password, so guessing links is throttled like signing in.
func (s *Service) useLink(clientIP string, use func() error) error {
	now := s.now()
	key := "link:" + clientIP
	if !s.limiter.acquire(now, limit{key, maxFailuresPerClient}) {
		return ErrRateLimited
	}
	err := use()
	if !errors.Is(err, ErrInvalidLink) {
		s.limiter.release(now, key)
	}
	return err
}

// SetRole changes the role userID holds. The last active owner keeps theirs.
// The store enforces that rule atomically; the no-change check and the
// audit's previous role use the role read first, so under a concurrent role
// change they are best effort. Link revocation does not depend on that read:
// any change to a role other than owner revokes the member's links.
func (s *Service) SetRole(ctx context.Context, by Actor, userID uuid.UUID, role repository.Role) (*repository.Member, error) {
	if !role.Valid() {
		return nil, invalid("role must be viewer, editor or owner")
	}
	m, err := s.Member(ctx, userID)
	if err != nil {
		return nil, err
	}
	if m.Role == role {
		return m, nil
	}
	// Only owners issue links; a former owner's stop working with the change.
	// Decided from the role being written, not the one read, so a concurrent
	// promotion between the read and the write cannot leave links alive.
	revoke := repository.Revocation{RevokeLinks: role != repository.RoleOwner}
	err = s.store.SetMemberRole(ctx, repository.DefaultTreeID, userID, role, revoke)
	if errors.Is(err, repository.ErrLastOwner) {
		return nil, ErrLastOwner
	}
	if err != nil {
		return nil, fmt.Errorf("set role: %w", err)
	}
	s.audit(ctx, by, repository.AuthActionRoleChanged, &m.User, fmt.Sprintf("%s -> %s", m.Role, role))
	m.Role = role
	return m, nil
}

// SetDisabled disables or re-enables userID's account. Disabling ends all
// their sessions and revokes the invite and reset links they issued. The
// last active owner cannot be disabled.
func (s *Service) SetDisabled(ctx context.Context, by Actor, userID uuid.UUID, disabled bool) (*repository.Member, error) {
	m, err := s.Member(ctx, userID)
	if err != nil {
		return nil, err
	}
	if m.User.Disabled == disabled {
		return m, nil
	}
	// Only the flag is written, so a password or name another process set
	// since the read above stands (#1661). Disabling takes their sessions and
	// links with it, all or nothing.
	revoke := repository.Revocation{EndSessions: disabled, RevokeLinks: disabled}
	err = s.store.UpdateUser(ctx, userID, repository.UserChange{Disabled: &disabled}, revoke)
	if errors.Is(err, repository.ErrLastOwner) {
		return nil, ErrLastOwner
	}
	if err != nil {
		return nil, fmt.Errorf("update user: %w", err)
	}
	m.User.Disabled = disabled
	action := repository.AuthActionUserEnabled
	if disabled {
		action = repository.AuthActionUserDisabled
	}
	s.audit(ctx, by, action, &m.User, "")
	return m, nil
}

// IssuePasswordReset issues a link that sets userID's password.
func (s *Service) IssuePasswordReset(ctx context.Context, by Actor, userID uuid.UUID) (*Link, error) {
	m, err := s.Member(ctx, userID)
	if err != nil {
		return nil, err
	}
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	reset := &repository.PasswordReset{
		TokenHash: hashToken(token), UserID: userID, CreatedBy: by.UserID, CreatedAt: now, ExpiresAt: now.Add(ResetTTL),
	}
	if err := s.store.CreatePasswordReset(ctx, reset); err != nil {
		return nil, fmt.Errorf("create password reset: %w", err)
	}
	s.audit(ctx, by, repository.AuthActionResetIssued, &m.User, "")
	return &Link{ID: reset.TokenHash, Token: token, ExpiresAt: reset.ExpiresAt}, nil
}

// IssuePasswordResetFor issues a reset link for the user named username, for
// the CLI.
func (s *Service) IssuePasswordResetFor(ctx context.Context, by Actor, username string) (*repository.User, *Link, error) {
	user, err := s.store.GetUserByUsername(ctx, NormalizeUsername(username))
	if errors.Is(err, repository.ErrUserNotFound) {
		return nil, nil, ErrUserNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("find user: %w", err)
	}
	link, err := s.IssuePasswordReset(ctx, by, user.ID)
	if err != nil {
		return nil, nil, err
	}
	return user, link, nil
}

// ResetPassword sets a password from a reset link and ends every session and
// revokes every API token of its user, all or nothing, so recovering an
// account evicts whoever held it. It signs no one in.
func (s *Service) ResetPassword(ctx context.Context, token, password, clientIP string) error {
	var (
		userID  uuid.UUID
		revoked []repository.APIToken
	)
	err := s.useLink(clientIP, func() error {
		if err := validatePassword(password); err != nil {
			return err
		}
		hash, err := HashPassword(ctx, password)
		if err != nil {
			return err
		}
		userID, revoked, err = s.store.UsePasswordReset(ctx, hashToken(strings.TrimSpace(token)), s.now().UTC(), hash)
		if errors.Is(err, repository.ErrLinkNotFound) {
			return ErrInvalidLink
		}
		if err != nil {
			return fmt.Errorf("reset password: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	user, err := s.store.GetUser(ctx, userID)
	if err != nil {
		user = &repository.User{ID: userID}
	}
	// Whoever holds the link acts as its user.
	by := Actor{UserID: userID, ClientIP: clientIP}
	s.audit(ctx, by, repository.AuthActionPasswordReset, user, "")
	for _, token := range revoked {
		s.audit(ctx, by, repository.AuthActionAPITokenRevoked, user, token.Name)
	}
	return nil
}

// PendingPasswordResets returns the password resets that have not expired,
// newest first. Like an invite's, a reset's ID is its token's hash.
func (s *Service) PendingPasswordResets(ctx context.Context) ([]repository.PasswordReset, error) {
	return s.store.ListPasswordResets(ctx, s.now().UTC())
}

// RevokePasswordReset withdraws the pending reset with id (its token's
// hash), so the link fails as an expired one does. It returns
// ErrInvalidLink when no such reset is pending.
func (s *Service) RevokePasswordReset(ctx context.Context, by Actor, id string) error {
	reset, err := s.store.RevokePasswordReset(ctx, id, s.now().UTC())
	if errors.Is(err, repository.ErrLinkNotFound) {
		return ErrInvalidLink
	}
	if err != nil {
		return fmt.Errorf("revoke password reset: %w", err)
	}
	user, err := s.store.GetUser(ctx, reset.UserID)
	if err != nil {
		user = &repository.User{ID: reset.UserID}
	}
	s.audit(ctx, by, repository.AuthActionResetRevoked, user, "")
	return nil
}

// AccountChange is what a user changes on their own account. A nil field is
// left as it is; a new password needs the current one.
type AccountChange struct {
	DisplayName     *string
	CurrentPassword string
	NewPassword     *string
}

// UpdateAccount applies change to the signed-in user's own account.
// Changing the password ends every other session of theirs, keeping the one
// with sessionToken.
func (s *Service) UpdateAccount(ctx context.Context, by Actor, sessionToken string, change AccountChange) (*repository.User, error) {
	user, err := s.store.GetUser(ctx, by.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	var name, hash string
	if change.DisplayName != nil {
		name = strings.TrimSpace(*change.DisplayName)
		if err := validateDisplayName(name); err != nil {
			return nil, err
		}
	}
	if change.NewPassword != nil {
		if err := validatePassword(*change.NewPassword); err != nil {
			return nil, err
		}
		now := s.now()
		key := "password:" + user.ID.String()
		if !s.limiter.acquire(now, limit{key, maxFailuresPerName}) {
			return nil, ErrRateLimited
		}
		ok, verifyErr := VerifyPassword(ctx, change.CurrentPassword, user.PasswordHash)
		if errors.Is(verifyErr, ErrBusy) {
			s.limiter.release(now, key)
			return nil, ErrBusy
		}
		if !ok {
			return nil, ErrInvalidCredentials // stays counted as a failure
		}
		s.limiter.reset(key)
		if hash, err = HashPassword(ctx, *change.NewPassword); err != nil {
			return nil, err
		}
	}

	// Only the changed fields are written, so a disable, or a name change,
	// made since the read above, even by another process, stands (#1661). A
	// new password is written only over the hash it was verified against, so
	// one a concurrent reset set since stands and the change is refused (#2073).
	var update repository.UserChange
	var revoke repository.Revocation
	if change.DisplayName != nil {
		update.DisplayName = &name
	}
	if change.NewPassword != nil {
		update.PasswordHash = &hash
		update.ExpectPasswordHash = &user.PasswordHash
		// A new password ends their other sessions with it, all or nothing.
		revoke = repository.Revocation{EndSessions: true, KeepSession: hashToken(sessionToken)}
	}
	err = s.store.UpdateUser(ctx, user.ID, update, revoke)
	// A reset replaced the hash, so the current password given is now wrong:
	// report it as such, the remedy being the reset password.
	if errors.Is(err, repository.ErrPasswordHashChanged) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("update account: %w", err)
	}
	if change.DisplayName != nil {
		user.DisplayName = name
	}
	if change.NewPassword != nil {
		user.PasswordHash = hash
	}
	if change.NewPassword != nil {
		s.audit(ctx, by, repository.AuthActionPasswordChanged, user, "")
	}
	return user, nil
}
